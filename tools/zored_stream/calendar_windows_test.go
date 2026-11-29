package main

import (
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestDecodeOutlookCalendar(t *testing.T) {
	data := []byte(`[
		{"ID":"same","GlobalID":"040000008200E00074C5B7101A82E00807EA0B1B0000000000000000000000000000000000000000","Title":"встреча","Notes":"перенос","Start":1760,"End":1820},
		{"ID":"other","GlobalID":"040000008200e00074c5b7101a82e008000000000000000000000000000000000000000000000000","Title":"встреча","Start":1860,"End":1920},
		{"ID":"same","Title":"задача","Start":1750,"End":1750,"Reminder":true,"AllDay":true,"Done":true}
	]`)
	items, err := decodeOutlookCalendar(data)
	if err != nil {
		t.Fatal(err)
	}
	items = calKeep(items, time.Unix(1740, 0))
	if len(items) != 2 {
		t.Fatalf("got %d items after recurrence deduplication", len(items))
	}
	task, event := items[0], items[1]
	if task.id == event.id || !task.done || !task.reminder || !task.allDay || task.start.Unix() != 1750 {
		t.Fatalf("unexpected Outlook task: %+v", task)
	}
	if event.ext != "same" || event.title != "встреча" || event.notes != "перенос" || event.start.Unix() != 1760 || event.end.Unix() != 1820 {
		t.Fatalf("unexpected Outlook appointment: %+v", event)
	}
	if _, err := decodeOutlookCalendar([]byte(`[{"Title":"missing ID"}]`)); err == nil {
		t.Fatal("accepted item without an Outlook entry ID")
	}
	empty, err := decodeOutlookCalendar([]byte(`[]`))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty calendar: %v, %v", empty, err)
	}
}

func TestCalendarWindowsPNG(t *testing.T) {
	text := calText{text: "я", tail: "д", w: 14, h: 34, size: 14, rgb: whiteRGB, tailRGB: grayRGB}
	render := func(rotate bool) image.Image {
		t.Helper()
		uri, err := calPNG(40, 50, rotate, soonBgRGB, []calText{text})
		if err != nil {
			t.Fatal(err)
		}
		payload, ok := strings.CutPrefix(uri, "data:image/png;base64,")
		if !ok {
			t.Fatal("expected PNG data URI")
		}
		im, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload)))
		if err != nil {
			t.Fatal(err)
		}
		return im
	}
	plain, rotated := render(false), render(true)
	if plain.Bounds().Size() != image.Pt(40*calImageScale, 50*calImageScale) ||
		rotated.Bounds().Size() != image.Pt(50*calImageScale, 40*calImageScale) {
		t.Fatalf("unexpected canvas sizes: %v, %v", plain.Bounds(), rotated.Bounds())
	}
	if plain.At(plain.Bounds().Dx()-1, plain.Bounds().Dy()-1) != chatColor(soonBgRGB).C {
		t.Fatal("expected calendar glow background")
	}
	foundWhite, foundGray := false, false
	for y := 0; y < plain.Bounds().Dy(); y++ {
		for x := 0; x < plain.Bounds().Dx(); x++ {
			pixel := plain.At(x, y)
			if pixel != rotated.At(y, plain.Bounds().Dx()-1-x) {
				t.Fatalf("strip rotation changed pixel at (%d,%d)", x, y)
			}
			foundWhite = foundWhite || (y < 17*calImageScale && pixel == color.RGBA{R: 255, G: 255, B: 255, A: 255})
			foundGray = foundGray || (y >= 17*calImageScale && pixel == chatColor(grayRGB).C)
		}
	}
	if !foundWhite || !foundGray {
		t.Fatal("expected white title and wrapped gray tail")
	}
}
