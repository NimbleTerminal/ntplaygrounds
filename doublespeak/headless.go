// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"nimbleterminal.dev/ntplaygrounds/doublespeak/core"
	"nimbleterminal.dev/ntplaygrounds/doublespeak/engines"
	"nimbleterminal.dev/ntspeech"
)

//go:embed script.txt
var builtinScript string

// readScript returns the sentences in r: one per line, trimmed, skipping
// blank lines and lines that start with #.
func readScript(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out, sc.Err()
}

func engineOptions(cfg Config) engines.Options {
	return engines.Options{Listener: cfg.Listener, Speaker: cfg.Speaker, RequireLocal: cfg.Local, ModelsDir: cfg.ModelsDir}
}

func voices(cfg Config) []ntspeech.VoiceID {
	if cfg.Voice != "" {
		return []ntspeech.VoiceID{ntspeech.VoiceID(cfg.Voice)}
	}
	return core.CatalogVoices
}

// runHeadless plays Telephone over the script without a UI and returns the
// exit code: 0 ok, exitFailed for a final WER above cfg.MaxWER or a run that
// failed, exitNoEngine when no engine is available.
func runHeadless(ctx context.Context, cfg Config, out io.Writer) int {
	set, err := engines.Resolve(ctx, engineOptions(cfg))
	if err != nil {
		fmt.Fprintln(out, err)
		if errors.Is(err, engines.ErrNoEngine) {
			return exitNoEngine
		}
		return exitFailed
	}
	defer set.Close()
	for _, line := range set.Report {
		fmt.Fprintln(out, line)
	}

	var sentences []string
	if cfg.Script != "" {
		f, err := os.Open(cfg.Script)
		if err != nil {
			fmt.Fprintln(out, err)
			return exitFailed
		}
		sentences, err = readScript(f)
		f.Close()
		if err != nil {
			fmt.Fprintln(out, err)
			return exitFailed
		}
	} else {
		sentences, _ = readScript(strings.NewReader(builtinScript))
	}

	if len(sentences) == 0 {
		fmt.Fprintf(out, "%s has no sentences to run\n", cfg.Script)
		return exitFailed
	}

	rounds := core.PlanRounds(set.Speakers, voices(cfg), set.ListenerID, set.Listener, cfg.Rounds)
	worst, code := 0.0, 0
	var all []core.RoundResult
	for _, s := range sentences {
		fmt.Fprintf(out, "\n%s\n", s)
		res, err := core.Telephone{
			Rounds: rounds,
			OnRound: func(r core.RoundResult) {
				fmt.Fprintf(out, "  %d  %-28s WER %3.0f%%  %s\n", r.Round, r.Label, r.WER*100, r.Heard)
				fmt.Fprintf(out, "       %s\n", core.FormatRoundLatency(r))
			},
		}.Run(ctx, s)
		all = append(all, res...)
		if err != nil {
			fmt.Fprintf(out, "  failed: %v\n", err)
			code = exitFailed
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if len(res) > 0 {
			final := res[len(res)-1].WER
			worst = max(worst, final)
			if final > cfg.MaxWER {
				code = exitFailed
			}
		}
	}
	if len(all) > 0 {
		fmt.Fprintln(out)
		for _, line := range core.FormatRunLatency(core.SummarizeLatency(all)) {
			fmt.Fprintln(out, line)
		}
	}
	fmt.Fprintf(out, "\n%d sentences · worst WER %.0f%% · limit %.0f%%\n", len(sentences), worst*100, cfg.MaxWER*100)
	return code
}
