// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReadScript(t *testing.T) {
	got, err := readScript(strings.NewReader("one\r\n\n# note\n  two  \n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"one", "two"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("readScript = %q, want %q", got, want)
	}
}

func fakeConfig(t *testing.T, maxWER float64, sentences ...string) Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txt")
	if err := os.WriteFile(path, []byte(strings.Join(sentences, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	return Config{Telephone: true, Script: path, Rounds: 2, MaxWER: maxWER, Listener: "fake", Speaker: "fake"}
}

func TestRunHeadlessFake(t *testing.T) {
	var out bytes.Buffer
	cfg := fakeConfig(t, 1, "Hello nimble terminal.", "A second sentence.")
	if code := runHeadless(context.Background(), cfg, &out); code != 0 {
		t.Fatalf("exit %d, output:\n%s", code, out.String())
	}
	s := out.String()
	for _, want := range []string{"Hello nimble terminal.", "A second sentence.", "worst WER"} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q:\n%s", want, s)
		}
	}
	if lines := strings.Split(strings.TrimSpace(s), "\n"); !strings.Contains(lines[len(lines)-1], "worst WER") {
		t.Errorf("summary is not the last line:\n%s", s)
	}
}

func TestRunHeadlessWERLimit(t *testing.T) {
	var out bytes.Buffer
	// The fake listener always hears "hello nimble terminal".
	cfg := fakeConfig(t, 0, "Something else entirely.")
	if code := runHeadless(context.Background(), cfg, &out); code != 1 {
		t.Fatalf("exit %d, want 1; output:\n%s", code, out.String())
	}
}

func TestRunHeadlessNoEngine(t *testing.T) {
	var out bytes.Buffer
	cfg := fakeConfig(t, 1, "Anything.")
	cfg.Listener = "off"
	if code := runHeadless(context.Background(), cfg, &out); code != 2 {
		t.Fatalf("exit %d, want 2; output:\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "no speech engine") {
		t.Errorf("output does not say why:\n%s", out.String())
	}
}
