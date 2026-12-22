// Copyright (c) 2026 Neomantra Corp.

// Command doublespeak plays with ntspeech's speech-to-text and text-to-speech:
// Telephone passes a sentence through repeated speaking and transcribing and
// shows how it drifts, and Parrot says back what it heard you say.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/spf13/pflag"
)

func main() {
	cfg, err := parseFlags(os.Args[1:])
	if errors.Is(err, pflag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "doublespeak:", err)
		os.Exit(exitUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if cfg.Telephone {
		code := runHeadless(ctx, cfg, os.Stdout)
		stop()
		os.Exit(code)
	}
	if err := runTUI(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "doublespeak:", err)
		os.Exit(exitFailed)
	}
}
