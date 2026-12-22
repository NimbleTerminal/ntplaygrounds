// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// EngineLatency is one speaker engine's median timings over a run.
type EngineLatency struct {
	Engine     string
	Rounds     int
	FirstAudio time.Duration // until synthesis produced its first audio
	Done       time.Duration // until synthesis finished
	RTF        float64       // synthesis time / audio length; NaN when no round had audio
}

// RunLatency summarizes a Telephone run's timings.
type RunLatency struct {
	Speakers   []EngineLatency // in the order the engines first spoke
	ListenerID string
	Transcribe time.Duration // median
}

// SummarizeLatency takes the median of each engine's timings, and of the
// listener's, over results.
func SummarizeLatency(results []RoundResult) RunLatency {
	var s RunLatency
	type acc struct {
		first, done []time.Duration
		rtf         []float64
		n           int
	}
	byEngine := map[string]*acc{}
	var order []string
	var transcribe []time.Duration
	for _, r := range results {
		a := byEngine[r.Engine]
		if a == nil {
			a = &acc{}
			byEngine[r.Engine] = a
			order = append(order, r.Engine)
		}
		if r.Audio.AudioDuration > 0 { // a silent round has no first audio
			a.first = append(a.first, r.Audio.FirstAudioAfter)
		}
		a.n++
		a.done = append(a.done, r.Audio.TotalAfter)
		if x, ok := rtf(r); ok {
			a.rtf = append(a.rtf, x)
		}
		transcribe = append(transcribe, r.Transcribe)
		if s.ListenerID == "" {
			s.ListenerID = r.ListenerID
		}
	}
	for _, e := range order {
		a := byEngine[e]
		s.Speakers = append(s.Speakers, EngineLatency{
			Engine:     e,
			Rounds:     a.n,
			FirstAudio: medianDuration(a.first),
			Done:       medianDuration(a.done),
			RTF:        medianFloat(a.rtf),
		})
	}
	s.Transcribe = medianDuration(transcribe)
	return s
}

// FormatRoundLatency is one round's timings, for under its line.
func FormatRoundLatency(r RoundResult) string {
	first := "–"
	if r.Audio.AudioDuration > 0 {
		first = fmtMS(r.Audio.FirstAudioAfter)
	}
	return fmt.Sprintf("speak: first audio %s · done %s · %.1f s of audio (rtf %s) · transcribe %s",
		first, fmtMS(r.Audio.TotalAfter), r.Audio.AudioDuration.Seconds(),
		fmtRTF(rtfOrNaN(r)), fmtMS(r.Transcribe))
}

// FormatRunLatency is one line per speaker engine, then one for the listener.
func FormatRunLatency(s RunLatency) []string {
	var lines []string
	for _, e := range s.Speakers {
		unit := "rounds"
		if e.Rounds == 1 {
			unit = "round"
		}
		first := "–"
		if !math.IsNaN(e.RTF) { // some round had audio
			first = fmtMS(e.FirstAudio)
		}
		lines = append(lines, fmt.Sprintf("%s  median first audio %s · done %s · rtf %s · %d %s",
			e.Engine, first, fmtMS(e.Done), fmtRTF(e.RTF), e.Rounds, unit))
	}
	if s.ListenerID != "" {
		lines = append(lines, fmt.Sprintf("%s (listener)  median transcribe %s", s.ListenerID, fmtMS(s.Transcribe)))
	}
	return lines
}

func rtf(r RoundResult) (float64, bool) {
	if r.Audio.AudioDuration <= 0 {
		return 0, false
	}
	return r.Audio.TotalAfter.Seconds() / r.Audio.AudioDuration.Seconds(), true
}

func rtfOrNaN(r RoundResult) float64 {
	if x, ok := rtf(r); ok {
		return x
	}
	return math.NaN()
}

func fmtMS(d time.Duration) string {
	return fmt.Sprintf("%d ms", d.Round(time.Millisecond).Milliseconds())
}

func fmtRTF(x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return "–"
	}
	return fmt.Sprintf("%.2f", x)
}

// medianDuration is the middle value, or the mean of the two middle values.
func medianDuration(v []time.Duration) time.Duration {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func medianFloat(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := slices.Clone(v)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}
