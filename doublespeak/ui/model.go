// Copyright (c) 2026 Neomantra Corp.

// Package ui is doublespeak's Bubble Tea interface.
package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
)

// Options wires the model to the engines; nil funcs leave a mode inert.
type Options struct {
	Mode       string // "telephone" or "parrot"
	Headphones bool
	Engines    string // shown in the header, e.g. "apple/sherpa → sherpa"
	// ParrotEngines replaces Engines in Parrot, which uses one speaker.
	ParrotEngines string
	Err           error // no engine could be resolved; the model only explains and quits

	StartTelephone func(ctx context.Context, text string, onRound func(core.RoundResult)) error
	StartParrot    func(ctx context.Context, onEvent func(core.ParrotEvent)) error
	// Record records the microphone until stop closes and returns the
	// transcript. When ctx ends the recording was abandoned: Record must
	// discard it without transcribing it.
	Record func(ctx context.Context, stop <-chan struct{}) (string, error)
}

// Messages the model receives from its background work.
type (
	StartedMsg  struct{ Text string } // a Telephone run began from Text
	RoundMsg    struct{ core.RoundResult }
	DoneMsg     struct{ Err error } // a Telephone run ended
	ParrotMsg   struct{ core.ParrotEvent }
	RecordedMsg struct {
		ID   int // which recording; one that is no longer current is ignored
		Text string
		Err  error
	}
)

type parrotLine struct {
	turn        int
	heard, said string
	interrupted bool
	played      string
	latency     string
}

// parrotLatency is a reply's latency, as shown after it.
// A part that was not measured (no audio, never heard) is left out rather
// than shown as 0.
func parrotLatency(ev core.ParrotEvent) string {
	var parts []string
	if ev.Replied > 0 {
		parts = append(parts, fmt.Sprintf("replied %d ms after transcript", ev.Replied.Round(time.Millisecond).Milliseconds()))
	}
	if ev.Audible > 0 {
		parts = append(parts, fmt.Sprintf("audible +%d ms", ev.Audible.Round(time.Millisecond).Milliseconds()))
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, ", ")
	if ev.EndOfTurnWait > 0 {
		return s + fmt.Sprintf(" (+%d ms end-of-turn wait)", ev.EndOfTurnWait.Round(time.Millisecond).Milliseconds())
	}
	return s + " (the listener decides when you have finished)"
}

// withLatency appends a reply's latency to its line, when there is any.
func withLatency(line, latency string) string {
	if latency == "" {
		return line
	}
	return line + " · " + latency
}

// Model is the doublespeak screen.
type Model struct {
	opts  Options
	mode  string
	input textinput.Model
	msgs  chan tea.Msg

	width, height int // of the terminal; 0 until it is known

	// Telephone
	original string
	rounds   []core.RoundResult
	running  bool
	runErr   error
	cancel   context.CancelFunc

	// spoken input
	recording    bool // from starting a recording until its transcript arrives
	transcribing bool // the recording has been stopped
	recID        int  // numbers recordings, so an abandoned one's result is ignored
	stopRec      func()
	abandonRec   context.CancelFunc

	// Parrot
	parrot       []parrotLine
	parrotState  core.ParrotEventKind
	parrotCancel context.CancelFunc
	parrotErr    error

	mu sync.Mutex // guards cancel funcs against background goroutines
}

// New returns the model.
func New(opts Options) *Model {
	in := textinput.New()
	in.Placeholder = "type a sentence and press enter (ctrl+r to say it)"
	in.Focus()
	mode := opts.Mode
	if mode == "" {
		mode = "telephone"
	}
	return &Model{opts: opts, mode: mode, input: in, msgs: make(chan tea.Msg, 64)}
}

// Init starts listening for background messages and, in Parrot, the parrot.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.next(), textinput.Blink}
	if m.mode == "parrot" {
		cmds = append(cmds, m.startParrot())
	}
	return tea.Batch(cmds...)
}

// next waits for one background message.
func (m *Model) next() tea.Cmd {
	return func() tea.Msg { return <-m.msgs }
}

func (m *Model) send(msg tea.Msg) { m.msgs <- msg }

// Update handles keys and background messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// The input draws its prompt and a cursor cell besides its width.
		m.input.SetWidth(max(msg.Width-ansi.StringWidth(m.input.Prompt)-1, 1))
		m.input.SetCursor(m.input.Position()) // re-clips the text to the new width
		return m, nil
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case StartedMsg:
		m.original, m.rounds, m.running, m.runErr = msg.Text, nil, true, nil
		return m, nil
	case RoundMsg:
		m.rounds = append(m.rounds, msg.RoundResult)
		return m, m.next()
	case DoneMsg:
		m.running, m.runErr = false, msg.Err
		return m, m.next()
	case RecordedMsg:
		if !m.recording || msg.ID != m.recID {
			return m, m.next()
		}
		m.recording, m.transcribing = false, false
		if msg.Err != nil {
			m.runErr = msg.Err
			return m, m.next()
		}
		if text := strings.TrimSpace(msg.Text); text != "" {
			m.input.SetValue(text)
			return m, tea.Batch(m.next(), m.startTelephone(text))
		}
		return m, m.next()
	case ParrotMsg:
		m.parrotEvent(msg.ParrotEvent)
		return m, m.next()
	}
	if m.mode == "telephone" && m.opts.Err == nil {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "ctrl+c", "esc":
		m.stopAll()
		return tea.Quit
	}
	if m.opts.Err != nil {
		if k.String() == "q" {
			return tea.Quit
		}
		return nil
	}
	switch k.String() {
	case "tab":
		return m.switchMode()
	case "ctrl+r":
		if m.mode == "telephone" {
			return m.toggleRecording()
		}
	case "enter":
		if m.recording {
			return m.toggleRecording() // stop; the transcript starts the run
		}
		if m.mode == "telephone" && !m.running {
			if text := strings.TrimSpace(m.input.Value()); text != "" {
				return m.startTelephone(text)
			}
		}
		return nil
	case "q":
		if m.mode == "parrot" {
			m.stopAll()
			return tea.Quit
		}
	}
	if m.mode == "telephone" {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(k)
		return cmd
	}
	return nil
}

func (m *Model) switchMode() tea.Cmd {
	if m.mode == "telephone" {
		m.stopTelephone()
		m.mode = "parrot"
		m.input.Blur()
		return m.startParrot()
	}
	m.stopParrot()
	m.mode = "telephone"
	return m.input.Focus()
}

func (m *Model) startTelephone(text string) tea.Cmd {
	m.Update(StartedMsg{Text: text})
	if m.opts.StartTelephone == nil {
		m.running = false
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.cancel = cancel
	m.mu.Unlock()
	go func() {
		err := m.opts.StartTelephone(ctx, text, func(r core.RoundResult) { m.send(RoundMsg{r}) })
		if ctx.Err() != nil {
			err = nil
		}
		m.send(DoneMsg{Err: err})
	}()
	return nil
}

func (m *Model) toggleRecording() tea.Cmd {
	if m.recording {
		if !m.transcribing {
			m.transcribing = true
			m.stopRec()
		}
		return nil
	}
	if m.opts.Record == nil || m.running {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	m.stopRec, m.abandonRec = func() { close(stop) }, cancel
	m.recID++
	id := m.recID
	m.recording, m.transcribing = true, false
	go func() {
		defer cancel()
		text, err := m.opts.Record(ctx, stop)
		m.send(RecordedMsg{ID: id, Text: text, Err: err})
	}()
	return nil
}

func (m *Model) startParrot() tea.Cmd {
	if m.opts.StartParrot == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.parrotCancel = cancel
	m.mu.Unlock()
	m.parrotErr = nil
	go func() {
		err := m.opts.StartParrot(ctx, func(ev core.ParrotEvent) { m.send(ParrotMsg{ev}) })
		if err != nil && ctx.Err() == nil {
			m.send(ParrotMsg{core.ParrotEvent{Kind: core.ParrotError, Err: err}})
		}
	}()
	return nil
}

func (m *Model) parrotEvent(ev core.ParrotEvent) {
	switch ev.Kind {
	case core.ParrotHeard:
		m.parrot = append(m.parrot, parrotLine{turn: ev.Turn, heard: ev.Text})
	case core.ParrotSpeaking:
		m.parrotErr = nil // it works again
	case core.ParrotSaid, core.ParrotInterrupted:
		// A second utterance may already be on screen, so match by turn. From
		// the end: a restarted Parrot numbers its turns from 1 again.
		for i := len(m.parrot) - 1; i >= 0; i-- {
			l := &m.parrot[i]
			if l.turn != ev.Turn {
				continue
			}
			l.said, l.latency = ev.Text, parrotLatency(ev)
			if ev.Kind == core.ParrotInterrupted {
				l.interrupted = true
				l.played = fmt.Sprintf("%.1f s", ev.Played.Seconds())
			}
			break
		}
	case core.ParrotError:
		m.parrotErr = ev.Err
	}
	if ev.Kind != core.ParrotError {
		m.parrotState = ev.Kind
	}
	if len(m.parrot) > 50 {
		m.parrot = m.parrot[len(m.parrot)-50:]
	}
}

// stopTelephone cancels the run and abandons the recording, if any.
func (m *Model) stopTelephone() {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if m.abandonRec != nil {
		m.abandonRec()
	}
	m.recording, m.transcribing = false, false
}

func (m *Model) stopParrot() {
	m.mu.Lock()
	cancel := m.parrotCancel
	m.parrotCancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Model) stopAll() {
	m.stopTelephone()
	m.stopParrot()
}

// View draws the screen.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	return v
}

// Render is the screen as text, fitted to the terminal once its size is known.
func (m *Model) Render() string {
	engines := m.opts.Engines
	if m.mode == "parrot" && m.opts.ParrotEngines != "" {
		engines = m.opts.ParrotEngines
	}
	header := "doublespeak · " + m.mode
	if engines != "" {
		header += " · " + engines
	}
	switch {
	case m.opts.Err != nil:
		return m.renderNoEngine(header)
	case m.mode == "parrot":
		return m.renderParrot(header)
	default:
		return m.renderTelephone(header)
	}
}

func (m *Model) renderNoEngine(header string) string {
	top := append(hang(m.width, "", header), "")
	top = append(top, hang(m.width, "", m.opts.Err.Error())...)
	top = append(top, "")
	top = append(top, hang(m.width, "", "Give doublespeak an engine: set NTSPEECH_MODELS_DIR to sherpa-onnx models, "+
		"build with the Apple bridge (task build-doublespeak-apple), or set a cloud provider's key.")...)
	return fit(m.height, top, nil, []string{"", "q: quit"}, "")
}

func (m *Model) renderTelephone(header string) string {
	switch {
	case m.transcribing:
		header += "  … transcribing"
	case m.recording:
		header += "  ● recording"
	case m.running:
		header += fmt.Sprintf("  round %d", len(m.rounds)+1)
	}
	top := append(hang(m.width, "", header), "", m.input.View(), "")
	if m.original != "" {
		top = append(top, hang(m.width, " 0  ", m.original)...)
	}
	blocks := make([][]string, len(m.rounds))
	for i, r := range m.rounds {
		blocks[i] = roundLines(m.width, r)
	}
	var bottom []string
	if !m.running && len(m.rounds) > 0 {
		bottom = append(bottom, "")
		for _, line := range core.FormatRunLatency(core.SummarizeLatency(m.rounds)) {
			bottom = append(bottom, hang(m.width, " ", line)...)
		}
	}
	bottom = append(bottom, m.errorLines(m.runErr)...)
	bottom = append(bottom, "")
	bottom = append(bottom, hang(m.width, "", "enter: run · ctrl+r: say a sentence · tab: parrot · esc: quit")...)
	return fit(m.height, top, blocks, bottom, "round")
}

// roundLines is one Telephone round: what was heard and its error rate on one
// line where that fits, and its timings below.
func roundLines(width int, r core.RoundResult) []string {
	heard := r.Heard
	if heard == "" {
		heard = "(nothing heard)"
	}
	wer := fmt.Sprintf("WER %3s", fmt.Sprintf("%.0f%%", r.WER*100))
	line := fmt.Sprintf(" %d  %-48s %s   %s", r.Round, heard, wer, r.Label)
	latency := core.FormatRoundLatency(r)
	if width > 0 && ansi.StringWidth(line) > width {
		return append(hang(width, fmt.Sprintf(" %d  ", r.Round), heard),
			hang(width, "      ", wer+" · "+r.Label+" · "+latency)...)
	}
	return append([]string{line}, hang(width, "      ", latency)...)
}

func (m *Model) renderParrot(header string) string {
	duplex := "half-duplex: it stops listening while it speaks (--headphones for barge-in)"
	if m.opts.Headphones {
		duplex = "barge-in: talk over it to stop it"
	}
	state := "● " + string(m.parrotState)
	if m.parrotState == "" {
		state = "● starting"
	}
	top := hang(m.width, "", header+"  "+state)
	top = append(top, hang(m.width, "", duplex)...)
	top = append(top, "")
	blocks := make([][]string, len(m.parrot))
	for i, l := range m.parrot {
		blocks[i] = hang(m.width, "you    ", l.heard)
		said := l.said
		if l.interrupted {
			if said != "" { // engines without word timings cannot say
				said += "—   "
			}
			said += "✂ interrupted after " + l.played
		}
		if said != "" {
			blocks[i] = append(blocks[i], hang(m.width, "said   ", withLatency(said, l.latency))...)
		}
	}
	bottom := append(m.errorLines(m.parrotErr), "")
	bottom = append(bottom, hang(m.width, "", "tab: telephone · q: quit")...)
	return fit(m.height, top, blocks, bottom, "turn")
}

func (m *Model) errorLines(err error) []string {
	if err == nil {
		return nil
	}
	return append([]string{""}, hang(m.width, "", "error: "+err.Error())...)
}
