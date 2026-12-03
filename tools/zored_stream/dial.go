package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zored/d100h/proto"
)

const (
	dialLeftTop    = 4
	dialLeftBottom = 6
	dialKnob       = 8
)

type dialHold struct {
	down, turned bool
}

type dialGesture struct {
	holds [9]dialHold
}

func dialModifier(button uint8) bool {
	return button == dialKnob || button == dialLeftTop || button == dialLeftBottom
}

func (g *dialGesture) action(event proto.Event) string {
	if event.Function != nil {
		return ""
	}
	if event.Kind == "turn" {
		if event.Direction != "cw" && event.Direction != "ccw" {
			return ""
		}
		key := "turn." + event.Direction
		selected := false
		for _, id := range [...]uint8{dialKnob, dialLeftTop, dialLeftBottom} {
			if g.holds[id].down {
				g.holds[id].turned = true
				if !selected {
					key += "." + strconv.Itoa(int(id))
					selected = true
				}
			}
		}
		return key
	}
	if event.Button < 1 || event.Button > 8 || (event.Kind != "press" && event.Kind != "release") {
		return ""
	}
	button := strconv.Itoa(int(event.Button))
	if !dialModifier(event.Button) {
		return event.Kind + "." + button
	}
	hold := &g.holds[event.Button]
	if event.Kind == "press" {
		hold.down = true
		return ""
	}
	short := hold.down && !hold.turned
	*hold = dialHold{}
	if short {
		return "press." + button
	}
	return ""
}

type IDialActions interface {
	volume(int) error
	brightness(int) error
	seek(int) error
	track(int) error
	play() error
	input(string) error
}

type dialMedia struct {
	vol     *volume
	display *brightness
	scrub   *seeker
	post    func(int) error
}

func (m dialMedia) volume(direction int) error {
	if err := m.vol.step(direction); err != nil {
		return err
	}
	m.vol.publish()
	return nil
}

func (m dialMedia) seek(direction int) error {
	return m.scrub.turn(direction)
}

func (m dialMedia) brightness(direction int) error {
	m.display.displayMu.Lock()
	defer m.display.displayMu.Unlock()
	level, err := m.display.adjustDisplay(5 * direction)
	if err != nil {
		return err
	}
	m.display.bar.show("mac", float64(level))
	return nil
}

func (m dialMedia) track(direction int) error {
	if direction < 0 {
		return m.post(18)
	}
	return m.post(17)
}

func (m dialMedia) play() error { return m.post(16) }

type dialConfig struct {
	Enabled  bool              `json:"enabled"`
	Bindings map[string]string `json:"bindings"`
}

func defaultDialConfig(volumeAddr string) dialConfig {
	volume := "http://" + volumeAddr
	return dialConfig{Enabled: true, Bindings: map[string]string{
		"press.7": volume + "/nowplaying/show",
	}}
}

func loadDialConfig(path, volumeAddr string) (dialConfig, error) {
	config := defaultDialConfig(volumeAddr)
	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return config, err
		}
		defer file.Close()
		decoder := json.NewDecoder(file)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&config); err != nil {
			return config, err
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return config, fmt.Errorf("dial config: expected one JSON object")
		}
	}
	for event, target := range config.Bindings {
		if !validDialKey(event) {
			return config, fmt.Errorf("dial: unknown event %q", event)
		}
		if target == "" {
			continue
		}
		endpoint, err := url.Parse(target)
		if err != nil {
			return config, fmt.Errorf("dial %s: %w", event, err)
		}
		ip := net.ParseIP(endpoint.Hostname())
		if endpoint.Scheme != "http" || ip == nil || !ip.IsLoopback() || endpoint.User != nil || endpoint.Fragment != "" {
			return config, fmt.Errorf("dial %s: target must be an HTTP loopback URL without credentials or fragment", event)
		}
	}
	return config, nil
}

func validDialKey(key string) bool {
	switch key {
	case "turn.cw", "turn.ccw", "turn.cw.4", "turn.ccw.4", "turn.cw.6", "turn.ccw.6", "turn.cw.8", "turn.ccw.8":
		return true
	}
	kind, number, ok := strings.Cut(key, ".")
	if !ok || (kind != "press" && kind != "release") {
		return false
	}
	n, err := strconv.Atoi(number)
	return err == nil && n >= 1 && n <= 8 && strconv.Itoa(n) == number
}

var dialHTTP = &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func dispatchDial(ctx context.Context, config dialConfig, actions IDialActions, key string) error {
	if config.Bindings == nil {
		return nil
	}
	target, bound := config.Bindings[key]
	if !bound {
		switch key {
		case "turn.cw", "press.5":
			return actions.volume(1)
		case "turn.ccw":
			return actions.volume(-1)
		case "turn.cw.8":
			return actions.brightness(1)
		case "turn.ccw.8":
			return actions.brightness(-1)
		case "turn.cw.6":
			return actions.seek(1)
		case "turn.ccw.6":
			return actions.seek(-1)
		case "turn.cw.4", "press.3":
			return actions.track(1)
		case "turn.ccw.4", "press.1":
			return actions.track(-1)
		case "press.2", "press.8":
			return actions.play()
		case "press.4":
			return actions.input("ru")
		case "press.6":
			return actions.input("en")
		}
	}
	if target == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return err
	}
	response, err := dialHTTP.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("dial %s: HTTP %s", key, response.Status)
	}
	return nil
}
