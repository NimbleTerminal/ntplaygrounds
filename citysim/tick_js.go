// Copyright (c) 2026 Neomantra Corp.

//go:build js

package main

import (
	"syscall/js"

	tea "charm.land/bubbletea/v2"
)

// tickCmd waits on the page's timer, not Go's. Go gives the page a turn only
// when it has nothing left to run, and it fires its own timers first, so when
// a frame took longer than the tick, the next tick was always due and the
// browser tab froze. The page's timer cannot fire until the page has a turn.
func tickCmd() tea.Cmd {
	return func() tea.Msg {
		fired := make(chan struct{})
		cb := js.FuncOf(func(js.Value, []js.Value) any {
			close(fired)
			return nil
		})
		defer cb.Release()
		js.Global().Call("setTimeout", cb, tickInterval.Milliseconds())
		<-fired
		return tickMsg{}
	}
}
