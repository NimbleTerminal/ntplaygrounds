// Copyright (c) 2026 Neomantra Corp.

// Package engines picks doublespeak's speech engines through ntspeech's
// local-first resolver.
package engines

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/conversation"
	"nimbleterminal.dev/ntspeech/providers"
	"nimbleterminal.dev/ntspeech/providers/sherpa"
)

// ErrNoEngine means no speech-to-text or no text-to-speech engine could be
// used: no models, no Apple bridge, and no cloud keys.
var ErrNoEngine = errors.New("doublespeak: no speech engine available")

// Options chooses engines. Empty IDs let the resolver pick.
type Options struct {
	Listener     string
	Speaker      string
	RequireLocal bool
	ModelsDir    string
}

// Set is the engines doublespeak will use.
type Set struct {
	ListenerID string
	Listener   ntspeech.Listener
	// Speakers are every usable text-to-speech engine, or just the one
	// asked for; Telephone rotates through them.
	Speakers []core.EngineSpeaker
	VAD      conversation.VAD
	VADName  string
	// Report says what was chosen and why others were skipped.
	Report []string
}

// Resolve opens the engines o asks for, or the best available ones.
func Resolve(ctx context.Context, o Options) (Set, error) {
	res := providers.NewResolver(providers.Options{Sherpa: sherpa.Options{ModelsDir: o.ModelsDir}})
	var set Set

	l, rep, err := res.ResolveListener(ctx, ntspeech.ResolveConfig{ExplicitListener: o.Listener, RequireLocal: o.RequireLocal})
	if err != nil || l == nil {
		return Set{}, fmt.Errorf("%w: speech-to-text: %s", ErrNoEngine, why(rep, err))
	}
	set.ListenerID, set.Listener = rep.ChosenID, l
	set.Report = append(set.Report, "listener: "+rep.ChosenID+skipped(rep))

	if o.Speaker != "" {
		sp, rep, err := res.ResolveSpeaker(ctx, ntspeech.ResolveConfig{ExplicitSpeaker: o.Speaker, RequireLocal: o.RequireLocal})
		if err != nil || sp == nil {
			_ = set.Close()
			return Set{}, fmt.Errorf("%w: text-to-speech: %s", ErrNoEngine, why(rep, err))
		}
		set.Speakers = []core.EngineSpeaker{{ID: rep.ChosenID, Speaker: sp}}
	} else {
		var reasons []string
		for _, c := range res.SpeakerCandidates() {
			if c.ID == "fake" || (o.RequireLocal && c.Tier == ntspeech.TierKeyed) {
				continue
			}
			if c.Probe != nil {
				if ok, reason := c.Probe(); !ok {
					reasons = append(reasons, c.ID+": "+reason)
					continue
				}
			}
			sp, err := c.Open(ctx)
			if err != nil {
				reasons = append(reasons, c.ID+": "+err.Error())
				continue
			}
			set.Speakers = append(set.Speakers, core.EngineSpeaker{ID: c.ID, Speaker: sp})
		}
		if len(set.Speakers) == 0 {
			_ = set.Close()
			return Set{}, fmt.Errorf("%w: text-to-speech: %s", ErrNoEngine, strings.Join(reasons, "; "))
		}
	}
	ids := make([]string, len(set.Speakers))
	for i, s := range set.Speakers {
		ids[i] = s.ID
	}
	set.Report = append(set.Report, "speakers: "+strings.Join(ids, ", "))

	if vad, err := sherpa.NewSileroVAD(sherpa.Options{ModelsDir: o.ModelsDir}); err == nil {
		set.VAD, set.VADName = vad, "silero"
	} else {
		set.VAD, set.VADName = conversation.NewEnergyVAD(conversation.EnergyVADOptions{}), "energy"
	}
	set.Report = append(set.Report, "voice detection: "+set.VADName)
	return set, nil
}

// Close closes every engine in the set.
func (s Set) Close() error {
	var errs []error
	if s.Listener != nil {
		errs = append(errs, s.Listener.Close())
	}
	for _, sp := range s.Speakers {
		errs = append(errs, sp.Speaker.Close())
	}
	return errors.Join(errs...)
}

func why(rep ntspeech.ResolutionReport, err error) string {
	var parts []string
	if rep.DisabledReason != "" {
		parts = append(parts, rep.DisabledReason)
	}
	for _, s := range rep.Skipped {
		parts = append(parts, s.ID+": "+s.Reason)
	}
	if len(parts) == 0 && err != nil {
		parts = append(parts, err.Error())
	}
	return strings.Join(parts, "; ")
}

func skipped(rep ntspeech.ResolutionReport) string {
	if len(rep.Skipped) == 0 {
		return ""
	}
	ids := make([]string, len(rep.Skipped))
	for i, s := range rep.Skipped {
		ids[i] = s.ID
	}
	return " (skipped " + strings.Join(ids, ", ") + ")"
}
