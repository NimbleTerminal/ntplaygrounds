// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/conversation"
	"nimbleterminal.dev/ntspeech/fake"
)

// clockOut is an AudioOut whose position advances with wall time from the
// first Enqueue after a Reset, as a real device would.
type clockOut struct {
	mu     sync.Mutex
	start  time.Time
	queued time.Duration
	resets int
}

func (o *clockOut) Enqueue(_ context.Context, clip uint64, s []int16, f ntspeech.PCMFormat) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if clip != uint64(o.resets) {
		return nil
	}
	if o.queued == 0 {
		o.start = time.Now()
	}
	o.queued += f.WithDefaults().Duration(len(s))
	return nil
}

func (o *clockOut) Position() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.queued == 0 {
		return 0
	}
	return min(time.Since(o.start), o.queued)
}

func (o *clockOut) Queued() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.queued
}

func (o *clockOut) Reset() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queued = 0
	o.resets++
	return uint64(o.resets)
}

func (o *clockOut) resetCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.resets
}

const heardText = "could you say that back"

func newTestParrot(t *testing.T, headphones bool) (*Parrot, *clockOut) {
	t.Helper()
	out := &clockOut{}
	p := NewParrot(ParrotConfig{
		Listener:   fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: heardText}}}),
		Speaker:    fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:        conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Voice:      "cybers.jax",
		Headphones: headphones,
		Out:        out,
	})
	t.Cleanup(func() { _ = p.Close() })
	return p, out
}

// feed pushes d of a loud voiced tone or silence in 20 ms chunks. (White
// noise will not do: EnergyVAD rejects its zero-crossing rate as hiss.)
func feed(t *testing.T, p *Parrot, loud bool, d time.Duration) {
	t.Helper()
	f := ntspeech.CanonicalFormat
	n := 0
	for sent := time.Duration(0); sent < d; sent += 20 * time.Millisecond {
		chunk := make([]int16, f.SamplesForDuration(20*time.Millisecond))
		if loud {
			for i := range chunk {
				ph := 2 * math.Pi * 180 * float64(n+i) / float64(f.SampleRate)
				chunk[i] = int16(6000*math.Sin(ph) + 2000*math.Sin(3*ph))
			}
		}
		n += len(chunk)
		if err := p.PushAudio(context.Background(), chunk, f); err != nil {
			t.Fatalf("PushAudio: %v", err)
		}
	}
}

func waitFor(t *testing.T, p *Parrot, kind ParrotEventKind, seen *[]ParrotEvent) ParrotEvent {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-p.Events():
			*seen = append(*seen, ev)
			if ev.Kind == ParrotError {
				t.Fatalf("parrot error: %v", ev.Err)
			}
			if ev.Kind == kind {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %s event; saw %+v", kind, *seen)
		}
	}
}

func TestParrotRepeatsWhatItHeard(t *testing.T) {
	p, out := newTestParrot(t, false)
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	if ev := waitFor(t, p, ParrotHeard, &seen); ev.Text != heardText {
		t.Fatalf("heard %q", ev.Text)
	}
	waitFor(t, p, ParrotSpeaking, &seen)
	if ev := waitFor(t, p, ParrotSaid, &seen); ev.Text != heardText {
		t.Fatalf("said %q", ev.Text)
	}
	if out.Queued() == 0 {
		t.Fatal("no audio reached the output")
	}
}

func TestParrotHalfDuplexIgnoresTalkOver(t *testing.T) {
	p, out := newTestParrot(t, false)
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	waitFor(t, p, ParrotSpeaking, &seen)
	resets := out.resetCount()
	feed(t, p, true, 600*time.Millisecond)
	waitFor(t, p, ParrotSaid, &seen)
	for _, ev := range seen {
		if ev.Kind == ParrotInterrupted {
			t.Fatal("half-duplex parrot was interrupted by talk-over")
		}
	}
	if out.resetCount() != resets {
		t.Fatal("half-duplex parrot reset its output while speaking")
	}
}

func TestParrotHeadphonesBargeIn(t *testing.T) {
	p, out := newTestParrot(t, true)
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	waitFor(t, p, ParrotSpeaking, &seen)
	time.Sleep(100 * time.Millisecond)
	resets := out.resetCount()
	feed(t, p, true, 600*time.Millisecond)
	ev := waitFor(t, p, ParrotInterrupted, &seen)
	reply := 5 * 120 * time.Millisecond // fake speaker: 120 ms per word
	if ev.Played <= 0 || ev.Played >= reply {
		t.Fatalf("interrupted after %v, want between 0 and %v", ev.Played, reply)
	}
	if out.resetCount() == resets {
		t.Fatal("barge-in did not silence the output")
	}
}

// Holds that when closing the gate finalizes a second utterance (the user
// paused mid-sentence and went on), half-duplex Parrot never speaks with the
// gate open and never reports an interruption, and says both utterances.
func TestParrotHalfDuplexSecondUtteranceKeepsGateClosed(t *testing.T) {
	out := &clockOut{}
	p := NewParrot(ParrotConfig{
		Listener: fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: "hello"}, {Final: "world"}}}),
		Speaker:  fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:      conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:      out,
	})
	t.Cleanup(func() { _ = p.Close() })

	var mu sync.Mutex
	speaking, openWhileSpeaking := false, false
	var events []ParrotEvent
	done := make(chan struct{})
	go func() {
		defer close(done)
		said, heard := 0, 0
		for ev := range p.Events() {
			mu.Lock()
			events = append(events, ev)
			switch ev.Kind {
			case ParrotSpeaking:
				speaking = true
			case ParrotHeard:
				heard++
			case ParrotSaid, ParrotInterrupted:
				speaking = false
				if ev.Kind == ParrotSaid {
					said++
				}
			}
			mu.Unlock()
			if said == heard && said > 0 && ev.Kind == ParrotListening {
				time.Sleep(400 * time.Millisecond) // a late second utterance
				mu.Lock()
				settled := said == heard
				mu.Unlock()
				if settled {
					return
				}
			}
		}
	}()
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			mu.Lock()
			if speaking && p.tm.GateOpen() {
				openWhileSpeaking = true
			}
			mu.Unlock()
		}
	}()
	defer close(stop)

	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 560*time.Millisecond)
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	select {
	case <-done:
	case <-time.After(6 * time.Second):
	}
	mu.Lock()
	defer mu.Unlock()
	for _, ev := range events {
		if ev.Kind == ParrotInterrupted {
			t.Fatalf("half-duplex parrot reported an interruption: %+v", events)
		}
	}
	if openWhileSpeaking {
		t.Fatalf("half-duplex parrot spoke with the gate open: %+v", events)
	}
	// "world" may fall inside the closed gate and go unheard; whatever was
	// heard must be said, in order.
	var heard, said []string
	for _, ev := range events {
		switch ev.Kind {
		case ParrotHeard:
			heard = append(heard, ev.Text)
		case ParrotSaid:
			said = append(said, ev.Text)
		}
	}
	if len(said) == 0 || said[0] != "hello" || strings.Join(said, " ") != strings.Join(heard, " ") {
		t.Fatalf("heard %q but said %q; events %+v", heard, said, events)
	}
}

// slowOut is an AudioOut whose Enqueue blocks until Reset, like a real
// player whose ring is full of a long sentence.
type slowOut struct {
	clockOut
	reset chan struct{}
	once  sync.Once
}

func (o *slowOut) Enqueue(ctx context.Context, clip uint64, s []int16, f ntspeech.PCMFormat) error {
	_ = o.clockOut.Enqueue(ctx, clip, s, f)
	select {
	case <-o.reset:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Reset releases Enqueue only when it interrupts queued audio, so the reset
// that starts each reply does not count.
func (o *slowOut) Reset() uint64 {
	if o.clockOut.Queued() > 0 {
		o.once.Do(func() { close(o.reset) })
	}
	return o.clockOut.Reset()
}

// Holds that a barge-in is acted on at once even while the output is still
// accepting a long reply's audio.
func TestParrotBargeInWhileOutputBlocks(t *testing.T) {
	out := &slowOut{reset: make(chan struct{})}
	p := NewParrot(ParrotConfig{
		Listener:   fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: heardText}}}),
		Speaker:    fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:        conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Headphones: true,
		Out:        out,
	})
	t.Cleanup(func() { _ = p.Close() })
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	waitFor(t, p, ParrotSpeaking, &seen)
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	feed(t, p, true, 600*time.Millisecond)
	waitFor(t, p, ParrotInterrupted, &seen)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("barge-in took %v to act", d)
	}
}

// Holds that half-duplex Parrot keeps ignoring the microphone briefly after
// its reply ends, so the tail of its own voice is not heard as speech.
func TestParrotHalfDuplexIgnoresEchoTail(t *testing.T) {
	p, _ := newTestParrot(t, false)
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	waitFor(t, p, ParrotSaid, &seen)
	feed(t, p, true, 200*time.Millisecond) // the echo tail
	feed(t, p, false, 1200*time.Millisecond)
	timeout := time.After(1500 * time.Millisecond)
	for {
		select {
		case ev := <-p.Events():
			if ev.Kind == ParrotHeard {
				t.Fatalf("heard its own echo tail as %q", ev.Text)
			}
		case <-timeout:
			return
		}
	}
}

// failingListener cannot open a stream, like a cloud listener with a bad key.
type failingListener struct{}

func (failingListener) Info() ntspeech.ProviderInfo { return ntspeech.ProviderInfo{ID: "failing"} }
func (failingListener) Capabilities() ntspeech.ListenerCapabilities {
	return ntspeech.ListenerCapabilities{Streaming: true}
}
func (failingListener) Close() error { return nil }
func (failingListener) Open(context.Context, ntspeech.ListenConfig) (ntspeech.ListenStream, error) {
	return nil, errors.New("401 unauthorized")
}

// Holds that a listener failure reaches the screen as an error instead of
// leaving Parrot listening forever.
func TestParrotReportsListenerFailure(t *testing.T) {
	p := NewParrot(ParrotConfig{
		Listener: failingListener{},
		Speaker:  fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:      conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:      &clockOut{},
	})
	t.Cleanup(func() { _ = p.Close() })
	f := ntspeech.CanonicalFormat
	go func() {
		chunk := make([]int16, f.SamplesForDuration(20*time.Millisecond))
		for i := range chunk {
			chunk[i] = int16(6000 * math.Sin(2*math.Pi*180*float64(i)/float64(f.SampleRate)))
		}
		for range 30 {
			_ = p.PushAudio(context.Background(), chunk, f)
		}
	}()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-p.Events():
			if ev.Kind == ParrotError && ev.Err != nil {
				return
			}
		case <-timeout:
			t.Fatal("listener failure was never reported")
		}
	}
}

func TestParrotReportsLatency(t *testing.T) {
	out := &clockOut{}
	p := NewParrot(ParrotConfig{
		Listener: fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: heardText}}}),
		Speaker:  fake.NewSpeaker(fake.SpeakerOptions{ChunkDelay: 30 * time.Millisecond}),
		VAD:      conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:      out,
	})
	t.Cleanup(func() { _ = p.Close() })
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	ev := waitFor(t, p, ParrotSaid, &seen)
	if ev.Replied < 25*time.Millisecond {
		t.Errorf("Replied = %v, want ≥ 25ms (30 ms synthesis delay)", ev.Replied)
	}
	if ev.Audible <= 0 || ev.Audible >= 200*time.Millisecond {
		t.Errorf("Audible = %v, want between 0 and 200ms", ev.Audible)
	}
	if ev.EndOfTurnWait != 550*time.Millisecond {
		t.Errorf("EndOfTurnWait = %v, want 550ms", ev.EndOfTurnWait)
	}
}

// silentOut never plays: its position stays 0, as when a barge-in lands
// before any of the reply was heard.
type silentOut struct{ clockOut }

func (o *silentOut) Position() time.Duration { return 0 }

func TestParrotInterruptedBeforeHeardHasNoAudible(t *testing.T) {
	out := &silentOut{}
	p := NewParrot(ParrotConfig{
		Listener:   fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: heardText}}}),
		Speaker:    fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:        conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Headphones: true,
		Out:        out,
	})
	t.Cleanup(func() { _ = p.Close() })
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	waitFor(t, p, ParrotSpeaking, &seen)
	feed(t, p, true, 600*time.Millisecond)
	if ev := waitFor(t, p, ParrotInterrupted, &seen); ev.Audible != 0 {
		t.Fatalf("Audible = %v for a reply nobody heard", ev.Audible)
	}
}

// Holds that Parrot claims no end-of-turn wait when the listener decides
// the end of turn itself.
func TestParrotListenerDecidesEndOfTurn(t *testing.T) {
	p := NewParrot(ParrotConfig{
		Listener: fake.NewListener(fake.ListenerOptions{EndOfTurn: true,
			Turns: []fake.ScriptedTurn{{Final: heardText, EmitEndOfTurn: true}}}),
		Speaker: fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:     conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:     &clockOut{},
	})
	t.Cleanup(func() { _ = p.Close() })
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1800*time.Millisecond)
	if ev := waitFor(t, p, ParrotSaid, &seen); ev.EndOfTurnWait != 0 {
		t.Fatalf("EndOfTurnWait = %v, but the listener decides end of turn", ev.EndOfTurnWait)
	}
}

// Holds that audible measures from hand-off to playback starting, not to
// the next 20 ms progress tick.
func TestParrotAudibleIsNotQuantized(t *testing.T) {
	p, _ := newTestParrot(t, false)
	var seen []ParrotEvent
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)
	// clockOut starts playing the moment audio is enqueued.
	if ev := waitFor(t, p, ParrotSaid, &seen); ev.Audible <= 0 || ev.Audible > 5*time.Millisecond {
		t.Fatalf("Audible = %v, want under 5ms for an output that plays at once", ev.Audible)
	}
}

// failingSpeaker synthesizes its first sentence and fails on every later one.
type failingSpeaker struct {
	ntspeech.Speaker
	mu    sync.Mutex
	calls int
}

func (s *failingSpeaker) Synthesize(ctx context.Context, req ntspeech.SpeakRequest) (ntspeech.SpeechStream, error) {
	s.mu.Lock()
	s.calls++
	fail := s.calls > 1
	s.mu.Unlock()
	if fail {
		return nil, errors.New("503 from the speech service")
	}
	return s.Speaker.Synthesize(ctx, req)
}

// Holds that when a reply fails partway, half-duplex Parrot silences what it
// had queued before it listens again, so it never hears itself.
func TestParrotSilencesFailedReply(t *testing.T) {
	out := &clockOut{}
	p := NewParrot(ParrotConfig{
		Listener: fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{
			Final: "This first sentence has quite a lot of words to say out loud. The second one fails."}}}),
		Speaker: &failingSpeaker{Speaker: fake.NewSpeaker(fake.SpeakerOptions{})},
		VAD:     conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:     out,
	})
	t.Cleanup(func() { _ = p.Close() })
	feed(t, p, true, 600*time.Millisecond)
	feed(t, p, false, 1200*time.Millisecond)

	timeout := time.After(5 * time.Second)
	for failed := false; !failed; {
		select {
		case ev := <-p.Events():
			failed = ev.Kind == ParrotError
			if failed && ev.Turn != 1 {
				t.Errorf("the error names turn %d, want 1", ev.Turn)
			}
		case <-timeout:
			t.Fatal("the failed reply was never reported")
		}
	}
	for !p.tm.GateOpen() {
		if q := out.Queued(); q > 0 {
			t.Fatalf("%v of the failed reply is still queued to play", q)
		}
		select {
		case <-timeout:
			t.Fatal("Parrot never listened again")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if q := out.Queued(); q > 0 {
		t.Fatalf("listening with %v of the failed reply still to play", q)
	}
}

// Holds that events name the utterance they are about, also when a second one
// is heard before the first has been answered.
func TestParrotEventsNameTheirTurn(t *testing.T) {
	p := NewParrot(ParrotConfig{
		Listener: fake.NewListener(fake.ListenerOptions{}),
		Speaker:  fake.NewSpeaker(fake.SpeakerOptions{}),
		VAD:      conversation.NewEnergyVAD(conversation.EnergyVADOptions{}),
		Out:      &clockOut{},
	})
	t.Cleanup(func() { _ = p.Close() })
	p.mu.Lock()
	p.pending = []utterance{{turn: 2, text: "world"}}
	id := p.claimLocked(utterance{turn: 1, text: "hello"})
	p.mu.Unlock()
	p.startReply(id, "hello")
	var seen []ParrotEvent
	for i, want := range []string{"hello", "world"} {
		if ev := waitFor(t, p, ParrotSaid, &seen); ev.Turn != i+1 || ev.Text != want {
			t.Fatalf("said %q as turn %d, want %q as turn %d", ev.Text, ev.Turn, want, i+1)
		}
	}
}
