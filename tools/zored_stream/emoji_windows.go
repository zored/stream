package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	emojiFont   = "Segoe UI Emoji"
	stripHeight = 270.0
)

var emojiSendInput = windows.NewLazySystemDLL("user32.dll").NewProc("SendInput")

type emojiKeyboardInput struct {
	virtualKey uint16
	scanCode   uint16
	flags      uint32
	time       uint32
	extraInfo  uintptr
}

type emojiInputEvent struct {
	kind uint32
	data [4]uintptr
}

func emojiUnicodeEvents(text string) []emojiInputEvent {
	units := utf16.Encode([]rune(text))
	events := make([]emojiInputEvent, 0, len(units)*2)
	for _, unit := range units {
		for _, flags := range []uint32{0x4, 0x4 | 0x2} {
			event := emojiInputEvent{kind: 1}
			*(*emojiKeyboardInput)(unsafe.Pointer(&event.data)) = emojiKeyboardInput{scanCode: unit, flags: flags}
			events = append(events, event)
		}
	}
	return events
}

func emojiType(text string) error {
	events := emojiUnicodeEvents(text)
	if len(events) == 0 {
		return errors.New("empty emoji")
	}
	sent, _, err := emojiSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
	if sent != uintptr(len(events)) {
		return fmt.Errorf("SendInput sent %d of %d Unicode events: %v", sent, len(events), err)
	}
	return nil
}

func emojiInput() (func() ([]string, error), func(string) error) {
	const recentLimit = 24
	var mu sync.Mutex
	var recent []string
	load := func() ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(recent), nil
	}
	send := func(text string) error {
		mu.Lock()
		defer mu.Unlock()
		if err := emojiType(text); err != nil {
			return err
		}
		if index := slices.Index(recent, text); index >= 0 {
			recent = slices.Delete(recent, index, index+1)
		}
		recent = slices.Insert(recent, 0, text)
		recent = recent[:min(len(recent), recentLimit)]
		return nil
	}
	return load, send
}

func emojiWriteRing(svg *strings.Builder, x, y, radius, width float64, rgb uint32) {
	fmt.Fprintf(svg, `<circle cx="%g" cy="%g" r="%g" fill="none" stroke="#%06x" stroke-width="%g"/>`, x, y, radius, rgb, width)
}

func emojiWriteGlyph(svg *strings.Builder, x float64, glyph emojiGlyph) {
	fmt.Fprintf(svg, `<text x="%g" y="%g" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="%g" opacity="%g" fill="#fff" transform="rotate(%g %g %g)">`,
		x, glyph.y, emojiFont, glyph.size, glyph.alpha, glyph.turn, x, glyph.y)
	_ = xml.EscapeText(svg, []byte(glyph.text))
	svg.WriteString("</text>")
}

func emojiPNG(glyphs []emojiGlyph, ringY float64) (string, error) {
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`, stripDrawW, stripDrawH)
	const x = stripDrawW / 2
	emojiWriteRing(&svg, x, ringY, emojiRing, 2, grayRGB)
	for _, glyph := range glyphs {
		if glyph.pin {
			r := glyph.size * 0.62
			emojiWriteRing(&svg, x, glyph.y, r/2, r, pinkRGB)
		}
		emojiWriteGlyph(&svg, x, glyph)
	}
	svg.WriteString("</svg>")
	return dataURI(svg.String()), nil
}

func emojiTilePNG(text string, size float64) (string, error) {
	var svg strings.Builder
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`)
	emojiWriteGlyph(&svg, 50, emojiGlyph{text: text, y: 50, size: size, alpha: 1})
	svg.WriteString("</svg>")
	return dataURI(svg.String()), nil
}
