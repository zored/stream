package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
	"golang.org/x/sys/windows"
)

var (
	switchShell32      = windows.NewLazySystemDLL("shell32.dll")
	switchGDI32        = windows.NewLazySystemDLL("gdi32.dll")
	switchExtractIcon  = switchShell32.NewProc("ExtractIconExW")
	switchDestroyIcon  = switchUser32.NewProc("DestroyIcon")
	switchDrawIcon     = switchUser32.NewProc("DrawIconEx")
	switchCreateDC     = switchGDI32.NewProc("CreateCompatibleDC")
	switchDeleteDC     = switchGDI32.NewProc("DeleteDC")
	switchCreateDIB    = switchGDI32.NewProc("CreateDIBSection")
	switchDeleteObject = switchGDI32.NewProc("DeleteObject")
	switchSelectObject = switchGDI32.NewProc("SelectObject")
	switchFlushGDI     = switchGDI32.NewProc("GdiFlush")
)

type switchBitmapInfo struct {
	headerSize      uint32
	width, height   int32
	planes, bits    uint16
	compression     uint32
	size            uint32
	xPixelsPerMeter int32
	yPixelsPerMeter int32
	colorsUsed      uint32
	colorsImportant uint32
}

func switchIconImage(path string) (image.Image, error) {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var icon uintptr
	count, _, _ := switchExtractIcon.Call(uintptr(unsafe.Pointer(file)), 0, uintptr(unsafe.Pointer(&icon)), 0, 1)
	if count != 1 || icon == 0 {
		return nil, fmt.Errorf("ExtractIconExW could not load an icon for %q", path)
	}
	defer switchDestroyIcon.Call(icon)
	return renderSwitchIcon(icon)
}

func renderSwitchIcon(icon uintptr) (image.Image, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc, _, err := switchCreateDC.Call(0)
	if dc == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC: %w", err)
	}
	defer switchDeleteDC.Call(dc)

	const size = 48
	info := switchBitmapInfo{width: size, height: -size, planes: 1, bits: 32}
	info.headerSize = uint32(unsafe.Sizeof(info))
	var pixels *byte
	bitmap, _, err := switchCreateDIB.Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bitmap == 0 {
		return nil, fmt.Errorf("CreateDIBSection: %w", err)
	}
	defer switchDeleteObject.Call(bitmap)
	old, _, err := switchSelectObject.Call(dc, bitmap)
	if old == 0 || old == ^uintptr(0) {
		return nil, fmt.Errorf("SelectObject: %w", err)
	}
	defer switchSelectObject.Call(dc, old)

	const diNormal = 3
	buffer := unsafe.Slice(pixels, size*size*4)
	draw := func() error {
		if ok, _, err := switchDrawIcon.Call(dc, 0, 0, icon, size, size, 0, 0, diNormal); ok == 0 {
			return fmt.Errorf("DrawIconEx: %w", err)
		}
		if ok, _, err := switchFlushGDI.Call(); ok == 0 {
			return fmt.Errorf("GdiFlush: %w", err)
		}
		return nil
	}
	clear(buffer)
	if err := draw(); err != nil {
		return nil, err
	}
	black := bytes.Clone(buffer)
	for i := range buffer {
		buffer[i] = 255
	}
	if err := draw(); err != nil {
		return nil, err
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	// Recover alpha from the icon composited over black and white, including legacy mask icons.
	for i := 0; i < len(black); i += 4 {
		transparency := max(int(buffer[i])-int(black[i]), int(buffer[i+1])-int(black[i+1]), int(buffer[i+2])-int(black[i+2]), 0)
		a := byte(255 - transparency)
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = min(black[i+2], a), min(black[i+1], a), min(black[i], a), a
	}
	return img, nil
}

func switchRaster(img image.Image) (string, error) {
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes.Bytes()), nil
}

func (s *windowsSwitcher) avatar(canvas *image.RGBA, pid int, x, y, size, turn float64) {
	s.mu.RLock()
	path := s.paths[pid]
	icon, cached := s.icons[path]
	s.mu.RUnlock()
	if path != "" && !cached {
		var err error
		icon, err = switchIconImage(path)
		if err != nil {
			log.Printf("switcher: %v", err)
		}
		s.mu.Lock()
		s.icons[path] = icon
		s.mu.Unlock()
	}
	if icon == nil {
		icon = switchFallbackIcon
	}
	angle := turn * math.Pi / 180
	sine, cosine := math.Sincos(angle)
	bounds := icon.Bounds()
	sx, sy := size/float64(bounds.Dx()), size/float64(bounds.Dy())
	midX, midY := float64(bounds.Min.X+bounds.Max.X)/2, float64(bounds.Min.Y+bounds.Max.Y)/2
	a, b := cosine*sx, -sine*sy
	c, d := sine*sx, cosine*sy
	matrix := f64.Aff3{a, b, x - a*midX - b*midY, c, d, y - c*midX - d*midY}
	draw.BiLinear.Transform(canvas, matrix, icon, bounds, draw.Over, nil)
}

var switchFallbackIcon = func() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	white := image.NewUniform(color.White)
	for _, r := range []image.Rectangle{
		image.Rect(4, 6, 35, 9), image.Rect(4, 6, 7, 35), image.Rect(10, 13, 44, 16),
		image.Rect(10, 13, 13, 42), image.Rect(41, 13, 44, 42), image.Rect(10, 39, 44, 42),
	} {
		draw.Draw(img, r, white, image.Point{}, draw.Src)
	}
	return img
}()

func (s *windowsSwitcher) strip(glyphs []emojiGlyph, ringY float64) (string, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, stripDrawW, stripDrawH))
	const x = stripDrawW / 2
	for _, glyph := range glyphs {
		pid, err := strconv.Atoi(glyph.text)
		if err != nil {
			return "", err
		}
		s.avatar(canvas, pid, x, glyph.y, switchIconSize, glyph.turn)
	}
	for y := max(0, int(ringY-emojiRing-2)); y < min(stripDrawH, int(ringY+emojiRing+2)); y++ {
		for px := range stripDrawW {
			distance := math.Hypot(float64(px)+0.5-x, float64(y)+0.5-ringY)
			alpha := min(max(1.5-math.Abs(distance-emojiRing), 0), 1)
			if alpha > 0 {
				canvas.Set(px, y, color.NRGBA{R: 142, G: 142, B: 147, A: uint8(alpha * 255)})
			}
		}
	}
	return switchRaster(canvas)
}

func switchListPNG(rows []string, offset float64) (string, error) {
	const w, h, size = stripDrawH, stripDrawW, 15
	const lineHeight = size * 1.25
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><g transform="translate(0 %d) rotate(-90)">`, h, w, w)
	pick := int(math.Round(offset))
	for i, row := range rows {
		y := (h-2*lineHeight)/2 + (float64(i)-offset)*lineHeight
		if y <= -lineHeight || y >= h {
			continue
		}
		rgb := uint32(grayRGB)
		if i == pick {
			rgb = whiteRGB
		}
		writeChatText(&svg, calText{text: row, x: 4, y: y, w: w - 8, h: lineHeight, size: size, rgb: rgb})
	}
	svg.WriteString("</g></svg>")
	return dataURI(svg.String()), nil
}

func (s *windowsSwitcher) big(pid int) (string, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, 100, 100))
	s.avatar(canvas, pid, 50, 50, 88, 0)
	return switchRaster(canvas)
}

func (s *windowsSwitcher) recent(apps []switchApp, _ []bool) (string, error) {
	canvas := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i, app := range apps {
		x, y := 28+44*float64(i%2), 28+44*float64(i/2)
		s.avatar(canvas, app.pid, x, y, 40, 0)
	}
	return switchRaster(canvas)
}
