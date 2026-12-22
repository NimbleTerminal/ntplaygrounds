// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"strings"
	"testing"
	"time"

	"nimbleterminal.dev/ntspeech"
)

const ms = time.Millisecond

func TestFormatRoundLatency(t *testing.T) {
	r := RoundResult{Audio: ntspeech.SynthesisResult{FirstAudioAfter: 140 * ms, TotalAfter: 310 * ms, AudioDuration: 1940 * ms}, Transcribe: 220 * ms}
	if got, want := FormatRoundLatency(r), "speak: first audio 140 ms · done 310 ms · 1.9 s of audio (rtf 0.16) · transcribe 220 ms"; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	r.Audio.AudioDuration = 0
	got := FormatRoundLatency(r)
	if !strings.Contains(got, "(rtf –)") || !strings.Contains(got, "first audio –") || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
		t.Fatalf("zero-length audio: %q", got)
	}
}

func round(engine string, first, total, audio, transcribe time.Duration) RoundResult {
	return RoundResult{Engine: engine, ListenerID: "lis",
		Audio:      ntspeech.SynthesisResult{FirstAudioAfter: first, TotalAfter: total, AudioDuration: audio},
		Transcribe: transcribe}
}

func TestSummarizeLatency(t *testing.T) {
	s := SummarizeLatency([]RoundResult{
		round("a", 100*ms, 200*ms, 1000*ms, 50*ms),
		round("b", 100*ms, 300*ms, 1000*ms, 60*ms),
		round("a", 300*ms, 400*ms, 1000*ms, 70*ms),
		round("b", 200*ms, 500*ms, 1000*ms, 80*ms),
		round("a", 200*ms, 300*ms, 1000*ms, 90*ms),
	})
	if len(s.Speakers) != 2 || s.Speakers[0].Engine != "a" || s.Speakers[1].Engine != "b" {
		t.Fatalf("speakers = %+v", s.Speakers)
	}
	a, b := s.Speakers[0], s.Speakers[1]
	if a.FirstAudio != 200*ms || a.Done != 300*ms || a.Rounds != 3 {
		t.Errorf("a = %+v", a)
	}
	if b.FirstAudio != 150*ms || b.Done != 400*ms || b.Rounds != 2 {
		t.Errorf("b (even count, mean of middles) = %+v", b)
	}
	if s.ListenerID != "lis" || s.Transcribe != 70*ms {
		t.Errorf("listener = %q %v", s.ListenerID, s.Transcribe)
	}
	lines := FormatRunLatency(s)
	if lines[0] != "a  median first audio 200 ms · done 300 ms · rtf 0.30 · 3 rounds" {
		t.Errorf("first line %q", lines[0])
	}
	if last := lines[len(lines)-1]; last != "lis (listener)  median transcribe 70 ms" {
		t.Errorf("last line %q", last)
	}
}

// A round that produced no audio has no first-audio time; it must not pull
// the engine's median down.
func TestSummarizeSkipsSilentRounds(t *testing.T) {
	s := SummarizeLatency([]RoundResult{
		round("a", 100*ms, 200*ms, 1000*ms, 50*ms),
		round("a", 0, 180*ms, 0, 50*ms),
	})
	if got := s.Speakers[0].FirstAudio; got != 100*ms {
		t.Fatalf("median first audio = %v, want 100ms (the silent round skipped)", got)
	}
}

// An engine that never produced audio has no first-audio time to show.
func TestFormatRunLatencySilentEngine(t *testing.T) {
	lines := FormatRunLatency(SummarizeLatency([]RoundResult{round("a", 0, 180*ms, 0, 50*ms)}))
	if want := "a  median first audio – · done 180 ms · rtf – · 1 round"; lines[0] != want {
		t.Fatalf("got %q, want %q", lines[0], want)
	}
}
