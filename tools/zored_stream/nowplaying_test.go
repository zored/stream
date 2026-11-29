package main

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestPendingLikeWaitsForPlayerConfirmation(t *testing.T) {
	p := pendingLike{before: "none"}
	if p.confirmed("liked") {
		t.Fatal("confirmed before the player accepted the press")
	}
	p.accepted = true
	if p.confirmed("none") || p.confirmed("unknown") || !p.confirmed("liked") {
		t.Fatal("pending like must wait for a reported change")
	}
	p.before = "liked"
	if p.confirmed("liked") || !p.confirmed("none") {
		t.Fatal("pending unlike must wait for the heart to clear")
	}
}

func TestPendingLikeHeartIsTranslucent(t *testing.T) {
	song := track{App: yandexMusic, Title: "Nobody"}
	svg := func(state string) string {
		t.Helper()
		data := strings.TrimPrefix(trackSVG(song, state), "data:image/svg+xml;base64,")
		raw, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if !strings.Contains(svg("pending"), `opacity="0.5"`) {
		t.Fatal("pending heart must be translucent")
	}
	liked := svg("liked")
	if !strings.Contains(liked, iconBody("heart-fill")) || strings.Contains(liked, `opacity="0.5"`) {
		t.Fatal("confirmed heart must be solid")
	}
}

func TestSpotifyLikeCapabilityAndPendingHeart(t *testing.T) {
	song := track{App: "SpotifyAB.SpotifyMusic_zpdnekdrzrea0!Spotify", Title: "A", Artist: "B", like: "unknown"}
	if !supportsTrackLike(song.App) {
		t.Fatal("Spotify must support track likes")
	}
	data := strings.TrimPrefix(trackSVG(song, "pending"), "data:image/svg+xml;base64,")
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || !strings.Contains(string(raw), `opacity="0.5"`) {
		t.Fatal("Spotify pending heart must be translucent")
	}
	if supportsTrackLike("Spotify") {
		t.Fatal("unrecognized apps must not acquire Spotify controls")
	}
}

func TestShorten(t *testing.T) {
	for in, want := range map[string]string{"get low": "get low", "lil jon & the east side": "lil jon & the east side", "lil jon & the east side boyz": "lil jon & the east side", "ab                            cd": "ab"} {
		if got := shorten(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestPositionUsesMediaTimestamp(t *testing.T) {
	now := time.Unix(100, 0)
	playing := track{Duration: 120, Elapsed: 12, At: 95, Rate: 1, Playing: true}
	if got := playing.position(now); got != 17 {
		t.Fatalf("playing position = %v, want 17", got)
	}
	playing.Playing = false
	if got := playing.position(now); got != 12 {
		t.Fatalf("paused position = %v, want 12", got)
	}
}

func TestLikeBelongsToExactWindowsTrack(t *testing.T) {
	liked := track{App: yandexMusic, Title: "Nobody", Artist: "Skindred"}
	for _, other := range []track{
		{App: "Spotify", Title: "Nobody", Artist: "Skindred"},
		{App: yandexMusic, Title: "Nobody", Artist: "Another artist"},
		{App: yandexMusic, Title: "Nobody (Live)", Artist: "Skindred"},
	} {
		if liked.sameTrack(other) {
			t.Errorf("like for %+v matched %+v", liked, other)
		}
	}
	if !liked.sameTrack(track{App: yandexMusic, Title: "Nobody", Artist: "Skindred", Playing: true}) {
		t.Error("playback status change invalidated the like")
	}
}
