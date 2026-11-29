package main

import (
	"testing"
	"unsafe"
)

func TestEmojiUnicodeEvents(t *testing.T) {
	events := emojiUnicodeEvents("👩‍💻")
	units := []uint16{0xd83d, 0xdc69, 0x200d, 0xd83d, 0xdcbb}
	if len(events) != 2*len(units) {
		t.Fatalf("got %d events, want %d", len(events), 2*len(units))
	}
	if size := unsafe.Sizeof(events[0]); size != 40 {
		t.Fatalf("INPUT size = %d, want 40", size)
	}
	for i, event := range events {
		input := *(*emojiKeyboardInput)(unsafe.Pointer(&event.data))
		want := emojiKeyboardInput{scanCode: units[i/2], flags: 4 | uint32(i%2)*2}
		if event.kind != 1 || input != want {
			t.Fatalf("event %d: type %d, input %+v, want type 1 and %+v", i, event.kind, input, want)
		}
	}
}
