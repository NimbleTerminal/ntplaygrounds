// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"nimbleterminal.dev/booba"
	"nimbleterminal.dev/ntaudio/input"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/audio"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/engines"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/ui"
	"nimbleterminal.dev/ntspeech"
)

// runTUI runs the interactive screen.
func runTUI(ctx context.Context, cfg Config) error {
	set, err := engines.Resolve(ctx, engineOptions(cfg))
	if err != nil {
		return booba.Run(ui.New(ui.Options{Mode: cfg.Mode, Err: err}))
	}
	defer set.Close()

	ids := make([]string, len(set.Speakers))
	for i, s := range set.Speakers {
		ids[i] = s.ID
	}
	header := strings.Join(ids, "/") + " → " + set.ListenerID
	parrotHeader := ids[0] + " → " + set.ListenerID
	player, perr := audio.NewPlayer(audio.PlayerOptions{})
	if perr != nil {
		header += " · no audio output: " + perr.Error()
		parrotHeader += " · no audio output: " + perr.Error()
	} else {
		defer player.Close()
	}

	// One mode at a time owns the player: switching modes cancels the old
	// one, which lets go here once its audio has stopped.
	var owner sync.Mutex
	opts := ui.Options{
		Mode:          cfg.Mode,
		Headphones:    cfg.Headphones,
		Engines:       header,
		ParrotEngines: parrotHeader,
		StartTelephone: func(ctx context.Context, text string, onRound func(core.RoundResult)) error {
			owner.Lock()
			defer owner.Unlock()
			t := core.Telephone{
				Rounds:  core.PlanRounds(set.Speakers, voices(cfg), set.ListenerID, set.Listener, cfg.Rounds),
				OnRound: onRound,
			}
			if player != nil {
				t.Play = func(ctx context.Context, a ntspeech.SynthesisResult) error {
					return player.Play(ctx, a.Samples, a.Format)
				}
			}
			_, err := t.Run(ctx, text)
			return err
		},
		Record: func(ctx context.Context, stop <-chan struct{}) (string, error) {
			mic, err := audio.OpenMic(context.Background())
			if err != nil {
				return "", fmt.Errorf("microphone: %w", err)
			}
			defer mic.Close()
			return record(ctx, stop, mic, set.Listener)
		},
	}
	if player != nil {
		opts.StartParrot = func(ctx context.Context, onEvent func(core.ParrotEvent)) error {
			owner.Lock()
			defer owner.Unlock()
			if ctx.Err() != nil {
				return nil
			}
			return parrot(ctx, cfg, set, player, onEvent)
		}
	}
	return booba.Run(ui.New(opts))
}

// record captures mic until stop closes and transcribes it. If ctx ends first
// the recording was abandoned, and none of it reaches the listener, which may
// be a cloud service.
func record(ctx context.Context, stop <-chan struct{}, mic input.Stream, l ntspeech.Listener) (string, error) {
	pumpCtx, stopPump := context.WithCancel(ctx)
	defer stopPump()
	go func() {
		select {
		case <-stop:
			stopPump()
		case <-pumpCtx.Done():
		}
	}()
	var mu sync.Mutex
	var samples []int16
	var format ntspeech.PCMFormat
	err := audio.PumpMic(pumpCtx, mic, 20*time.Millisecond, func(s []int16, f ntspeech.PCMFormat) {
		mu.Lock()
		samples, format = append(samples, s...), f
		mu.Unlock()
	})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		return "", err
	}
	mu.Lock()
	defer mu.Unlock()
	if len(samples) == 0 {
		return "", nil
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tr, err := ntspeech.TranscribePCM(tctx, l, samples, format, ntspeech.ListenConfig{})
	return tr.Text, err
}

// parrot runs Parrot on the microphone until ctx ends.
func parrot(ctx context.Context, cfg Config, set engines.Set, player *audio.Player, onEvent func(core.ParrotEvent)) error {
	mic, err := audio.OpenMic(ctx)
	if err != nil {
		return fmt.Errorf("microphone: %w", err)
	}
	defer mic.Close()
	voice := ntspeech.VoiceID(cfg.Voice)
	if voice == "" {
		voice = "cybers.aria"
	}
	p := core.NewParrot(core.ParrotConfig{
		Listener:   set.Listener,
		Speaker:    set.Speakers[0].Speaker,
		VAD:        set.VAD,
		Voice:      voice,
		Headphones: cfg.Headphones,
		Out:        player,
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range p.Events() {
			onEvent(ev)
		}
	}()
	err = audio.PumpMic(ctx, mic, 20*time.Millisecond, func(s []int16, f ntspeech.PCMFormat) {
		_ = p.PushAudio(ctx, s, f)
	})
	// Close Parrot before silencing the player, so no reply audio is
	// written after the Reset.
	_ = p.Close()
	player.Reset()
	<-done
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
