// Copyright (c) 2026 Neomantra Corp.

package audio

import (
	"context"
	"time"

	"nimbleterminal.dev/ntaudio/input"
	inma "nimbleterminal.dev/ntaudio/input/miniaudio"
	"nimbleterminal.dev/ntspeech"
)

// OpenMic opens the default microphone at 16 kHz mono, ntspeech's canonical
// rate. The device may negotiate another; PumpMic reports what it delivers.
func OpenMic(ctx context.Context) (input.Stream, error) {
	return inma.Open(ctx, input.Config{SampleRate: 16000, Channels: 1, PeriodFrames: 320}.WithDefaults())
}

// PumpMic reads s every interval and delivers what it captured as 16-bit
// PCM in the stream's own format, until ctx ends or a read fails.
func PumpMic(ctx context.Context, s input.Stream, every time.Duration, deliver func([]int16, ntspeech.PCMFormat)) error {
	tick := time.NewTicker(every)
	defer tick.Stop()
	var buf []float32
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		ch := max(s.Channels(), 1)
		f := ntspeech.PCMFormat{SampleRate: s.SampleRate(), Channels: ch}
		for {
			if want := 4096 * ch; len(buf) != want {
				buf = make([]float32, want)
			}
			n, err := s.ReadFloat32(buf)
			if err != nil {
				return err
			}
			if n <= 0 {
				break
			}
			deliver(ntspeech.Float32ToInt16(nil, buf[:n*ch]), f)
		}
	}
}
