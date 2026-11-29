package main

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"strings"

	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/sys/windows"
)

func launchURL(raw string) error {
	if !strings.HasPrefix(raw, "tg://") {
		return fmt.Errorf("expected a tg:// chat link")
	}
	url, err := windows.UTF16PtrFromString(raw)
	if err != nil {
		return err
	}
	// A controller press does not unlock Windows foreground activation like desktop input.
	focusErr := winmedia.UnlockForeground()
	return errors.Join(focusErr, windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL))
}

func chatsLayersImage(w, h float64, layers []chatsLayer) string {
	bounds := image.Rect(0, 0, int(w), int(h))
	canvas := image.NewRGBA(bounds)
	for _, layer := range layers {
		dst := canvas
		if layer.alpha < 1 {
			dst = image.NewRGBA(bounds)
		}
		for _, disc := range layer.discs {
			drawChatDisc(dst, disc)
		}
		for _, text := range layer.texts {
			drawChatLabel(dst, text)
		}
		if dst != canvas {
			alpha := image.NewUniform(color.Alpha{A: uint8(math.Round(layer.alpha * 255))})
			draw.DrawMask(canvas, bounds, dst, bounds.Min, alpha, image.Point{}, draw.Over)
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, canvas); err != nil {
		log.Printf("chats: encode tile: %v", err)
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes())
}

func chatColor(rgb uint32) *image.Uniform {
	return image.NewUniform(color.RGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255})
}

func drawChatDisc(dst *image.RGBA, disc chatsDisc) {
	rect := image.Rect(int(math.Floor(disc.cx-disc.r)), int(math.Floor(disc.cy-disc.r)),
		int(math.Ceil(disc.cx+disc.r)), int(math.Ceil(disc.cy+disc.r)))
	if rect.Intersect(dst.Bounds()).Empty() {
		return
	}
	var source image.Image = chatColor(cmp.Or(disc.rgb, 0x333333))
	if len(disc.avatar) > 0 {
		avatar, _, err := image.Decode(bytes.NewReader(disc.avatar))
		if err != nil {
			log.Printf("chats: avatar decode: %v", err)
		} else {
			bounds := avatar.Bounds()
			size := min(bounds.Dx(), bounds.Dy())
			start := bounds.Min.Add(image.Pt((bounds.Dx()-size)/2, (bounds.Dy()-size)/2))
			crop := image.Rectangle{Min: start, Max: start.Add(image.Pt(size, size))}
			scaled := image.NewRGBA(rect)
			draw.ApproxBiLinear.Scale(scaled, rect, avatar, crop, draw.Src, nil)
			source = scaled
		}
	}
	if disc.square {
		draw.Draw(dst, rect, source, rect.Min, draw.Over)
		return
	}
	mask := image.NewAlpha(rect)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			distance := math.Hypot(float64(x)+0.5-disc.cx, float64(y)+0.5-disc.cy)
			alpha := min(max(disc.r+0.5-distance, 0), 1)
			mask.SetAlpha(x, y, color.Alpha{A: uint8(math.Round(alpha * 255))})
		}
	}
	draw.DrawMask(dst, rect, source, rect.Min, mask, rect.Min, draw.Over)
}

var chatLabelFont = func() *opentype.Font {
	face, err := opentype.Parse(gomono.TTF)
	if err != nil {
		panic(err)
	}
	return face
}()

func drawChatLabel(dst *image.RGBA, text calText) {
	face, err := opentype.NewFace(chatLabelFont, &opentype.FaceOptions{Size: text.size, DPI: 72})
	if err != nil {
		log.Printf("chats: font: %v", err)
		return
	}
	defer face.Close()
	drawer := font.Drawer{Dst: dst, Src: chatColor(text.rgb), Face: face}
	drawer.Dot = fixed.P(int(text.x), int(text.y+text.size))
	if text.center {
		drawer.Dot.X += fixed.Int26_6(text.w*32) - drawer.MeasureString(text.text)/2
	}
	drawer.DrawString(text.text)
}

func chatTextColumns(w, size float64) int {
	return max(int(w/(size*0.6)), 1)
}

func chatsTextLines(text string, w, size float64) int {
	n := len([]rune(chatsLine(text)))
	columns := chatTextColumns(w, size)
	return max((n+columns-1)/columns, 1)
}

func writeChatText(svg *strings.Builder, text calText) {
	x, anchor := text.x, "start"
	if text.center {
		x, anchor = text.x+text.w/2, "middle"
	}
	runes := []rune(chatsLine(text.text))
	columns := chatTextColumns(text.w, text.size)
	for y := text.y + text.size; len(runes) > 0 && y <= text.y+text.h; y += text.size * 1.25 {
		count := min(columns, len(runes))
		fmt.Fprintf(svg, `<text x="%g" y="%g" text-anchor="%s" font-family="%s" font-size="%g" fill="#%06x">`,
			x, y, anchor, stripFont, text.size, text.rgb)
		_ = xml.EscapeText(svg, []byte(string(runes[:count])))
		svg.WriteString(`</text>`)
		runes = runes[count:]
	}
}

func chatsMessageImage(w, h float64, text calText, bar chatsBar) string {
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g"><g transform="translate(0 %g) rotate(-90)">`, h, w, w)
	writeChatText(&svg, text)
	if bar.w > 0 {
		fmt.Fprintf(&svg, `<rect x="%g" y="%g" width="%g" height="%g" fill="#fff"/>`, bar.x, bar.y, bar.w, bar.h)
	}
	svg.WriteString(`</g></svg>`)
	return dataURI(svg.String())
}
