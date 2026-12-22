// Copyright (c) 2026 Neomantra Corp.

package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// hang returns prefix+text as lines at most width wide, with the lines after
// the first indented to line up with text. A width of 0 means unlimited.
func hang(width int, prefix, text string) []string {
	indent := ansi.StringWidth(prefix)
	if width > 0 {
		if width-indent < 10 { // too narrow to indent
			return strings.Split(ansi.Wrap(prefix+text, width, ""), "\n")
		}
		text = ansi.Wrap(text, width-indent, "")
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		if i == 0 {
			lines[i] = prefix + lines[i]
		} else {
			lines[i] = strings.Repeat(" ", indent) + lines[i]
		}
	}
	return lines
}

// fit stacks top, blocks, and bottom into a screen height lines tall. When
// they do not all fit it keeps the newest (last) blocks and says how many
// earlier ones, called noun, it left out. A height of 0 means unlimited.
func fit(height int, top []string, blocks [][]string, bottom []string, noun string) string {
	total := len(top) + len(bottom)
	for _, b := range blocks {
		total += len(b)
	}
	lines := append([]string(nil), top...)
	if height > 0 && total > height && len(blocks) > 0 {
		room := max(height-len(top)-len(bottom)-1, 0) // 1 for the note
		first, used := len(blocks), 0
		for first > 0 && used+len(blocks[first-1]) <= room {
			first--
			used += len(blocks[first])
		}
		if first == len(blocks) { // even the newest is too tall: show its start
			first--
			blocks[first] = blocks[first][:room]
		}
		if first > 0 {
			plural := "s"
			if first == 1 {
				plural = ""
			}
			lines = append(lines, fmt.Sprintf(" … %d earlier %s%s", first, noun, plural))
		}
		blocks = blocks[first:]
	}
	for _, b := range blocks {
		lines = append(lines, b...)
	}
	lines = append(lines, bottom...)
	if height > 0 && len(lines) > height {
		// A tiny terminal: the header and the keys matter most.
		last := lines[len(lines)-1]
		lines = append(lines[:height-1], last)
	}
	return strings.Join(lines, "\n")
}
