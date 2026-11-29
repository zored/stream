package main

import (
	"slices"
	"testing"
	"time"
)

func TestGTAPanelPreservesPressAcrossLayerChanges(t *testing.T) {
	oldPost := postVar
	var calls []string
	postVar = func(name, value string) error {
		calls = append(calls, name+"="+value)
		return nil
	}
	record := func(name string) func() error {
		return func() error {
			calls = append(calls, name)
			return nil
		}
	}
	panel := &gtaPanel{vars: &vars{sent: map[string]string{}}, cells: map[string]*gtaCell{
		"steam": {down: record("layout"), command: record("steam")},
		"ps5":   {up: record("wifi"), hold: record("wifi hold"), command: record("ps5")},
		"power": {down: record("switch down"), up: record("switch up"), command: record("power")},
	}}
	t.Cleanup(func() {
		panel.mu.Lock()
		defer panel.mu.Unlock()
		if panel.timer != nil {
			panel.timer.Stop()
		}
		postVar = oldPost
	})
	edge := func(tile, name string) {
		t.Helper()
		if err := panel.edge(tile, name); err != nil {
			t.Fatal(err)
		}
	}
	expire := func() {
		panel.mu.Lock()
		defer panel.mu.Unlock()
		panel.deadline = time.Now().Add(-time.Second)
		panel.publishLocked()
	}
	edge("ps5", "down")
	edge("ps5", "hold")
	edge("ps5", "up")
	edge("steam", "down")
	edge("steam", "up")
	edge("power", "down")
	panel.extend()
	edge("power", "up")
	edge("steam", "down")
	edge("steam", "up")
	edge("ps5", "down")
	expire()
	edge("ps5", "up")
	expire()
	edge("ps5", "up")
	edge("ps5", "down")
	edge("ps5", "up")
	want := []string{"wifi hold", "layout", "switch down", "gta_on=1", "switch up", "steam", "gta_on=0", "gta_on=1", "ps5", "gta_on=0", "wifi"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}
