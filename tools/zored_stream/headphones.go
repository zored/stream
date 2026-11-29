package main

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	headphonesAddress  = "80:C3:BA:5F:A4:76"
	headphonesName     = "accentum"
	speakersName       = "logi"
	headphonesWait     = 10 * time.Second
	headphonesErrorFor = 3 * time.Second
	headphonesPoll     = 2 * time.Second
)

type audioDevice struct {
	id        uint32
	name      string
	transport string
	input     bool
	output    bool
}

type audioRoute struct {
	output, input audioDevice
}

type headphones struct {
	mu       sync.Mutex
	vars     *vars
	on       bool
	output   string
	busy     bool
	errorTil time.Time
	seen     map[string]bool
}

func newHeadphones(v *vars) *headphones {
	return &headphones{vars: v}
}

func (h *headphones) publish() {
	h.mu.Lock()
	defer h.mu.Unlock()
	stroke := "#fff"
	switch {
	case time.Now().Before(h.errorTil):
		stroke = red
	case h.busy:
		stroke = amber
	}
	h.vars.set("headphones_svg", headphonesSVG(h.on, stroke, h.output))
}

func (h *headphones) toggle() error {
	h.mu.Lock()
	if h.busy {
		h.mu.Unlock()
		return errors.New("headphones switch in progress")
	}
	h.busy = true
	on := h.on
	h.mu.Unlock()
	h.publish()
	go func() {
		err := switchHeadphones(!on)
		h.mu.Lock()
		h.busy = false
		if err != nil {
			log.Print(err)
			h.errorTil = time.Now().Add(headphonesErrorFor)
		}
		h.mu.Unlock()
		h.poll()
		time.AfterFunc(headphonesErrorFor, h.publish)
	}()
	return nil
}

func deviceKey(d audioDevice) string {
	return d.transport + "/" + d.name
}

func deviceKeys(devices []audioDevice) map[string]bool {
	keys := make(map[string]bool, len(devices))
	for _, d := range devices {
		keys[deviceKey(d)] = true
	}
	return keys
}

func isSpeakers(d audioDevice) bool {
	return d.output && strings.Contains(strings.ToLower(d.name), speakersName)
}

func isCameraMic(d audioDevice) bool {
	return d.input && d.transport == "usb "
}

func speakersArrived(seen map[string]bool, devices []audioDevice) bool {
	_, ok := findDevice(devices, func(d audioDevice) bool { return (isSpeakers(d) || isCameraMic(d)) && !seen[deviceKey(d)] })
	return ok
}

func isHeadphones(d audioDevice) bool {
	return d.transport == "blue" && strings.Contains(strings.ToLower(d.name), headphonesName)
}

func headphonesRoute(devices []audioDevice) (audioRoute, error) {
	out, okOut := findDevice(devices, func(d audioDevice) bool { return d.output && isHeadphones(d) })
	in, okIn := findDevice(devices, func(d audioDevice) bool { return d.input && isHeadphones(d) })
	if !okOut || !okIn {
		return audioRoute{}, fmt.Errorf("%s audio device not found", headphonesName)
	}
	return audioRoute{out, in}, nil
}

func speakersRoute(devices []audioDevice) (audioRoute, error) {
	if out, ok := findDevice(devices, isSpeakers); ok {
		return withMic(devices, out)
	}
	return builtinRoute(devices)
}

func builtinRoute(devices []audioDevice) (audioRoute, error) {
	out, ok := findDevice(devices, func(d audioDevice) bool { return d.output && d.transport == "bltn" })
	if !ok {
		return audioRoute{}, errors.New("no built-in speakers found")
	}
	return withMic(devices, out)
}

func withMic(devices []audioDevice, out audioDevice) (audioRoute, error) {
	in, ok := findDevice(devices, isCameraMic)
	if !ok {
		in, ok = findDevice(devices, func(d audioDevice) bool { return d.input && d.transport == "bltn" })
	}
	if !ok {
		return audioRoute{}, errors.New("no microphone found")
	}
	return audioRoute{out, in}, nil
}

func findDevice(devices []audioDevice, match func(audioDevice) bool) (audioDevice, bool) {
	for _, d := range devices {
		if match(d) {
			return d, true
		}
	}
	return audioDevice{}, false
}

func headphonesSVG(on bool, stroke, output string) string {
	name := "speaker"
	if on {
		name = "headphones"
	}
	return captionTile(name, stroke, output, "")
}
