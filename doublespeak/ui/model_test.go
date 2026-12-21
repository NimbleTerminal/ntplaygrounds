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
