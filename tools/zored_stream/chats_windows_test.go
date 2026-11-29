package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestWindowsChatsRasterizesMutedAvatar(t *testing.T) {
	avatar := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			avatar.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, avatar); err != nil {
		t.Fatal(err)
	}
	disc := chatsDisc{avatar: encoded.Bytes(), cx: 44, cy: 44, r: 40}
	uri := chatsLayersImage(88, 88, []chatsLayer{{discs: []chatsDisc{disc}, alpha: chatsMutedAlpha}})
	encodedTile, ok := strings.CutPrefix(uri, "data:image/png;base64,")
	if !ok {
		t.Fatal("expected a PNG data URI")
	}
	tile, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encodedTile)))
	if err != nil {
		t.Fatal(err)
	}
	if center := color.NRGBAModel.Convert(tile.At(44, 44)); center != (color.NRGBA{R: 255, A: 102}) {
		t.Fatalf("muted avatar center: %v", center)
	}
	if _, _, _, alpha := tile.At(5, 5).RGBA(); alpha != 0 {
		t.Fatalf("avatar drawn outside circle: alpha %d", alpha)
	}
}
