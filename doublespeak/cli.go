// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/pflag"
)

// Config is doublespeak's command line.
type Config struct {
	Telephone  bool    // headless Telephone run
	Script     string  // sentences for the headless run, one per line
	Rounds     int     // speak-then-transcribe rounds per sentence
	MaxWER     float64 // headless failure threshold for a final WER
	Headphones bool    // Parrot: keep listening while speaking (barge-in)
	Listener   string  // explicit speech-to-text provider ID
	Speaker    string  // explicit text-to-speech provider ID
	Voice      string  // catalog voice; empty rotates (Telephone) or uses the default
	Local      bool    // never use cloud providers
	ModelsDir  string  // sherpa-onnx models
	Mode       string  // "telephone" or "parrot": the TUI's starting mode
}

// Exit codes. exitNoEngine lets a CI job without models or keys tell "skipped"
// from "failed", so a mistake on the command line must not share it.
const (
	exitFailed   = 1
	exitNoEngine = 2
	exitUsage    = 64
)

var (
	localEngines   = []string{"apple", "sherpa", "fake"}
	cloudListeners = []string{"elevenlabs", "deepgram", "mistral"}
	cloudSpeakers  = []string{"elevenlabs", "cartesia", "deepgram"}
)

// checkEngine reports an engine name that --flag cannot take.
func checkEngine(flag, id string, cloud []string, local bool) error {
	switch {
	case id == "" || slices.Contains(localEngines, id):
		return nil
	case !slices.Contains(cloud, id):
		return fmt.Errorf("--%s must be one of %s, not %q", flag, strings.Join(slices.Concat(localEngines, cloud), ", "), id)
	case local:
		return fmt.Errorf("--%s %s is a cloud engine, which --local rules out", flag, id)
	}
	return nil
}

func parseFlags(args []string) (Config, error) {
	var c Config
	var parrot bool
	fs := pflag.NewFlagSet("doublespeak", pflag.ContinueOnError)
	fs.BoolVar(&c.Telephone, "telephone", false, "run Telephone headless over --script and exit")
	fs.BoolVar(&parrot, "parrot", false, "start the TUI in Parrot mode")
	fs.StringVar(&c.Script, "script", "", "headless sentences file, one per line (default: built-in)")
	fs.IntVar(&c.Rounds, "rounds", 5, "speak-then-transcribe rounds per sentence")
	fs.Float64Var(&c.MaxWER, "max-wer", 0.5, "headless: fail when a final word error rate exceeds this (0..1)")
	fs.BoolVar(&c.Headphones, "headphones", false, "Parrot: keep listening while speaking, so you can interrupt")
	fs.StringVar(&c.Listener, "listener", "", "speech-to-text provider (apple, sherpa, elevenlabs, deepgram, mistral, fake)")
	fs.StringVar(&c.Speaker, "speaker", "", "text-to-speech provider (apple, sherpa, elevenlabs, cartesia, deepgram, fake)")
	fs.StringVar(&c.Voice, "voice", "", "catalog voice (default, specialist, narrator, terminal, cybers.aria, cybers.jax)")
	fs.BoolVar(&c.Local, "local", false, "use only on-device engines")
	fs.StringVar(&c.ModelsDir, "models-dir", os.Getenv("NTSPEECH_MODELS_DIR"), "sherpa-onnx models folder")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %q", fs.Args())
	}
	if c.Telephone && parrot {
		return Config{}, errors.New("--telephone and --parrot cannot be combined")
	}
	if c.Rounds < 1 {
		return Config{}, fmt.Errorf("--rounds must be at least 1, not %d", c.Rounds)
	}
	if !(c.MaxWER >= 0 && c.MaxWER <= 1) { // also refuses NaN
		return Config{}, fmt.Errorf("--max-wer must be between 0 and 1, not %g", c.MaxWER)
	}
	if c.Script != "" && !c.Telephone {
		return Config{}, errors.New("--script needs --telephone")
	}
	if err := checkEngine("listener", c.Listener, cloudListeners, c.Local); err != nil {
		return Config{}, err
	}
	if err := checkEngine("speaker", c.Speaker, cloudSpeakers, c.Local); err != nil {
		return Config{}, err
	}
	c.Mode = "telephone"
	if parrot {
		c.Mode = "parrot"
	}
	return c, nil
}
