// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"nimbleterminal.dev/ntaudio/input"
	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/fake"
)

// countingListener counts the streams opened on it: audio leaves for a cloud
// listener only through one.
type countingListener struct {
	ntspeech.Listener
	opens atomic.Int32
}

func (l *countingListener) Open(ctx context.Context, cfg ntspeech.ListenConfig) (ntspeech.ListenStream, error) {
	l.opens.Add(1)
	return l.Listener.Open(ctx, cfg)
}

func TestRecordTranscribesOnlyWhenStopped(t *testing.T) {
	for _, abandon := range []bool{false, true} {
		mic, err := input.OpenSynthetic(input.Config{SampleRate: 16000, Channels: 1}.WithDefaults(), input.SynthVoiceFormant)
		if err != nil {
			t.Fatal(err)
		}
		defer mic.Close()
		l := &countingListener{Listener: fake.NewListener(fake.ListenerOptions{Turns: []fake.ScriptedTurn{{Final: "hello there"}}})}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stop := make(chan struct{})
		time.AfterFunc(200*time.Millisecond, func() {
			if abandon {
				cancel()
			} else {
				close(stop)
			}
		})
		text, err := record(ctx, stop, mic, l)
		if abandon {
			if !errors.Is(err, context.Canceled) || l.opens.Load() != 0 {
				t.Errorf("abandoned: err %v, %d streams opened; want canceled and none", err, l.opens.Load())
			}
		} else if err != nil || text != "hello there" {
			t.Errorf("stopped: %q, %v", text, err)
		}
	}
}
