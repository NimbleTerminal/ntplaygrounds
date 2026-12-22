// Copyright (c) 2026 Neomantra Corp.

package audio

import (
	"context"
	"math"
	"testing"
	"time"

	"nimbleterminal.dev/ntspeech"
)

func tone(rate int, d time.Duration) []int16 {
	n := int(int64(rate) * int64(d) / int64(time.Second))
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(8000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
	}
	return out
}

func newNullPlayer(t *testing.T) *Player {
	t.Helper()
	p, err := NewPlayer(PlayerOptions{NullBackend: true})
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func timedPlay(t *testing.T, p *Player, rate int) time.Duration {
	t.Helper()
	f := ntspeech.PCMFormat{SampleRate: rate, Channels: 1}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Play(ctx, tone(rate, 300*time.Millisecond), f); err != nil {
		t.Fatalf("Play at %d Hz: %v", rate, err)
	}
	return time.Since(start)
}

func TestPlayerPlaysAtRealSpeed(t *testing.T) {
	p := newNullPlayer(t)
	took := timedPlay(t, p, 16000)
	if took < 250*time.Millisecond || took > 2*time.Second {
		t.Fatalf("300 ms clip took %v", took)
	}
	if pos := p.Position(); pos < 280*time.Millisecond {
		t.Fatalf("Position after Play = %v, want ≥ 280ms", pos)
	}
}

func TestPlayerResamples(t *testing.T) {
	p := newNullPlayer(t)
	for _, rate := range []int{24000, 22050} {
		took := timedPlay(t, p, rate)
		if q := p.Queued(); q < 295*time.Millisecond || q > 305*time.Millisecond {
			t.Errorf("%d Hz: Queued = %v, want 300ms ± 5ms", rate, q)
		}
		if took < 250*time.Millisecond || took > 2*time.Second {
			t.Errorf("%d Hz: 300 ms clip took %v", rate, took)
		}
	}
}

func TestPlayerReset(t *testing.T) {
	p := newNullPlayer(t)
	if err := p.Enqueue(context.Background(), p.Reset(), tone(16000, 2*time.Second), ntspeech.PCMFormat{SampleRate: 16000, Channels: 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	p.Reset()
	deadline := time.Now().Add(50 * time.Millisecond)
	for time.Now().Before(deadline) && (p.Position() != 0 || p.Queued() != 0) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.Position() != 0 || p.Queued() != 0 {
		t.Fatalf("after Reset: Position %v, Queued %v", p.Position(), p.Queued())
	}
}

// Holds that canceling Play stops a long clip promptly, so another mode can
// take the player over.
func TestPlayerPlayCancels(t *testing.T) {
	p := newNullPlayer(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	err := p.Play(ctx, tone(24000, 6*time.Second), ntspeech.PCMFormat{SampleRate: 24000, Channels: 1})
	if err == nil {
		t.Fatal("canceled Play returned nil")
	}
	if took := time.Since(start); took > 600*time.Millisecond {
		t.Fatalf("Play took %v to stop after cancel at 300ms", took)
	}
}

// Holds that Reset silences speech that is still being written, whenever it
// lands: nothing of the old clip may carry into the new one.
func TestPlayerResetDuringEnqueue(t *testing.T) {
	p := newNullPlayer(t)
	f := ntspeech.PCMFormat{SampleRate: 48000, Channels: 1}
	speech := tone(48000, 1500*time.Millisecond)
	for i := range 300 {
		clip := p.Reset()
		done := make(chan error, 1)
		go func() { done <- p.Enqueue(context.Background(), clip, speech, f) }()
		time.Sleep(time.Duration(i%30) * 20 * time.Microsecond)
		p.Reset()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if q := p.Queued(); q != 0 {
			t.Fatalf("reset %d: %v of the old clip carried into the new one", i, q)
		}
	}
}
