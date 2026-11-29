package main

import (
	"fmt"

	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
)

func postScroll(vertical, horizontal int) error {
	return winmedia.ScrollWheel(vertical, horizontal)
}

func postModifier(m modifier, down bool) error {
	key := uint16(0x11)
	if m == modCmd {
		key = 0x12
	}
	return winmedia.SetKey(key, down)
}

func postChord(_ modifier, c chord, shift bool) error {
	if c != chordTab {
		return fmt.Errorf("Windows has no single keyboard shortcut for switching between windows of the active app")
	}
	return winmedia.TapTab(shift)
}
