// Copyright (c) 2026 Neomantra Corp.

package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
	"nimbleterminal.dev/ntspeech"
)

func ctrlR() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl} }

func contains(t *testing.T, view string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(view, w) {
			t.Errorf("view lacks %q:\n%s", w, view)
		}
	}
}

func TestTelephoneView(t *testing.T) {
	m := New(Options{Mode: "telephone", Engines: "sherpa → sherpa"})
	m.Update(StartedMsg{Text: "The quick brown fox jumps over the lazy dog."})
	for i, heard := range []string{
		"the quick brown fox jumps over the lazy dog",
		"the quick brown fox jumped over the lazy dog",
		"the quick brown fox jumped over the lazy doc",
	} {
		m.Update(RoundMsg{core.RoundResult{Round: i + 1, Label: "sherpa·default → sherpa", Heard: heard, WER: float64(i) / 9}})
	}
	contains(t, m.Render(), "doublespeak · telephone", "0  The quick brown fox jumps over the lazy dog.",
		"3  the quick brown fox jumped over the lazy doc", "WER  0%", "WER 11%", "WER 22%")
}

func TestParrotView(t *testing.T) {
	m := New(Options{Mode: "parrot"})
	contains(t, m.Render(), "doublespeak · parrot", "half-duplex")
	m = New(Options{Mode: "parrot", Headphones: true})
	contains(t, m.Render(), "barge-in")
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotHeard, Text: "could you say that back"}})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotInterrupted, Text: "could you", Played: 1200 * time.Millisecond}})
	contains(t, m.Render(), "you    could you say that back", "interrupted after 1.2 s")
}

func TestNoEngineView(t *testing.T) {
	m := New(Options{Mode: "telephone", Err: errors.New("doublespeak: no speech engine available: sherpa: no models")})
	contains(t, m.Render(), "no speech engine", "NTSPEECH_MODELS_DIR")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd == nil {
		t.Fatal("q did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q did not quit")
	}
}

func TestTelephoneSpokenInput(t *testing.T) {
	started := make(chan string, 1)
	m := New(Options{
		Mode: "telephone",
		StartTelephone: func(_ context.Context, text string, _ func(core.RoundResult)) error {
			started <- text
			return nil
		},
		Record: func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "hello there", nil
		},
	})
	m.Update(ctrlR())
	contains(t, m.Render(), "● recording")
	m.Update(ctrlR())
	m.Update(RecordedMsg{Text: "hello there"})
	select {
	case got := <-started:
		if got != "hello there" {
			t.Fatalf("Telephone started with %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a recorded sentence did not start Telephone")
	}
	contains(t, m.Render(), "0  hello there")
}

// Holds that a recording finished after switching to Parrot does not start
// Telephone there.
func TestRecordingDroppedAfterSwitchingMode(t *testing.T) {
	started := make(chan string, 1)
	m := New(Options{
		Mode: "telephone",
		StartTelephone: func(_ context.Context, text string, _ func(core.RoundResult)) error {
			started <- text
			return nil
		},
		Record: func(ctx context.Context) (string, error) { <-ctx.Done(); return "hello there", nil },
	})
	m.Update(ctrlR())
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(RecordedMsg{Text: "hello there"})
	select {
	case got := <-started:
		t.Fatalf("Telephone started with %q in %s mode", got, m.mode)
	case <-time.After(200 * time.Millisecond):
	}
}

// Holds that enter while recording stops the recording instead of starting
// a run with whatever is in the input, so only one run starts.
func TestEnterWhileRecordingStartsOneRun(t *testing.T) {
	started := make(chan string, 4)
	m := New(Options{
		Mode: "telephone",
		StartTelephone: func(ctx context.Context, text string, _ func(core.RoundResult)) error {
			started <- text
			<-ctx.Done()
			return nil
		},
		Record: func(ctx context.Context) (string, error) { <-ctx.Done(); return "spoken sentence", nil },
	})
	m.input.SetValue("old sentence")
	m.Update(ctrlR())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(RecordedMsg{Text: "spoken sentence"})
	var runs []string
	timeout := time.After(300 * time.Millisecond)
loop:
	for {
		select {
		case s := <-started:
			runs = append(runs, s)
		case <-timeout:
			break loop
		}
	}
	if len(runs) != 1 || runs[0] != "spoken sentence" {
		t.Fatalf("runs started: %q, want just the spoken sentence", runs)
	}
}

func timedRound(n int) core.RoundResult {
	return core.RoundResult{Round: n, Label: "apple·default → apple", Heard: "tea or coffee", Engine: "apple", ListenerID: "apple",
		Audio:      ntspeech.SynthesisResult{FirstAudioAfter: 140 * time.Millisecond, TotalAfter: 310 * time.Millisecond, AudioDuration: 1940 * time.Millisecond},
		Transcribe: 220 * time.Millisecond}
}

func TestTelephoneViewShowsLatency(t *testing.T) {
	m := New(Options{Mode: "telephone"})
	m.Update(StartedMsg{Text: "Tea or coffee?"})
	m.Update(RoundMsg{timedRound(1)})
	view := m.Render()
	lines := strings.Split(view, "\n")
	for i, l := range lines {
		if strings.Contains(l, "1  tea or coffee") {
			if i+1 >= len(lines) || !strings.Contains(lines[i+1], "speak: first audio 140 ms") {
				t.Fatalf("no latency line under the round:\n%s", view)
			}
		}
	}
	m.Update(DoneMsg{})
	contains(t, m.Render(), "apple  median first audio 140 ms", "(listener)  median transcribe 220 ms")
}

func TestCanceledRunStillSummarized(t *testing.T) {
	m := New(Options{Mode: "telephone"})
	m.Update(StartedMsg{Text: "Tea or coffee?"})
	m.Update(RoundMsg{timedRound(1)})
	m.Update(RoundMsg{timedRound(2)})
	m.Update(DoneMsg{Err: nil})
	contains(t, m.Render(), "2 rounds")
}

func TestParrotViewShowsLatency(t *testing.T) {
	m := New(Options{Mode: "parrot"})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotHeard, Text: "tea or coffee"}})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotSaid, Text: "tea or coffee",
		Replied: 420 * time.Millisecond, Audible: 60 * time.Millisecond, EndOfTurnWait: 550 * time.Millisecond}})
	contains(t, m.Render(), "replied 420 ms after transcript, audible +60 ms (+550 ms end-of-turn wait)")

	m = New(Options{Mode: "parrot"})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotHeard, Text: "tea or coffee"}})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotSaid, Text: "tea or coffee",
		Replied: 420 * time.Millisecond, EndOfTurnWait: 550 * time.Millisecond}})
	view := m.Render()
	contains(t, view, "replied 420 ms after transcript (+550 ms end-of-turn wait)")
	if strings.Contains(view, "audible") {
		t.Errorf("unheard reply claims audible:\n%s", view)
	}
}

// Holds that the screen claims no reply time for a reply cut off before any
// audio, and no end-of-turn wait when the listener decides it.
func TestParrotViewOmitsUnmeasuredLatency(t *testing.T) {
	m := New(Options{Mode: "parrot", Headphones: true})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotHeard, Text: "tea or coffee"}})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotInterrupted, EndOfTurnWait: 550 * time.Millisecond}})
	if v := m.Render(); strings.Contains(v, "replied 0 ms") {
		t.Errorf("claims a reply time for a reply with no audio:\n%s", v)
	}
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotHeard, Text: "again"}})
	m.Update(ParrotMsg{core.ParrotEvent{Kind: core.ParrotSaid, Text: "again", Replied: 300 * time.Millisecond}})
	v := m.Render()
	contains(t, v, "replied 300 ms after transcript (the listener decides when you have finished)")
	if strings.Contains(v, "+0 ms end-of-turn") {
		t.Errorf("claims a 0 ms end-of-turn wait:\n%s", v)
	}
}
