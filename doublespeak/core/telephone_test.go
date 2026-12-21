// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/fake"
)

// recordingSpeaker records every text it is asked to say.
type recordingSpeaker struct {
	ntspeech.Speaker
	mu    sync.Mutex
	texts []string
}

func (r *recordingSpeaker) Synthesize(ctx context.Context, req ntspeech.SpeakRequest) (ntspeech.SpeechStream, error) {
	r.mu.Lock()
	r.texts = append(r.texts, req.Text)
	r.mu.Unlock()
	return r.Speaker.Synthesize(ctx, req)
}

func scriptedRounds(n int, finals ...string) ([]Round, *recordingSpeaker) {
	turns := make([]fake.ScriptedTurn, len(finals))
	for i, f := range finals {
		turns[i] = fake.ScriptedTurn{Final: f}
	}
	sp := &recordingSpeaker{Speaker: fake.NewSpeaker(fake.SpeakerOptions{})}
	l := fake.NewListener(fake.ListenerOptions{AlwaysRecognize: true, Turns: turns})
	rounds := make([]Round, n)
	for i := range rounds {
		rounds[i] = Round{Label: "fake", Speaker: sp, Voice: "default", Listener: l}
	}
	return rounds, sp
}

func TestTelephoneDriftAgainstOriginal(t *testing.T) {
	rounds, _ := scriptedRounds(3,
		"the quick brown fox jumps over the lazy dog",
		"the quick brown fox jumped over the lazy dog",
		"the quick brown fox jumped over the lazy doc")
	var seen []int
	var played int
	tel := Telephone{
		Rounds:  rounds,
		OnRound: func(r RoundResult) { seen = append(seen, r.Round) },
		Play: func(_ context.Context, a ntspeech.SynthesisResult) error {
			if len(a.Samples) == 0 {
				t.Error("Play got no samples")
			}
			played++
			return nil
		},
	}
	res, err := tel.Run(context.Background(), "The quick brown fox jumps over the lazy dog.")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("got %d rounds, want 3", len(res))
	}
	wantWER := []float64{0, 1.0 / 9, 2.0 / 9}
	for i, r := range res {
		if r.Round != i+1 {
			t.Errorf("round %d numbered %d", i+1, r.Round)
		}
		if math.Abs(r.WER-wantWER[i]) > 1e-9 {
			t.Errorf("round %d WER = %v, want %v", i+1, r.WER, wantWER[i])
		}
	}
	if res[1].Said != res[0].Heard {
		t.Errorf("round 2 said %q, want round 1's transcript %q", res[1].Said, res[0].Heard)
	}
	if len(seen) != 3 || seen[0] != 1 || seen[2] != 3 {
		t.Errorf("OnRound calls = %v", seen)
	}
	if played != 3 {
		t.Errorf("Play called %d times, want 3", played)
	}
}

func TestTelephoneStopsWhenNothingHeard(t *testing.T) {
	rounds, sp := scriptedRounds(4, "hello there", "")
	res, err := Telephone{Rounds: rounds}.Run(context.Background(), "Hello there.")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("got %d rounds, want 2 (stop after hearing nothing)", len(res))
	}
	if last := res[1]; last.Heard != "" || last.WER != 1 {
		t.Fatalf("last round = %+v, want empty transcript at WER 1", last)
	}
	for _, s := range sp.texts {
		if s == "" {
			t.Fatalf("speaker was asked to say empty text: %q", sp.texts)
		}
	}
}

func TestTelephoneCanceled(t *testing.T) {
	rounds, _ := scriptedRounds(3, "a", "b", "c")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res, err := Telephone{Rounds: rounds, OnRound: func(RoundResult) { cancel() }}.Run(ctx, "a")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if len(res) != 1 {
		t.Fatalf("got %d rounds, want 1", len(res))
	}
}

func TestTelephoneKeepsTimings(t *testing.T) {
	sp := fake.NewSpeaker(fake.SpeakerOptions{ChunkDelay: 5 * time.Millisecond})
	l := fake.NewListener(fake.ListenerOptions{AlwaysRecognize: true})
	rounds := PlanRounds([]EngineSpeaker{{ID: "eng", Speaker: sp}}, CatalogVoices, "lis", l, 1)
	res, err := Telephone{Rounds: rounds}.Run(context.Background(), "hello nimble terminal")
	if err != nil {
		t.Fatal(err)
	}
	r := res[0]
	if r.Audio.FirstAudioAfter <= 0 || r.Audio.TotalAfter < r.Audio.FirstAudioAfter || r.Audio.AudioDuration <= 0 {
		t.Fatalf("synthesis timings = %+v", r.Audio)
	}
	if r.Transcribe <= 0 {
		t.Fatalf("Transcribe = %v", r.Transcribe)
	}
	if r.Engine != "eng" || r.ListenerID != "lis" {
		t.Fatalf("engine/listener = %q/%q", r.Engine, r.ListenerID)
	}
}
