// Copyright (c) 2026 Neomantra Corp.

package core

import (
	"testing"

	"nimbleterminal.dev/ntspeech"
	"nimbleterminal.dev/ntspeech/fake"
)

func TestPlanRoundsRotatesEnginesAndVoices(t *testing.T) {
	a := fake.NewSpeaker(fake.SpeakerOptions{})
	b := fake.NewSpeaker(fake.SpeakerOptions{})
	l := fake.NewListener(fake.ListenerOptions{})
	rounds := PlanRounds([]EngineSpeaker{{ID: "a", Speaker: a}, {ID: "b", Speaker: b}},
		[]ntspeech.VoiceID{"x", "y", "z"}, "l", l, 4)
	want := []struct {
		sp    ntspeech.Speaker
		voice ntspeech.VoiceID
		label string
	}{{a, "x", "a·x → l"}, {b, "y", "b·y → l"}, {a, "z", "a·z → l"}, {b, "x", "b·x → l"}}
	if len(rounds) != len(want) {
		t.Fatalf("got %d rounds", len(rounds))
	}
	for i, w := range want {
		r := rounds[i]
		if r.Speaker != w.sp || r.Voice != w.voice || r.Label != w.label || r.Listener != l {
			t.Errorf("round %d = %q %q, want %q %q", i+1, r.Label, r.Voice, w.label, w.voice)
		}
	}
}

func TestPlanRoundsOneEngine(t *testing.T) {
	sp := fake.NewSpeaker(fake.SpeakerOptions{})
	rounds := PlanRounds([]EngineSpeaker{{ID: "s", Speaker: sp}}, CatalogVoices, "l", nil, 3)
	for i, want := range []ntspeech.VoiceID{"default", "specialist", "narrator"} {
		if rounds[i].Voice != want {
			t.Errorf("round %d voice = %q, want %q", i+1, rounds[i].Voice, want)
		}
	}
}

func TestPlanRoundsFixedVoice(t *testing.T) {
	sp := fake.NewSpeaker(fake.SpeakerOptions{})
	rounds := PlanRounds([]EngineSpeaker{{ID: "s", Speaker: sp}}, []ntspeech.VoiceID{"cybers.jax"}, "l", nil, 3)
	for i, r := range rounds {
		if r.Voice != "cybers.jax" {
			t.Errorf("round %d voice = %q", i+1, r.Voice)
		}
	}
}
