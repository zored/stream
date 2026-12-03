//go:build darwin

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zored/d100h/proto"
	"github.com/zored/d100h/transport"
)

type dialTestTransport struct {
	reports chan transport.Report
	sent    chan []byte
}

var _ transport.ITransport = (*dialTestTransport)(nil)

func (*dialTestTransport) FrameSize() int                     { return proto.GATTSize }
func (d *dialTestTransport) Send(b []byte) error              { d.sent <- b; return nil }
func (d *dialTestTransport) Reports() <-chan transport.Report { return d.reports }
func (*dialTestTransport) Close()                             {}

func TestDialWireEvents(t *testing.T) {
	for wire, key := range map[string]string{
		"3edd5f9e876af42c": "turn.cw", "b06be536dbe92e9d": "turn.ccw",
		"838cc9ca145c72ed": "", "85138e54a3497900": "",
		"8e8f5e16ec67281e": "press.1", "ff79b4421864a3f1": "press.7",
	} {
		b, err := hex.DecodeString(wire)
		if err != nil {
			t.Fatal(err)
		}
		event, ok := proto.DecodeEvent(b)
		if !ok || new(dialGesture).action(event) != key {
			t.Fatalf("wire %s: %+v", wire, event)
		}
	}
	function := byte(9)
	if got := new(dialGesture).action(proto.Event{Kind: "press", Function: &function}); got != "" {
		t.Fatalf("function treated as button: %s", got)
	}
}

func TestDialDisconnectReleasesAndHeartbeatSurvivesSlowAction(t *testing.T) {
	started := make(chan struct{})
	released := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/press" {
			close(started)
			<-r.Context().Done()
			return
		}
		released <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	link := &dialTestTransport{make(chan transport.Report, 1), make(chan []byte, 8)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runDial(ctx, link, dialConfig{Bindings: map[string]string{"press.1": server.URL + "/press", "release.1": server.URL + "/release"}}, nil)
	}()
	select {
	case frame := <-link.sent:
		expected, _ := proto.Frame(proto.KeepAlive(), proto.GATTSize)
		if !bytes.Equal(frame, expected) {
			t.Fatal("wrong heartbeat")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	wire, _ := hex.DecodeString("8e8f5e16ec67281e")
	link.reports <- transport.Report{Data: wire}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-link.sent:
	case <-ctx.Done():
		t.Fatal("heartbeat blocked by HTTP")
	}
	disconnected := errors.New("disconnected")
	link.reports <- transport.Report{Err: disconnected}
	select {
	case err := <-done:
		if !errors.Is(err, disconnected) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-released:
	default:
		t.Fatal("missing release on disconnect")
	}
}
