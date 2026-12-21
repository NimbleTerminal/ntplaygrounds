// Copyright (c) 2026 Neomantra Corp.

// Package core holds doublespeak's two modes, Telephone and Parrot, written
// against ntspeech's interfaces only: no devices and no UI.
package core

import (
	"context"
	"strings"
	"time"

	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/bench"
)

// Round is one speak-then-transcribe step of Telephone.
type Round struct {
	Label      string // shown to the user, e.g. "sherpa·narrator → apple"
	Engine     string // the speaker's provider ID
	ListenerID string
	Speaker    ntspeech.Speaker
	Voice      ntspeech.VoiceID
	Listener   ntspeech.Listener
}

// RoundResult is what one round said, what came back, and how far the
// transcript has drifted from the original.
type RoundResult struct {
	Round int // 1-based
	Label string
	Said  string // the text the speaker was given
	Heard string // the listener's transcript of that speech
	WER   float64
	Audio ntspeech.SynthesisResult // with its synthesis timings

	Engine     string
	ListenerID string
	// Transcribe is how long the listener took to produce its final
	// transcript. Telephone feeds it the audio as fast as it will take it,
	// so this is processing speed, not live responsiveness.
	Transcribe time.Duration
}

// Telephone passes a sentence through its Rounds in order, each round
// speaking the previous round's transcript.
type Telephone struct {
	Rounds []Round
	// Play, if set, plays each round's speech before it is transcribed.
	Play func(ctx context.Context, audio ntspeech.SynthesisResult) error
	// OnRound, if set, is called after each round.
	OnRound func(RoundResult)
}

// Run plays the game from original and returns every round's result. A round
// that hears nothing ends the run there, at a word error rate of 1, since
// there is nothing left to say.
func (t Telephone) Run(ctx context.Context, original string) ([]RoundResult, error) {
	var results []RoundResult
	said := original
	for i, r := range t.Rounds {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		audio, err := ntspeech.SynthesizeAll(ctx, r.Speaker, ntspeech.SpeakRequest{Text: said, Voice: r.Voice})
		if err != nil {
			return results, err
		}
		if t.Play != nil {
			if err := t.Play(ctx, audio); err != nil {
				return results, err
			}
		}
		tr, err := ntspeech.TranscribePCM(ctx, r.Listener, audio.Samples, audio.Format, ntspeech.ListenConfig{})
		if err != nil {
			return results, err
		}
		heard := strings.TrimSpace(tr.Text)
		wer := 1.0
		if heard != "" {
			wer = bench.ComputeWER(original, heard).WER
		}
		res := RoundResult{Round: i + 1, Label: r.Label, Said: said, Heard: heard, WER: wer, Audio: audio,
			Engine: r.Engine, ListenerID: r.ListenerID, Transcribe: tr.FinalAfter}
		results = append(results, res)
		if t.OnRound != nil {
			t.OnRound(res)
		}
		if heard == "" {
			return results, nil
		}
		said = heard
	}
	return results, nil
}
