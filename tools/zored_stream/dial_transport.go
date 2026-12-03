package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/zored/d100h/proto"
	"github.com/zored/d100h/transport"
)

func startDial(ctx context.Context, config dialConfig, backend IDialActions) {
	if !config.Enabled {
		return
	}
	go func() {
		for ctx.Err() == nil {
			link, err := transport.Open(true, -1)
			if err == nil {
				err = runDial(ctx, link, config, backend)
				link.Close()
			}
			if ctx.Err() != nil {
				return
			}
			log.Printf("dial: %v; reconnecting in 10s", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
}

func runDial(ctx context.Context, link transport.ITransport, config dialConfig, backend IDialActions) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	actions := make(chan string, 128)
	done := make(chan struct{})
	go func() {
		defer close(done)
		held := map[string]bool{}
		defer func() {
			for key := range held {
				cleanup, stop := context.WithTimeout(context.Background(), time.Second)
				if err := dispatchDial(cleanup, config, backend, "release."+key); err != nil {
					log.Printf("dial release %s: %v", key, err)
				}
				stop()
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case key := <-actions:
				if ctx.Err() != nil {
					return
				}
				kind, button, _ := strings.Cut(key, ".")
				if kind == "press" && config.Bindings["release."+button] != "" {
					held[button] = true
				}
				err := dispatchDial(ctx, config, backend, key)
				if err != nil {
					log.Printf("dial action %s: %v", key, err)
				}
				if kind == "press" && (button == "4" || button == "6" || button == "8") && held[button] {
					kind = "release"
					err = dispatchDial(ctx, config, backend, "release."+button)
					if err != nil {
						log.Printf("dial release %s: %v", button, err)
					}
				}
				if kind == "release" && err == nil {
					delete(held, button)
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	heartbeat, err := proto.Frame(proto.KeepAlive(), link.FrameSize())
	if err != nil {
		return err
	}
	if err := link.Send(heartbeat); err != nil {
		return err
	}
	log.Print("dial: connected over GATT")
	ticker := time.NewTicker(1020 * time.Millisecond)
	defer ticker.Stop()
	var gestures dialGesture
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := link.Send(heartbeat); err != nil {
				return err
			}
		case report, ok := <-link.Reports():
			if !ok {
				return io.EOF
			}
			if report.Err != nil {
				return report.Err
			}
			event, ok := proto.DecodeEvent(report.Data)
			if !ok {
				continue
			}
			key := gestures.action(event)
			if key == "" {
				continue
			}
			select {
			case actions <- key:
			default:
				return fmt.Errorf("dial: action queue overflow")
			}
		}
	}
}
