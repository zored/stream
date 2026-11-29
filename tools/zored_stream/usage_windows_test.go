package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadCodexLimitsFindsWeeklyInEitherWindow(t *testing.T) {
	primary := `{"used_percent":30,"window_minutes":10080,"resets_at":1795862485}`
	secondary := `{"used_percent":2,"window_minutes":300,"resets_at":1795732485}`
	for _, windows := range []string{
		`"primary":` + primary + `,"secondary":null`,
		`"primary":` + secondary + `,"secondary":` + primary,
	} {
		path := filepath.Join(t.TempDir(), "rollout-test.jsonl")
		data := `{"timestamp":"2026-11-26T21:33:22Z","payload":{"type":"token_count","rate_limits":{"limit_id":"codex",` + windows + `}}}` +
			"\n" + strings.Repeat("x", 65<<10) + "\n" + `{"payload":{"type":"token_count"`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		limits, stamp, err := readCodexLimits(path)
		if err != nil {
			t.Fatal(err)
		}
		week := findLimit(limits, "weekly_all")
		if week == nil || week.Percent != 30 || stamp.Format(time.RFC3339) != "2026-11-26T21:33:22Z" {
			t.Fatalf("limits = %+v, timestamp = %s", limits, stamp)
		}
	}
}
