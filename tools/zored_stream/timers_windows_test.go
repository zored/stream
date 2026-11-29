package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsTimerRoutes(t *testing.T) {
	tm, err := newTimers(&vars{sent: map[string]string{}}, filepath.Join(t.TempDir(), "timers.json"))
	if err != nil {
		t.Fatal(err)
	}
	tm.release = func() {}
	mux := http.NewServeMux()
	registerTimerRoutes(mux, tm, &knobHints{knobs: map[string]*knobHint{"r2": {}}}, &scroller{}, &calendar{})
	post := func(path string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	post("/timer/down")
	post("/timer/up")
	post("/timer/knob/forward")
	post("/timer/knob/down")
	post("/timer/knob/up")
	if len(tm.items) != 1 || tm.items[0].At.Before(time.Now().Add(55*time.Second)) {
		t.Fatalf("timer not set: %v", tm.items)
	}
}

func TestWindowsTimerPersistAlarmAndRing(t *testing.T) {
	oldSound := timerSound
	defer func() { timerSound = oldSound }()
	sounds := 0
	timerSound = func() error { sounds++; return nil }
	file := filepath.Join(t.TempDir(), "timers.json")
	tm, err := newTimers(&vars{sent: map[string]string{}}, file)
	if err != nil {
		t.Fatal(err)
	}
	tm.release = func() {}
	if line, _ := tm.line(time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)); line != "вт" {
		t.Fatalf("weekday: %q", line)
	}
	if err := tm.down(); err != nil {
		t.Fatal(err)
	}
	if err := tm.up(); err != nil {
		t.Fatal(err)
	}
	if !tm.turn(-1) || tm.alarm.IsZero() {
		t.Fatal("alarm not selected")
	}
	if err := tm.commitLocked(time.Now()); err != nil {
		t.Fatal(err)
	}
	back, err := newTimers(tm.vars, file)
	if err != nil || len(back.items) != 1 || !back.items[0].Alarm {
		t.Fatalf("alarm not restored: %v %v", back, err)
	}
	back.items[0].At = time.Now().Add(-time.Second)
	back.tick()
	if len(back.items) != 0 || sounds != 1 || !time.Now().Before(back.ringTill) {
		t.Fatal("missed alarm did not ring")
	}
	if err := back.down(); err != nil {
		t.Fatal(err)
	}
	if err := back.up(); err != nil {
		t.Fatal(err)
	}
	if time.Now().Before(back.ringTill) {
		t.Fatal("ring not silenced")
	}
}
