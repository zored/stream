package main

import (
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

func registerTimerRoutes(mux *http.ServeMux, tm *timers, hints *knobHints, scroll *scroller, cal *calendar) {
	handle(mux, "/timer/down", tm.down)
	handle(mux, "/timer/up", tm.up)
	press := func(down bool) func() error {
		return func() error {
			hints.press("r2", down)
			if took, err := tm.knob(down); took {
				return err
			}
			if took, err := cal.knob(down); took {
				return err
			}
			return scroll.hold(down)
		}
	}
	turn := func(direction int) func() error {
		return func() error {
			hints.turn("r2", direction)
			if tm.turn(direction) || cal.turn(direction) {
				return nil
			}
			return scroll.turn(direction)
		}
	}
	handle(mux, "/timer/knob/down", press(true))
	handle(mux, "/timer/knob/up", press(false))
	handle(mux, "/timer/knob/back", turn(-1))
	handle(mux, "/timer/knob/forward", turn(1))
}

func setupWindowsTimers(mux *http.ServeMux, v *vars, hints *knobHints, cal *calendar) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	config := filepath.Join(home, ".config", "zored-stream")
	tm, err := newTimers(v, filepath.Join(config, "timers.json"))
	if err != nil {
		return err
	}
	scroll, err := newScroller(filepath.Join(config, "scroll-mode"))
	if err != nil {
		return err
	}
	scroll.skipAppWindows = true
	tm.release = scroll.release
	cal.release = scroll.release
	play := syscall.NewLazyDLL("winmm.dll").NewProc("PlaySoundW")
	timerSound = func() error {
		name, err := syscall.UTF16PtrFromString("SystemAsterisk")
		if err != nil {
			return err
		}
		ok, _, callErr := play.Call(uintptr(unsafe.Pointer(name)), 0, 0x00010003)
		if ok == 0 {
			return fmt.Errorf("PlaySoundW: %v", callErr)
		}
		return nil
	}
	tileModes.add(mode{"timer", tm.capturing, tm.close})
	hints.own("r2", tm.capturing)
	registerTimerRoutes(mux, tm, hints, scroll, cal)
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		scroll.release()
		os.Exit(0)
	}()
	go func() {
		ticker := time.NewTicker(timerTick)
		defer ticker.Stop()
		for range ticker.C {
			tm.tick()
		}
	}()
	tm.publish()
	return nil
}
