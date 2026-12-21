// Copyright (c) 2026 Neomantra Corp.

package audio

import (
	"context"
	"sync"
	"testing"
	"time"

	"nimbleterminal.dev/ntaudio/input"
	"nimbleterminal.dev/ntspeech"
)

func TestPumpMicSynthetic(t *testing.T) {
	s, err := input.OpenSynthetic(input.Config{SampleRate: 16000, Channels: 1}.WithDefaults(), input.SynthVoiceFormant)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	var mu sync.Mutex
	var total int
	var loud bool
	err = PumpMic(ctx, s, 10*time.Millisecond, func(samples []int16, f ntspeech.PCMFormat) {
		mu.Lock()
		defer mu.Unlock()
		if f.SampleRate != 16000 || f.Channels != 1 {
			t.Errorf("chunk format = %+v", f)
		}
		total += len(samples)
		if ntspeech.RMS(samples) > 0 {
			loud = true
		}
	})
	if err != nil && err != context.DeadlineExceeded {
		t.Fatalf("PumpMic = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := time.Duration(total) * time.Second / 16000; got < 200*time.Millisecond {
		t.Fatalf("delivered %v of audio in 300 ms, want ≥ 200ms", got)
	}
	if !loud {
		t.Fatal("every chunk was silent")
	}
}
