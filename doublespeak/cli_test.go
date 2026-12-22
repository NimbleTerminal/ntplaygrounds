// Copyright (c) 2026 Neomantra Corp.

package main

import "testing"

func TestParseFlags(t *testing.T) {
	defaults := func(t *testing.T, c Config) {
		t.Helper()
		if c.Mode != "telephone" || c.Rounds != 5 || c.MaxWER != 0.5 || c.Headphones || c.Telephone {
			t.Fatalf("defaults = %+v", c)
		}
	}
	c, err := parseFlags(nil)
	if err != nil {
		t.Fatal(err)
	}
	defaults(t, c)

	c, err = parseFlags([]string{"--parrot", "--headphones", "--voice", "cybers.jax"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != "parrot" || !c.Headphones || c.Voice != "cybers.jax" {
		t.Fatalf("parrot flags = %+v", c)
	}

	c, err = parseFlags([]string{"--telephone", "--script", "s.txt", "--rounds", "3", "--max-wer", "0.25"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Telephone || c.Script != "s.txt" || c.Rounds != 3 || c.MaxWER != 0.25 {
		t.Fatalf("headless flags = %+v", c)
	}

	if _, err := parseFlags([]string{"--headphones"}); err != nil {
		t.Fatalf("--headphones alone: %v", err)
	}

	for _, bad := range [][]string{
		{"--rounds", "0"},
		{"--max-wer", "1.5"},
		{"--max-wer", "-0.1"},
		{"--telephone", "--parrot"},
		{"stray"},
		{"--max-wer", "NaN"},
		{"--script", "s.txt"},
		{"--speaker", "shrepa"},
		{"--listener", "cartesia"},
		{"--speaker", "mistral"},
		{"--local", "--listener", "deepgram"},
		{"--local", "--speaker", "elevenlabs"},
	} {
		if _, err := parseFlags(bad); err == nil {
			t.Errorf("parseFlags(%q) accepted", bad)
		}
	}
}
