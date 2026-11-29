package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func (u *usage) get() ([]json.RawMessage, []limit, time.Duration, time.Time, error) {
	root := os.Getenv("CODEX_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil, 0, time.Time{}, err
		}
		root = filepath.Join(home, ".codex")
	}
	limits, observed, err := latestCodexLimits(filepath.Join(root, "sessions"), time.Now().UTC(), 2*u.every)
	if err != nil {
		return nil, nil, 0, time.Time{}, err
	}
	raw := make([]json.RawMessage, len(limits))
	for i, item := range limits {
		data, err := json.Marshal(item)
		if err != nil {
			return nil, nil, 0, time.Time{}, err
		}
		raw[i] = data
	}
	return raw, limits, 0, observed, nil
}

func latestCodexLimits(root string, now time.Time, horizon time.Duration) ([]limit, time.Time, error) {
	var latest []limit
	var observed time.Time
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if os.IsNotExist(err) && path != root {
			return nil
		}
		if err != nil {
			return err
		}
		matches, _ := filepath.Match("rollout-*.jsonl", entry.Name())
		if entry.IsDir() || !matches {
			return nil
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.ModTime().Before(now.Add(-horizon)) || info.ModTime().Before(observed) {
			return nil
		}
		limits, stamp, err := readCodexLimits(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if stamp.After(observed) {
			latest, observed = limits, stamp
		}
		return nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(latest) == 0 {
		return nil, time.Time{}, fmt.Errorf("no recent Codex rate limits in %s", root)
	}
	return latest, observed, nil
}

func readCodexLimits(path string) ([]limit, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	const block = 64 << 10
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, time.Time{}, err
	}
	var leftover []byte
	for size > 0 {
		start := max(0, size-block)
		data := make([]byte, size-start)
		if _, err := f.ReadAt(data, start); err != nil {
			return nil, time.Time{}, err
		}
		lines := bytes.Split(append(data, leftover...), []byte{'\n'})
		first := 0
		if start > 0 {
			leftover = lines[0]
			first = 1
		}
		for i := len(lines) - 1; i >= first; i-- {
			if !bytes.Contains(lines[i], []byte(`"token_count"`)) {
				continue
			}
			if limits, stamp := parseCodexLimits(lines[i]); len(limits) != 0 {
				return limits, stamp, nil
			}
		}
		size = start
	}
	return nil, time.Time{}, nil
}

type codexLimitWindow struct {
	Used    float64 `json:"used_percent"`
	Minutes int     `json:"window_minutes"`
	Reset   int64   `json:"resets_at"`
}

func parseCodexLimits(data []byte) ([]limit, time.Time) {
	var event struct {
		Time    time.Time `json:"timestamp"`
		Payload struct {
			Type string `json:"type"`
			Rate struct {
				ID        string            `json:"limit_id"`
				Primary   *codexLimitWindow `json:"primary"`
				Secondary *codexLimitWindow `json:"secondary"`
			} `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(data, &event) != nil || event.Time.IsZero() || event.Payload.Type != "token_count" {
		return nil, time.Time{}
	}
	rate := event.Payload.Rate
	if rate.ID != "" && rate.ID != "codex" {
		return nil, time.Time{}
	}
	var limits []limit
	for _, window := range []*codexLimitWindow{rate.Primary, rate.Secondary} {
		if window == nil || window.Reset <= 0 {
			continue
		}
		item := limit{Percent: window.Used}
		switch window.Minutes {
		case 300:
			item.Kind = "session"
		case 10080:
			item.Kind = "weekly_all"
		default:
			continue
		}
		reset := time.Unix(window.Reset, 0)
		item.ResetsAt = &reset
		limits = append(limits, item)
	}
	return limits, event.Time
}
