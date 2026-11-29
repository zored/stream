package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

//go:embed ymusic_windows.ps1
var windowsLikeScript string

//go:embed spotify_windows.ps1
var spotifyLikeScript string

type windowsLikes struct {
	np        *nowPlaying
	wake      chan struct{}
	pressMu   sync.Mutex
	lastPress time.Time
}

func windowsLike(t track, press, dislike bool) (string, error) {
	script, player := windowsLikeScript, "Yandex Music"
	if t.App == spotifyMusic {
		script, player = spotifyLikeScript, "Spotify"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := json.Marshal(struct {
		Title   string `json:"title"`
		Artist  string `json:"artist"`
		Press   bool   `json:"press"`
		Dislike bool   `json:"dislike"`
	}{t.Title, t.Artist, press, dislike})
	if err != nil {
		return "", err
	}
	// Pass the adapter on stdin so the UTF-16 command line stays below Windows' limit.
	cmd := mediaPowerShell(ctx, `& ([ScriptBlock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadToEnd()))))`)
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(script)))
	cmd.Env = append(os.Environ(), "ZORED_YMUSIC_REQUEST="+string(request))
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s UI Automation: %w", player, ctx.Err())
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			detail := strings.TrimSpace(string(exit.Stderr))
			if detail != "" && !strings.HasPrefix(detail, "#< CLIXML") {
				return "", errors.New(detail)
			}
		}
		return "", fmt.Errorf("%s track rating: %w", player, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (y *windowsLikes) press() error {
	if !y.pressMu.TryLock() {
		return errors.New("previous Like press is still in flight")
	}
	defer y.pressMu.Unlock()
	t := y.np.snapshot()
	if !supportsTrackLike(t.App) || t.Title == "" {
		return nil
	}
	if time.Since(y.lastPress) < 1500*time.Millisecond {
		return errors.New("previous Like press was too recent")
	}
	if t.App == spotifyMusic && t.like != "liked" && t.like != "none" {
		return errors.New("Spotify Like state is not yet known")
	}
	pending := y.np.beginLike(t)
	if pending == nil {
		return errors.New("current media track changed or previous Like press is pending")
	}
	_, err := windowsLike(t, true, false)
	y.np.finishLike(pending, err == nil)
	y.lastPress = time.Now()
	select {
	case y.wake <- struct{}{}:
	default:
	}
	return err
}

func (y *windowsLikes) dislike() error {
	if !y.pressMu.TryLock() {
		return errors.New("previous track rating is still in flight")
	}
	defer y.pressMu.Unlock()
	t := y.np.snapshot()
	if t.App != yandexMusic || t.Title == "" {
		return errors.New("the current player does not support dislike")
	}
	if time.Since(y.lastPress) < 1500*time.Millisecond {
		return errors.New("previous track rating was too recent")
	}
	_, err := windowsLike(t, true, true)
	y.lastPress = time.Now()
	return err
}

func (y *windowsLikes) poll() {
	t := y.np.snapshot()
	if !supportsTrackLike(t.App) || t.Title == "" {
		return
	}
	state, err := windowsLike(t, false, false)
	if err != nil || (state != "liked" && state != "none") {
		state = "unknown"
	}
	n := y.np
	n.mu.Lock()
	if !t.sameTrack(n.current) {
		n.mu.Unlock()
		return
	}
	changed := n.current.like != state
	n.current.like = state
	if n.confirmLikeLocked(state) {
		changed = true
	}
	n.mu.Unlock()
	if changed {
		n.publish()
	}
}

func (y *windowsLikes) run() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		y.poll()
		select {
		case <-ticker.C:
		case <-y.wake:
		}
	}
}
