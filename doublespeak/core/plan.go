// Copyright (c) 2026 Neomantra Corp.

package core

import "nimbleterminal.dev/ntspeech"

// EngineSpeaker is a text-to-speech engine and its provider ID.
type EngineSpeaker struct {
	ID      string
	Speaker ntspeech.Speaker
}

// CatalogVoices are ntspeech's neutral voice names, which mean the same
// voice on every engine.
var CatalogVoices = []ntspeech.VoiceID{"default", "specialist", "narrator", "terminal", "cybers.aria", "cybers.jax"}

// PlanRounds plans n Telephone rounds that rotate through speakers and
// voices independently, so both change from round to round, all heard by
// one listener.
func PlanRounds(speakers []EngineSpeaker, voices []ntspeech.VoiceID, listenerID string, listener ntspeech.Listener, n int) []Round {
	if len(speakers) == 0 || len(voices) == 0 {
		return nil
	}
	rounds := make([]Round, n)
	for i := range rounds {
		sp := speakers[i%len(speakers)]
		v := voices[i%len(voices)]
		rounds[i] = Round{
			Label:      sp.ID + "·" + string(v) + " → " + listenerID,
			Engine:     sp.ID,
			ListenerID: listenerID,
			Speaker:    sp.Speaker,
			Voice:      v,
			Listener:   listener,
		}
	}
	return rounds
}
