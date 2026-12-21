// Copyright (c) 2026 Neomantra Corp.

package engines

import (
	"context"
	"errors"
	"testing"
)

func TestResolveExplicitFake(t *testing.T) {
	set, err := Resolve(context.Background(), Options{Listener: "fake", Speaker: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	if set.ListenerID != "fake" || set.Listener == nil {
		t.Fatalf("listener = %q %v", set.ListenerID, set.Listener)
	}
	if len(set.Speakers) != 1 || set.Speakers[0].ID != "fake" {
		t.Fatalf("speakers = %+v", set.Speakers)
	}
	if set.VAD == nil || set.VADName == "" {
		t.Fatalf("no VAD: %q", set.VADName)
	}
}

func TestResolveNothingAvailable(t *testing.T) {
	_, err := Resolve(context.Background(), Options{Listener: "off"})
	if !errors.Is(err, ErrNoEngine) {
		t.Fatalf("Resolve = %v, want ErrNoEngine", err)
	}
}
