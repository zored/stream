package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zored/d100h/proto"
)

func TestDialGestures(t *testing.T) {
	press := func(n uint8) proto.Event { return proto.Event{Kind: "press", Button: n} }
	release := func(n uint8) proto.Event { return proto.Event{Kind: "release", Button: n} }
	cw := proto.Event{Kind: "turn", Direction: "cw"}
	ccw := proto.Event{Kind: "turn", Direction: "ccw"}
	tests := []struct {
		name   string
		events []proto.Event
		want   []string
	}{
		{"bare dial", []proto.Event{cw, ccw}, []string{"turn.cw", "turn.ccw"}},
		{"knob tap", []proto.Event{press(8), release(8), release(8)}, []string{"", "press.8", ""}},
		{"Russian", []proto.Event{press(4), release(4)}, []string{"", "press.4"}},
		{"English", []proto.Event{press(6), release(6)}, []string{"", "press.6"}},
		{"brightness", []proto.Event{press(8), cw, press(8), ccw, release(8), cw}, []string{"", "turn.cw.8", "", "turn.ccw.8", "", "turn.cw"}},
		{"seek", []proto.Event{press(6), ccw, cw, release(6)}, []string{"", "turn.ccw.6", "turn.cw.6", ""}},
		{"track per detent", []proto.Event{press(4), ccw, cw, cw, release(4)}, []string{"", "turn.ccw.4", "turn.cw.4", "turn.cw.4", ""}},
		{"overlapping holds", []proto.Event{press(4), press(6), press(8), cw, release(8), cw, release(4), release(6)}, []string{"", "", "", "turn.cw.8", "", "turn.cw.4", "", ""}},
		{"ordinary button", []proto.Event{press(2), cw, release(2)}, []string{"press.2", "turn.cw", "release.2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gesture dialGesture
			for i, event := range tt.events {
				if got := gesture.action(event); got != tt.want[i] {
					t.Fatalf("event %d %+v: got %q, want %q", i, event, got, tt.want[i])
				}
			}
		})
	}
}

func TestDialConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dial.json")
	if err := os.WriteFile(path, []byte(`{"bindings":{"turn.cw":"http://127.0.0.1:47120/agent/focus","press.1":""}}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadDialConfig(path, "127.0.0.1:54321")
	if err != nil {
		t.Fatal(err)
	}
	if !config.Enabled || config.Bindings["turn.cw"] != "http://127.0.0.1:47120/agent/focus" || config.Bindings["press.1"] != "" || config.Bindings["press.7"] != "http://127.0.0.1:54321/nowplaying/show" {
		t.Fatalf("bad merged config: %+v", config)
	}
	for _, input := range []string{
		`{"bindings":{"press.9":""}}`,
		`{"bindings":{"press.01":""}}`,
		`{"bindings":{"press.1":"https://example.com"}}`,
		`{"bindings":{"press.1":"http://localhost:8000/"}}`,
		`{"bindings":{"press.1":"http://user:secret@127.0.0.1/"}}`,
		`{"binding":{}}`, `{} {}`, `{} garbage`,
	} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadDialConfig(path, "127.0.0.1:1"); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	if _, err := loadDialConfig(path+"-missing", "127.0.0.1:1"); err == nil {
		t.Fatal("missing explicit file accepted")
	}
}

func TestDialDispatch(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != "POST" {
			t.Errorf("method %s", r.Method)
		}
		switch r.URL.Path {
		case "/volume/up":
			w.WriteHeader(http.StatusNoContent)
		case "/conflict":
			w.WriteHeader(http.StatusConflict)
		default:
			http.Redirect(w, r, "/volume/up", http.StatusTemporaryRedirect)
		}
	}))
	defer server.Close()
	config := dialConfig{Bindings: map[string]string{"turn.cw": server.URL + "/volume/up", "press.1": server.URL + "/conflict", "press.2": server.URL + "/redirect"}}
	if err := dispatchDial(context.Background(), config, nil, "turn.cw"); err != nil {
		t.Fatal(err)
	}
	if err := dispatchDial(context.Background(), config, nil, "release.1"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"press.1", "press.2"} {
		if err := dispatchDial(context.Background(), config, nil, key); err == nil {
			t.Fatalf("%s failure hidden", key)
		}
	}
	if requests != 3 {
		t.Fatalf("requests %d; want 3", requests)
	}
}
