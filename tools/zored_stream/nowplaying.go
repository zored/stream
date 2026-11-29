package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	nowPlayingRestart = time.Second
	titleHold         = 3 * time.Second
	yandexMusic       = "ru.yandex.desktop.music"
	spotifyMusic      = "SpotifyAB.SpotifyMusic_zpdnekdrzrea0!Spotify"
	svgFont           = 100
	stripScaleX       = 0.85
	svgHeight         = 250
	svgMinWidth       = svgHeight * 270 / 60
	stripMaxRunes     = 23
)

func supportsTrackLike(app string) bool { return app == yandexMusic || app == spotifyMusic }

var hearts = map[string]string{
	"liked":    `<g transform="scale(1.5)" fill="#fff">` + iconBody("heart-fill") + `</g>`,
	"pending":  `<g transform="scale(1.5)" fill="#fff" opacity="0.5">` + iconBody("heart-fill") + `</g>`,
	"disliked": `<g transform="scale(1.5)" fill="#fff">` + iconBody("heartbreak-fill") + `</g>`,
}

const (
	dislikeShown = 2 * time.Second
	likeTimeout  = 5 * time.Second
	trackFadeFor = 150 * time.Millisecond
)

type track struct {
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Playing  bool    `json:"playing"`
	App      string  `json:"app"`
	Artwork  string  `json:"artwork"`
	Duration float64 `json:"duration"`
	Elapsed  float64 `json:"elapsed"`
	Rate     float64 `json:"rate"`
	At       float64 `json:"at"`
	like     string
}

func (t track) sameTrack(other track) bool {
	return t.Title != "" && t.App == other.App && t.Title == other.Title && t.Artist == other.Artist
}

func (t track) position(now time.Time) float64 {
	elapsed := t.Elapsed
	if t.Playing && t.At > 0 {
		elapsed += (float64(now.UnixNano())/1e9 - t.At) * t.Rate
	}
	return max(0, min(t.Duration, elapsed))
}

type nowPlaying struct {
	script, lib string
	mu          sync.Mutex
	publishMu   sync.Mutex
	current     track
	last        track
	heldUntil   time.Time
	like        string
	likeTitle   string
	pendingLike *pendingLike
	trackLikes  bool
	dislikedAt  time.Time
	shownKey    string
	vars        *vars
	glyph       *glyph
	tint        *tint
	commands    io.Writer
}

func (n *nowPlaying) run() {
	for {
		err := n.session()
		log.Printf("now playing helper exited: %v", err)
		time.Sleep(nowPlayingRestart)
	}
}

func (n *nowPlaying) session() error {
	cmd := nowPlayingCommand(n.script, n.lib)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	n.mu.Lock()
	n.commands = nowPlayingWriter(in)
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.commands = nil
		n.mu.Unlock()
		in.Close()
	}()
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	for lines.Scan() {
		var t track
		if err := json.Unmarshal(lines.Bytes(), &t); err != nil {
			log.Printf("now playing: %v: %s", err, lines.Bytes())
			continue
		}
		n.update(t)
	}
	if err := lines.Err(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}

func (n *nowPlaying) update(t track) {
	n.mu.Lock()
	if t.sameTrack(n.current) {
		t.like = n.current.like
	} else {
		n.pendingLike = nil
	}
	if n.trackLikes && t.like == "" {
		t.like = "off"
		if supportsTrackLike(t.App) {
			t.like = "unknown"
		}
	}
	if t.Title == "" && n.current.Title != "" {
		n.heldUntil = time.Now().Add(titleHold)
		time.AfterFunc(titleHold, n.publish)
	}
	if t.Title != "" {
		n.last = t
	}
	n.current = t
	n.mu.Unlock()
	n.publish()
}

func (n *nowPlaying) publish() {
	n.publishMu.Lock()
	defer n.publishMu.Unlock()
	n.mu.Lock()
	t, like := n.current, n.like
	if t.Title == "" && time.Now().Before(n.heldUntil) {
		t.Title, t.Artist = n.last.Title, n.last.Artist
	}
	if !sameTitle(t.Title, n.likeTitle) || like == "disliked" && time.Since(n.dislikedAt) >= dislikeShown {
		like = ""
	}
	if t.like != "" {
		like = t.like
	}
	if n.pendingLike != nil {
		like = "pending"
	}
	key := t.Artist + "\x00" + t.Title
	fade := n.shownKey != "" && key != n.shownKey
	n.shownKey = key
	n.mu.Unlock()
	if fade {
		n.fade(100, 0)
	}
	playing := "0"
	if t.Playing {
		playing = "1"
	}
	trackText := t.Title
	if t.Artist != "" && t.Title != "" {
		trackText = t.Artist + " — " + t.Title
	}
	n.vars.set("np_title", t.Title)
	n.vars.set("np_artist", t.Artist)
	n.vars.set("np_track", trackText)
	n.vars.set("np_svg", trackSVG(t, like))
	if t.like != "" {
		n.vars.set("ym_like", t.like)
	}
	n.vars.set("np_playing", playing)
	n.vars.set("np_app", t.App)
	n.vars.set("np_art", coverURI(t))
	if fade {
		n.fade(0, 100)
	}
	if err := n.tint.setArtwork(t.Artwork); err != nil {
		log.Printf("tint: %v", err)
	}
	n.glyph.setPlaying(t.Playing)
	n.publishProgress()
}

func (n *nowPlaying) publishProgress() {
	t := n.snapshot()
	progress := 0.0
	if t.Duration > 0 {
		progress = t.position(time.Now()) / t.Duration * 100
	}
	n.vars.set("np_progress", fmt.Sprintf("%.1f", progress))
	publishStripFlip(n.vars)
}

func (n *nowPlaying) snapshot() track {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.current
}

func (n *nowPlaying) seek(seconds float64) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.current.Elapsed, n.current.At = seconds, float64(time.Now().UnixNano())/1e9
	return n.send(fmt.Sprintf("seek %.3f", seconds))
}

func (n *nowPlaying) setPlaying(play bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.send(map[bool]string{true: "play", false: "pause"}[play])
}

func (n *nowPlaying) send(command string) error {
	if n.commands == nil {
		return errors.New("now playing helper is not running")
	}
	_, err := fmt.Fprintln(n.commands, command)
	return err
}

func (n *nowPlaying) fade(from, to float64) {
	frames := int(trackFadeFor * stripHz / time.Second)
	ticker := time.NewTicker(time.Second / stripHz)
	defer ticker.Stop()
	for i := 1; i <= frames; i++ {
		<-ticker.C
		n.vars.set("np_fade", strconv.Itoa(int(from+(to-from)*float64(i)/float64(frames))))
	}
}

func sameTitle(a, b string) bool {
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

type pendingLike struct {
	before   string
	accepted bool
}

func (p *pendingLike) confirmed(state string) bool {
	return p.accepted && (state == "liked" || state == "none") && state != p.before
}

func (n *nowPlaying) beginLike(t track) *pendingLike {
	n.mu.Lock()
	if !supportsTrackLike(t.App) || !t.sameTrack(n.current) || n.pendingLike != nil {
		n.mu.Unlock()
		return nil
	}
	before := n.current.like
	if before == "" && sameTitle(t.Title, n.likeTitle) {
		before = n.like
	}
	if before == "disliked" {
		before = "none"
	}
	p := &pendingLike{before: before}
	n.pendingLike = p
	n.mu.Unlock()
	time.AfterFunc(likeTimeout, func() { n.finishLike(p, false) })
	n.publish()
	return p
}

func (n *nowPlaying) finishLike(p *pendingLike, accepted bool) {
	n.mu.Lock()
	if p == nil || n.pendingLike != p {
		n.mu.Unlock()
		return
	}
	p.accepted = accepted
	if !accepted {
		n.pendingLike = nil
	}
	n.mu.Unlock()
	if !accepted {
		n.publish()
	}
}

// confirmLikeLocked only receives state readings matched to the current track.
func (n *nowPlaying) confirmLikeLocked(state string) bool {
	if n.pendingLike == nil || !n.pendingLike.confirmed(state) {
		return false
	}
	n.pendingLike = nil
	return true
}

func (n *nowPlaying) setLike(title, state string) {
	n.mu.Lock()
	changed := n.like != state || n.likeTitle != title
	n.like, n.likeTitle = state, title
	if n.current.App == yandexMusic && sameTitle(n.current.Title, title) && n.confirmLikeLocked(state) {
		changed = true
	}
	if changed && state == "disliked" {
		n.dislikedAt = time.Now()
		time.AfterFunc(dislikeShown, n.publish)
	}
	n.mu.Unlock()
	if changed {
		n.publish()
	}
}

type svgLine struct {
	markup string
	runes  int
}

func span(attr, text string) svgLine {
	return svgLine{fmt.Sprintf(`<tspan %s>%s</tspan>`, attr, html.EscapeString(text)), utf8.RuneCountInString(text)}
}

func join(lines ...svgLine) svgLine {
	out := svgLine{}
	for _, l := range lines {
		out.markup += l.markup
		out.runes += l.runes
	}
	return out
}

func lineWidth(l svgLine) int {
	return int(float64(l.runes*svgFont*60/100) * stripScaleX * 1.16)
}

func shorten(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= stripMaxRunes {
		return string(r)
	}
	return strings.TrimSpace(string(r[:stripMaxRunes]))
}

func trackSVG(t track, like string) string {
	heart := ""
	if t.App == yandexMusic || t.App == spotifyMusic && t.like != "" {
		heart = hearts[like]
	}
	return stripSVG(t.Artist, t.Title, "#fff", heart)
}

func stripSVG(gray, bold, fill, heart string) string {
	artist := span(`fill="`+gray+`"`, shorten(strings.ToLower(gray)))
	title := span(`font-weight="bold"`, shorten(strings.ToLower(bold)))
	lines := []svgLine{join(artist, title)}
	if gray != "" && bold != "" {
		lines = []svgLine{join(artist, span(`fill="`+gray+`"`, " | "), title)}
		if lineWidth(lines[0]) > svgMinWidth {
			lines = []svgLine{artist, title}
		}
	}
	pad := 0
	if heart != "" {
		inset := svgHeight * 6 / 100
		size := svgHeight - 2*inset
		pad = size + 2*inset
		heart = fmt.Sprintf(`<g transform="translate(%d %d) scale(%.2f) rotate(-90 12 12)">%s</g>`,
			inset, inset, float64(size)/24, heart)
	}
	width := svgMinWidth
	for _, l := range lines {
		width = max(width, lineWidth(l)+pad)
	}
	texts := ""
	for i, l := range lines {
		center := svgHeight * (2*i + 1) / (2 * len(lines))
		texts += fmt.Sprintf(`<text transform="translate(%d %d) scale(%.2f 1)">%s</text>`,
			pad+(width-pad)/2, center+svgFont*35/100, stripScaleX, l.markup)
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">%s<g text-anchor="middle" `+
		`font-family="%s" font-size="%d" fill="%s">%s</g></svg>`, width, svgHeight, heart, stripFont, svgFont, fill, texts)
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

func (n *nowPlaying) app() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.current.App
}
