// Copyright (c) 2026 Neomantra Corp.

//go:build js

package main

import (
	"syscall/js"
	"testing"
	"time"
)

// A frame that takes longer than the tick must not keep the page from running:
// if the next tick is already due when the frame ends, Go never goes idle, and
// the browser tab freezes.
func TestTickLetsThePageRunAfterASlowFrame(t *testing.T) {
	pageRan := false
	cb := js.FuncOf(func(js.Value, []js.Value) any {
		pageRan = true
		return nil
	})
	defer cb.Release()

	ticked := make(chan struct{})
	cmd := tickCmd()
	go func() {
		cmd()
		close(ticked)
	}()
	time.Sleep(time.Millisecond) // let the tick start waiting
	js.Global().Call("setTimeout", cb, 0)
	for start := time.Now(); time.Since(start) < 3*tickInterval; { // the slow frame
	}
	<-ticked
	if !pageRan {
		t.Fatal("the tick arrived before the page had a turn")
	}
}
