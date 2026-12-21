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
	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
)

// Options wires the model to the engines; nil funcs leave a mode inert.
type Options struct {
	Mode       string // "telephone" or "parrot"
	Headphones bool
	Engines    string // shown in the header, e.g. "sherpa → sherpa"
	Err        error  // no engine could be resolved; the model only explains and quits

	StartTelephone func(ctx context.Context, text string, onRound func(core.RoundResult)) error
	StartParrot    func(ctx context.Context, onEvent func(core.ParrotEvent)) error
	// Record records the microphone until ctx ends and returns the transcript.
	Record func(ctx context.Context) (string, error)
}

// Messages the model receives from its background work.
type (
	StartedMsg  struct{ Text string } // a Telephone run began from Text
	RoundMsg    struct{ core.RoundResult }
	DoneMsg     struct{ Err error } // a Telephone run ended
	ParrotMsg   struct{ core.ParrotEvent }
	RecordedMsg struct {
		Text string
		Err  error
	}
)

type parrotLine struct {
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

	// Telephone
	original string
	rounds   []core.RoundResult
	running  bool
	runErr   error
	cancel   context.CancelFunc

	// spoken input
	recording  bool
	discardRec bool // the recording was abandoned by leaving Telephone
	stopRec    context.CancelFunc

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
		m.recording = false
		if m.discardRec || m.mode != "telephone" || m.running {
			m.discardRec = false
			return m, m.next()
		}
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
		if m.recording {
			m.discardRec, m.recording = true, false
		}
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
		m.mu.Lock()
		stop := m.stopRec
		m.mu.Unlock()
		if stop != nil {
			stop()
		}
		return nil
	}
	if m.opts.Record == nil || m.running {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.stopRec = cancel
	m.mu.Unlock()
	m.recording = true
	go func() {
		text, err := m.opts.Record(ctx)
		m.send(RecordedMsg{Text: text, Err: err})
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
		m.parrot = append(m.parrot, parrotLine{heard: ev.Text})
	case core.ParrotSaid:
		if n := len(m.parrot); n > 0 {
			m.parrot[n-1].said = ev.Text
			m.parrot[n-1].latency = parrotLatency(ev)
		}
	case core.ParrotInterrupted:
		if n := len(m.parrot); n > 0 {
			m.parrot[n-1].said = ev.Text
			m.parrot[n-1].interrupted = true
			m.parrot[n-1].played = fmt.Sprintf("%.1f s", ev.Played.Seconds())
			m.parrot[n-1].latency = parrotLatency(ev)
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

func (m *Model) stopTelephone() {
	m.mu.Lock()
	cancel, stop := m.cancel, m.stopRec
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stop != nil {
		stop()
	}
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

// Render is the screen as text.
func (m *Model) Render() string {
	var b strings.Builder
	header := "doublespeak · " + m.mode
	if m.opts.Engines != "" {
		header += " · " + m.opts.Engines
	}
	if m.opts.Err != nil {
		fmt.Fprintf(&b, "%s\n\n%v\n\n", header, m.opts.Err)
		b.WriteString("Give doublespeak an engine: set NTSPEECH_MODELS_DIR to sherpa-onnx models,\n")
		b.WriteString("build with the Apple bridge (task build-doublespeak-apple), or set a cloud provider's key.\n\n")
		b.WriteString("q: quit")
		return b.String()
	}
	if m.mode == "parrot" {
		m.renderParrot(&b, header)
	} else {
		m.renderTelephone(&b, header)
	}
	return b.String()
}

func (m *Model) renderTelephone(b *strings.Builder, header string) {
	status := ""
	switch {
	case m.recording:
		status = "  ● recording"
	case m.running:
		status = fmt.Sprintf("  round %d", len(m.rounds)+1)
	}
	fmt.Fprintf(b, "%s%s\n\n%s\n\n", header, status, m.input.View())
	if m.original != "" {
		fmt.Fprintf(b, " 0  %s\n", m.original)
	}
	for _, r := range m.rounds {
		heard := r.Heard
		if heard == "" {
			heard = "(nothing heard)"
		}
		fmt.Fprintf(b, " %d  %-48s WER %3s   %s\n", r.Round, heard, fmt.Sprintf("%.0f%%", r.WER*100), r.Label)
		fmt.Fprintf(b, "      %s\n", core.FormatRoundLatency(r))
	}
	if !m.running && len(m.rounds) > 0 {
		b.WriteString("\n")
		for _, line := range core.FormatRunLatency(core.SummarizeLatency(m.rounds)) {
			fmt.Fprintf(b, " %s\n", line)
		}
	}
	if m.runErr != nil {
		fmt.Fprintf(b, "\nerror: %v\n", m.runErr)
	}
	b.WriteString("\nenter: run · ctrl+r: say a sentence · tab: parrot · esc: quit")
}

func (m *Model) renderParrot(b *strings.Builder, header string) {
	duplex := "half-duplex: it stops listening while it speaks (--headphones for barge-in)"
	if m.opts.Headphones {
		duplex = "barge-in: talk over it to stop it"
	}
	state := "● " + string(m.parrotState)
	if m.parrotState == "" {
		state = "● starting"
	}
	fmt.Fprintf(b, "%s  %s\n%s\n\n", header, state, duplex)
	for _, l := range m.parrot {
		fmt.Fprintf(b, "you    %s\n", l.heard)
		switch {
		case l.interrupted:
			fmt.Fprintln(b, withLatency(fmt.Sprintf("said   %s—   ✂ interrupted after %s", l.said, l.played), l.latency))
		case l.said != "":
			fmt.Fprintln(b, withLatency("said   "+l.said, l.latency))
		}
	}
	if m.parrotErr != nil {
		fmt.Fprintf(b, "\nerror: %v\n", m.parrotErr)
	}
	b.WriteString("\ntab: telephone · q: quit")
}
