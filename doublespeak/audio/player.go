// Copyright (c) 2026 Neomantra Corp.

// Package audio plays and captures doublespeak's audio through ntaudio;
// ntspeech never touches devices itself.
package audio

import (
	"context"
	"errors"
	"sync"
	"time"

	"nimbleterminal.dev/ntaudio"
	"nimbleterminal.dev/ntaudio/engine"
	"nimbleterminal.dev/ntaudio/output"
	outma "nimbleterminal.dev/ntaudio/output/miniaudio"
	"nimbleterminal.dev/ntaudio/source/pcm"
	"nimbleterminal.dev/ntspeech"
)

// PlayerOptions configures a Player.
type PlayerOptions struct {
	// NullBackend plays to miniaudio's silent null device, at real speed.
	NullBackend bool
}

// Player plays mono speech of any sample rate through the default output
// device, one clip at a time, and reports how much of the current clip has
// actually been heard.
type Player struct {
	src *pcm.Source
	out *outma.Output

	mu     sync.Mutex
	gen    uint64
	queued time.Duration // audio written to the current clip
}

const playerRate = ntaudio.SampleRate // 48 kHz, the engine's rate

// NewPlayer opens the output device.
func NewPlayer(o PlayerOptions) (*Player, error) {
	src, err := pcm.New(pcm.Config{
		SampleRate:     playerRate,
		Channels:       1,
		EngineRate:     ntaudio.SampleRate,
		JitterBuffer:   40 * time.Millisecond,
		BufferCapacity: 2 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	eng := engine.New(engine.Config{SampleRate: ntaudio.SampleRate})
	gb := engine.NewGraphBuilder(512)
	gb.AddChannel(1, engine.NewPCMSourceNode(2, src), 0, 1, 0, nil)
	eng.SwapGraph(gb.Build())
	out := outma.NewWithOptions(outma.Options{NullBackend: o.NullBackend})
	if err := out.Start(eng, output.Config{SampleRate: ntaudio.SampleRate, PeriodFrames: 256}); err != nil {
		_ = src.Close()
		return nil, err
	}
	return &Player{src: src, out: out, gen: 1}, nil
}

// Enqueue appends speech to clip, the value Reset returned when it began,
// blocking while the buffer is full. It drops the rest when ctx ends or once
// clip is no longer the current one, so a Reset silences speech still being
// written.
func (p *Player) Enqueue(ctx context.Context, clip uint64, samples []int16, f ntspeech.PCMFormat) error {
	f = f.WithDefaults()
	mono, err := ntspeech.DownmixMono(nil, samples, f.Channels)
	if err != nil {
		return err
	}
	if f.SampleRate != playerRate {
		if mono, err = ntspeech.ResampleMono(nil, mono, f.SampleRate, playerRate); err != nil {
			return err
		}
	}
	const chunk = playerRate / 50 // 20 ms
	for len(mono) > 0 {
		n := min(chunk, len(mono))
		p.mu.Lock()
		current, pts := p.gen == clip, p.queued
		p.mu.Unlock()
		if !current {
			return nil
		}
		// The source drops a write whose generation a Flush has passed.
		ok, err := p.src.WriteInt16(mono[:n], pcm.ChunkMeta{Generation: clip, PTS: pts, Discontinuity: pts == 0})
		if err != nil {
			return err
		}
		if !ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Millisecond):
			}
			continue
		}
		p.mu.Lock()
		if p.gen != clip {
			p.mu.Unlock()
			return nil
		}
		p.queued += time.Duration(n) * time.Second / playerRate
		p.mu.Unlock()
		mono = mono[n:]
	}
	// Let a tail shorter than the jitter buffer play out; the next write
	// clears this.
	p.src.MarkEOF()
	return nil
}

// Position is how much of the current clip has been heard.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	gen, queued := p.gen, p.queued
	p.mu.Unlock()
	if queued == 0 {
		return 0
	}
	t, g, ok := p.src.AudibleMediaTimeGen(p.out.Clock())
	if !ok || g != gen || t < 0 {
		return 0
	}
	return min(t, queued)
}

// Queued is how much audio the current clip holds.
func (p *Player) Queued() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queued
}

// Reset silences the current clip at once and starts a new one at 0. It
// returns the new clip, for Enqueue.
func (p *Player) Reset() uint64 {
	p.mu.Lock()
	p.gen++
	p.queued = 0
	gen := p.gen
	p.mu.Unlock()
	p.src.Flush(gen)
	return gen
}

// Play plays one clip from the start and returns once it has been heard.
func (p *Player) Play(ctx context.Context, samples []int16, f ntspeech.PCMFormat) error {
	clip := p.Reset()
	if err := p.Enqueue(ctx, clip, samples, f); err != nil {
		p.Reset()
		return err
	}
	queued := p.Queued()
	deadline := time.Now().Add(queued + 2*time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if p.Position() >= queued-20*time.Millisecond {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("audio: playback stalled")
		}
		select {
		case <-ctx.Done():
			p.Reset()
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Close stops the output device.
func (p *Player) Close() error {
	err := p.out.Stop()
	return errors.Join(err, p.src.Close())
}
