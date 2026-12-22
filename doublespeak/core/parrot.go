// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/conversation"
)

// AudioOut plays Parrot's replies and reports how much has been heard.
type AudioOut interface {
	// Enqueue appends audio to clip, and drops it if clip is no longer the
	// current one. It may block while the output is full, and returns early
	// when ctx ends or Reset is called.
	Enqueue(ctx context.Context, clip uint64, samples []int16, f ntspeech.PCMFormat) error
	Position() time.Duration
	Queued() time.Duration
	// Reset silences the current clip, starts a new one, and returns it.
	Reset() (clip uint64)
}

// ParrotConfig configures Parrot.
type ParrotConfig struct {
	Listener ntspeech.Listener
	Speaker  ntspeech.Speaker
	VAD      conversation.VAD
	Voice    ntspeech.VoiceID
	// Headphones keeps listening while Parrot speaks, so talking over it
	// interrupts it. Without headphones the speaker's own sound would, so by
	// default Parrot ignores the microphone until it has finished.
	Headphones bool
	Out        AudioOut
}

// ParrotEventKind says what happened.
type ParrotEventKind string

// Parrot events, in the order a turn produces them.
const (
	ParrotListening   ParrotEventKind = "listening"
	ParrotHeard       ParrotEventKind = "heard"
	ParrotSpeaking    ParrotEventKind = "speaking"
	ParrotSaid        ParrotEventKind = "said"
	ParrotInterrupted ParrotEventKind = "interrupted"
	ParrotError       ParrotEventKind = "error"
)

// ParrotEvent reports one step of a Parrot turn.
type ParrotEvent struct {
	Kind   ParrotEventKind
	Turn   int // the utterance heard, and replied to; 0 when about neither
	Text   string
	Played time.Duration // ParrotInterrupted: how much of the reply was heard
	Err    error

	// ParrotSaid and ParrotInterrupted report the reply's latency.
	Replied       time.Duration // from the reply starting to its first synthesized audio
	Audible       time.Duration // from that audio reaching the output to it playing; 0 if never heard
	EndOfTurnWait time.Duration // the silence awaited before deciding you had finished (a setting); 0 when the listener decides
}

// EndOfTurnWait is the silence Parrot waits for before deciding you have
// finished speaking: ntspeech's default, set explicitly so it can be shown.
const EndOfTurnWait = 550 * time.Millisecond

// echoHold is how long half-duplex Parrot keeps ignoring the microphone after
// its reply has played, for output latency and the room's echo to die away.
const echoHold = 300 * time.Millisecond

// utterance is one thing Parrot heard, numbered from 1.
type utterance struct {
	turn int
	text string
}

type audioChunk struct {
	turnID string
	frame  ntspeech.PCMFrame
}

// Parrot says back what it hears, one utterance at a time.
type Parrot struct {
	cfg    ParrotConfig
	tm     *conversation.TurnManager
	ctx    context.Context
	cancel context.CancelFunc
	audio  chan audioChunk
	wg     sync.WaitGroup

	emitMu sync.Mutex
	closed bool
	events chan ParrotEvent

	gateMu sync.Mutex // held to open or close the microphone gate for a reply

	mu          sync.Mutex
	turns       int
	cur         string // the reply in progress, "" when listening
	curSaying   utterance
	clip        uint64        // cur's clip in Out
	speaking    bool          // cur's first audio has arrived
	synthDone   bool          // cur has finished synthesizing
	synthQueued time.Duration // all of cur's audio, once synthDone
	pending     []utterance   // heard while a reply was in progress
	lastErr     string

	eotWait time.Duration // EndOfTurnWait, or 0 when the listener detects end of turn itself

	// cur's latency stamps
	replyStart, firstAudio, handed, audibleAt time.Time
}

// NewParrot starts a Parrot; feed it microphone audio with PushAudio.
func NewParrot(cfg ParrotConfig) *Parrot {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Parrot{
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
		audio:  make(chan audioChunk, 1024),
		events: make(chan ParrotEvent, 64),
		tm: conversation.NewTurnManager(conversation.TurnManagerOptions{
			Listener: cfg.Listener,
			Speaker:  cfg.Speaker,
			VAD:      cfg.VAD,
			Voice:    cfg.Voice,

			EndOfTurnSilence: EndOfTurnWait,
		}),
	}
	if cfg.Listener == nil || !cfg.Listener.Capabilities().EndOfTurn {
		// A listener with its own end-of-turn detection (Deepgram Flux, for
		// one) decides instead; EndOfTurnSilence then only bounds it.
		p.eotWait = EndOfTurnWait
	}
	p.wg.Add(3)
	go p.loop()
	go p.write()
	go p.track()
	p.emit(ParrotEvent{Kind: ParrotListening})
	return p
}

// Events reports what Parrot hears and says. It closes after Close.
func (p *Parrot) Events() <-chan ParrotEvent { return p.events }

// PushAudio feeds microphone audio. A failure, such as a listener that cannot
// connect, is also reported as a ParrotError, once per distinct message.
func (p *Parrot) PushAudio(ctx context.Context, samples []int16, f ntspeech.PCMFormat) error {
	err := p.tm.PushAudio(ctx, samples, f)
	if err != nil && p.ctx.Err() == nil {
		p.mu.Lock()
		report := err.Error() != p.lastErr
		p.lastErr = err.Error()
		p.mu.Unlock()
		if report {
			p.emit(ParrotEvent{Kind: ParrotError, Err: err})
		}
	}
	return err
}

// Close stops Parrot.
func (p *Parrot) Close() error {
	p.cancel()
	err := p.tm.Close()
	p.wg.Wait()
	p.emitMu.Lock()
	p.closed = true
	close(p.events)
	p.emitMu.Unlock()
	return err
}

func (p *Parrot) emit(ev ParrotEvent) {
	p.emitMu.Lock()
	defer p.emitMu.Unlock()
	if p.closed {
		return
	}
	select {
	case p.events <- ev:
	case <-p.ctx.Done():
	}
}

func (p *Parrot) loop() {
	defer p.wg.Done()
	heard := 0
	for {
		var ev conversation.TurnEvent
		var ok bool
		select {
		case ev, ok = <-p.tm.Events():
			if !ok {
				return
			}
		case <-p.ctx.Done():
			return
		}
		switch ev.Kind {
		case conversation.TurnUserCompleted:
			heard++
			u := utterance{turn: heard, text: ev.Text}
			p.emit(ParrotEvent{Kind: ParrotHeard, Turn: u.turn, Text: u.text})
			p.mu.Lock()
			id := ""
			if p.cur != "" {
				// In half-duplex this is the utterance that closing the gate
				// finalized; with headphones, speech that did not interrupt.
				p.pending = append(p.pending, u)
			} else {
				id = p.claimLocked(u)
			}
			p.mu.Unlock()
			if id != "" {
				p.startReply(id, u.text)
			}
		case conversation.TurnAssistantAudio:
			p.mu.Lock()
			current := ev.TurnID == p.cur
			first := current && !p.speaking
			if first {
				p.speaking = true
				p.firstAudio = time.Now()
			}
			turn := p.curSaying.turn
			p.mu.Unlock()
			if !current {
				continue
			}
			if first {
				p.emit(ParrotEvent{Kind: ParrotSpeaking, Turn: turn})
			}
			select {
			case p.audio <- audioChunk{turnID: ev.TurnID, frame: ev.Audio}:
			case <-p.ctx.Done():
				return
			}
		case conversation.TurnAssistantCompleted:
			p.finishReply(ev.TurnID, ParrotEvent{Kind: ParrotSaid})
		case conversation.TurnBargeIn:
			id, text, played := ev.TurnID, ev.Text, p.cfg.Out.Position()
			if ev.Interrupted != nil {
				id, text, played = ev.Interrupted.TurnID, ev.Interrupted.SpokenText, ev.Interrupted.PlayedDuration
			}
			p.finishReply(id, ParrotEvent{Kind: ParrotInterrupted, Text: text, Played: played})
		case conversation.TurnError:
			p.emit(ParrotEvent{Kind: ParrotError, Err: ev.Err})
		}
	}
}

// claimLocked makes saying u the reply in progress and returns the reply's ID;
// startReply then speaks it. p.mu must be held, so that no other utterance can
// claim the reply in between.
func (p *Parrot) claimLocked(u utterance) string {
	p.turns++
	id := fmt.Sprintf("parrot-%d", p.turns)
	p.cur, p.curSaying, p.speaking, p.synthDone, p.synthQueued = id, u, false, false, 0
	// A queued utterance's reply starts now, not when it was heard.
	p.replyStart, p.firstAudio, p.handed, p.audibleAt = time.Now(), time.Time{}, time.Time{}, time.Time{}
	return id
}

// startReply speaks text as reply id, which claimLocked returned.
func (p *Parrot) startReply(id, text string) {
	if !p.cfg.Headphones {
		// The user has just stopped talking; from here until playback ends,
		// what the microphone hears is the reply itself.
		p.gateMu.Lock()
		_ = p.tm.SetGate(p.ctx, false)
		p.gateMu.Unlock()
	}
	clip := p.cfg.Out.Reset()
	p.mu.Lock()
	p.clip = clip
	p.mu.Unlock()
	p.wg.Add(1)
	go p.reply(id, text)
}

// reply synthesizes text. It runs apart from loop, which must keep draining
// the TurnManager's events while the reply synthesizes.
func (p *Parrot) reply(id, text string) {
	defer p.wg.Done()
	r, _ := p.tm.StartReply(p.ctx, id)
	err := r.PushDelta(text)
	var snap ntspeech.PlaybackSnapshot
	if err == nil {
		snap, err = r.Finish()
	}
	if err != nil {
		if p.ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ntspeech.ErrCanceled) {
			p.finishReply(id, ParrotEvent{Kind: ParrotError, Err: err})
		}
		return
	}
	p.mu.Lock()
	if p.cur == id {
		p.synthDone, p.synthQueued = true, snap.QueuedDuration
	}
	p.mu.Unlock()
}

// finishReply ends reply id if it is still the one in progress, reports ev,
// and moves on to the next pending utterance or to listening. Unless the reply
// was said in full, it silences what is still queued, so that half-duplex
// Parrot never listens to the rest of it.
func (p *Parrot) finishReply(id string, ev ParrotEvent) {
	p.mu.Lock()
	if id != p.cur {
		p.mu.Unlock()
		return
	}
	saying := p.curSaying
	ev.Turn = saying.turn
	if ev.Kind == ParrotSaid || ev.Kind == ParrotInterrupted {
		ev.EndOfTurnWait = p.eotWait
		if !p.firstAudio.IsZero() {
			ev.Replied = p.firstAudio.Sub(p.replyStart)
		}
		if !p.handed.IsZero() && p.audibleAt.After(p.handed) {
			ev.Audible = p.audibleAt.Sub(p.handed)
		}
	}
	p.cur, p.speaking = "", false
	var next utterance
	nextID := ""
	if len(p.pending) > 0 {
		next, p.pending = p.pending[0], p.pending[1:]
		nextID = p.claimLocked(next)
	}
	p.mu.Unlock()

	if ev.Kind == ParrotSaid {
		ev.Text = saying.text
	} else {
		p.cfg.Out.Reset()
	}
	p.emit(ev)
	if nextID != "" {
		p.startReply(nextID, next.text)
		return
	}
	p.emit(ParrotEvent{Kind: ParrotListening})
	if !p.cfg.Headphones {
		p.wg.Add(1)
		go p.reopenGate()
	}
}

// reopenGate starts listening again after echoHold, unless a reply began.
func (p *Parrot) reopenGate() {
	defer p.wg.Done()
	select {
	case <-time.After(echoHold):
	case <-p.ctx.Done():
		return
	}
	// Under gateMu, a reply that begins now closes the gate after this.
	p.gateMu.Lock()
	defer p.gateMu.Unlock()
	p.mu.Lock()
	idle := p.cur == ""
	p.mu.Unlock()
	if idle {
		_ = p.tm.SetGate(p.ctx, true)
	}
}

// write plays reply audio. It runs apart from loop so a full output never
// delays a barge-in, which Resets the output and so releases a blocked
// Enqueue.
func (p *Parrot) write() {
	defer p.wg.Done()
	for {
		var c audioChunk
		select {
		case c = <-p.audio:
		case <-p.ctx.Done():
			return
		}
		p.mu.Lock()
		current, clip := c.turnID == p.cur, p.clip
		if current && p.handed.IsZero() {
			p.handed = time.Now()
		}
		p.mu.Unlock()
		if !current {
			continue
		}
		if err := p.cfg.Out.Enqueue(p.ctx, clip, c.frame.Samples, c.frame.Format); err != nil && p.ctx.Err() == nil {
			p.emit(ParrotEvent{Kind: ParrotError, Err: err})
		}
	}
}

// track reports playback progress, which is what lets TurnManager credit a
// barge-in with only what was heard, and finishes the reply once all of its
// audio has been written and heard.
func (p *Parrot) track() {
	defer p.wg.Done()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
		p.mu.Lock()
		speaking, done, total := p.speaking, p.synthDone, p.synthQueued
		p.mu.Unlock()
		if !speaking {
			continue
		}
		pos, queued := p.cfg.Out.Position(), p.cfg.Out.Queued()
		if pos > 0 {
			p.mu.Lock()
			if p.audibleAt.IsZero() && !p.handed.IsZero() {
				// pos is how much has played, in real time, so playback
				// began pos ago, not at this tick.
				p.audibleAt = time.Now().Add(-pos)
			}
			p.mu.Unlock()
		}
		p.tm.UpdatePlaybackPosition(pos)
		if done && queued >= total-20*time.Millisecond && pos >= queued-20*time.Millisecond {
			p.tm.CompletePlayback()
		}
	}
}
