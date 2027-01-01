// Copyright (c) 2026 Neomantra Corp.

//go:build !js

package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

func tickCmd() tea.Cmd {
	return tea.Tick(tickInterval, func(time.Time) tea.Msg {
		return tickMsg{}
	})
}
