package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	wifiPickFor     = 5 * time.Second
	wifiJoinFor     = 15 * time.Second
	vpnAfter        = time.Second
	vpnRereadEvery  = 30 * time.Second
	wifiPollEvery   = 3 * time.Second
	wifiProbeEvery  = 15 * time.Second
	wifiLostFor     = 30 * time.Second
	wifiRecoverWait = time.Minute
	wifiProbeURL    = "http://captive.apple.com/hotspot-detect.html"
	wifiOffline     = "offline"
	wifiNameMaxRune = 14
)

type wifi struct {
	mu        sync.Mutex
	vars      *vars
	strip     func(note stripNote, d time.Duration)
	loading   bool
	cache     []string
	vpn       string
	tunnel    bool
	vpnAt     time.Time
	vpnName   string
	phone     bool
	joining   string
	switching bool
	joinTill  time.Time
	on        bool
	ssid      string
	link      wifiAssociation
	online    bool
	pickTill  time.Time
	list      []string
	pick      int
	errorTil  time.Time

	awake      func() bool
	fallback   string
	last       string
	lostAt     time.Time
	recovering bool
	recoverAt  time.Time
	vpnOwed    bool
	cycle      []string
}

func newWifi(v *vars, vpnName, fallback string, cycle []string, awake func() bool, strip func(stripNote, time.Duration)) *wifi {
	return &wifi{vars: v, vpnName: vpnName, fallback: fallback, cycle: cycle, awake: awake, strip: strip, online: true}
}

func (w *wifi) publish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.publishLocked()
}

func (w *wifi) publishLocked() {
	state, name, phone := "off", w.ssid, w.phone
	switch {
	case time.Now().Before(w.errorTil):
		state = "error"
	case !w.on:
	case w.joining != "" && (w.switching || time.Now().Before(w.joinTill)):
		state, name, phone = "joining", w.joining, false
	case w.ssid == "" && w.link != wifiLinkDisconnected:
		state = "unknown"
	case w.ssid == "":
		state = "on"
	case !w.online:
		state = "nonet"
	default:
		state = "joined"
	}
	w.vars.set("wifi_svg", wifiSVG(state, name, phone, w.vpn))
}

var wifiOnline = func() bool {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(wifiProbeURL)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (w *wifi) recoverDueLocked() bool {
	now := time.Now()
	return w.on && w.link == wifiLinkDisconnected && !w.online && !w.lostAt.IsZero() && now.Sub(w.lostAt) >= wifiLostFor && !w.recovering && !w.picking() &&
		!w.switching && !(w.joining != "" && now.Before(w.joinTill)) && !now.Before(w.recoverAt) &&
		len(recoverTargets(w.last, w.fallback, w.ssid)) > 0 && w.awake()
}

func recoverTargets(last, fallback, ssid string) []string {
	var targets []string
	for _, t := range []string{last, fallback} {
		if t != "" && t != ssid && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	return targets
}

func (w *wifi) power() error {
	w.mu.Lock()
	on := !w.on
	w.closePick()
	w.mu.Unlock()
	if err := wifiSetPower(on); err != nil {
		w.fail()
		return err
	}
	w.poll()
	return nil
}

func (w *wifi) touch() error {
	w.mu.Lock()
	if !w.on {
		w.mu.Unlock()
		return nil
	}
	if w.picking() && len(w.cycle) > 0 {
		w.cycleLocked()
		w.mu.Unlock()
		return nil
	}
	w.list = slices.Clone(w.cache)
	if w.ssid != "" && !slices.Contains(w.list, w.ssid) {
		w.list = append([]string{w.ssid}, w.list...)
	}
	w.pick = slices.Index(w.list, w.ssid)
	w.pickTill = time.Now().Add(wifiPickFor)
	w.loading = true
	w.showLocked()
	w.mu.Unlock()
	go w.scan()
	return nil
}

func (w *wifi) cycleLocked() {
	cur := w.ssid
	if w.pick >= 0 {
		cur = w.list[w.pick]
	}
	next := nextCycle(w.cycle, cur)
	if !slices.Contains(w.list, next) {
		w.list = append(slices.Clone(w.list), next)
	}
	w.pick = slices.Index(w.list, next)
	log.Printf("wi-fi picker: selected %q", next)
	w.pickTill = time.Now().Add(wifiPickFor)
	w.showLocked()
}

func nextCycle(cycle []string, cur string) string {
	i := slices.Index(cycle, cur)
	return cycle[(i+1)%len(cycle)]
}

func (w *wifi) refreshList(list []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cache = list
	if !w.picking() {
		return
	}
	w.updatePickLocked(list)
	w.showLocked()
}

func (w *wifi) setList(list []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cache = list
	if !w.picking() {
		return
	}
	w.updatePickLocked(list)
	w.loading = false
	w.showLocked()
}

func (w *wifi) updatePickLocked(list []string) {
	if w.pick >= 0 {
		selected := w.list[w.pick]
		if !slices.Contains(list, selected) {
			list = append(slices.Clone(list), selected)
		}
		w.pick = slices.Index(list, selected)
	}
	w.list = list
}

func (w *wifi) picking() bool {
	return time.Now().Before(w.pickTill)
}

func (w *wifi) capturing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.picking()
}

func (w *wifi) turn(direction int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.picking() {
		return false
	}
	if len(w.list) > 0 {
		if w.pick < 0 && direction < 0 {
			w.pick = 0
		}
		w.pick = (w.pick + direction + len(w.list)) % len(w.list)
	}
	w.pickTill = time.Now().Add(wifiPickFor)
	w.showLocked()
	return true
}

func (w *wifi) showLocked() {
	name := wifiOffline
	if w.pick >= 0 {
		name = w.list[w.pick]
	} else if w.link != wifiLinkDisconnected && w.ssid == "" {
		name = "unknown"
	}
	color := "#fff"
	if w.loading {
		color = amber
	}
	w.strip(stripNote{text: wifiLabel(name), color: color}, time.Until(w.pickTill))
}

func (w *wifi) confirmPick() bool {
	w.mu.Lock()
	if !w.picking() {
		w.mu.Unlock()
		return false
	}
	if w.switching || w.recovering || w.joining != "" && time.Now().Before(w.joinTill) {
		log.Print("wi-fi picker: knob confirmation ignored while switching")
		w.mu.Unlock()
		return true
	}
	if w.pick < 0 || w.list[w.pick] == w.ssid {
		log.Print("wi-fi picker: knob confirmed without a different network selected")
		w.mu.Unlock()
		return true
	}
	ssid := w.list[w.pick]
	log.Printf("wi-fi picker: knob confirmed %q", ssid)
	w.closePick()
	w.switching = true
	w.joining, w.joinTill, w.online = ssid, time.Now().Add(wifiJoinFor), false
	w.publishLocked()
	w.mu.Unlock()
	go func() {
		defer func() {
			w.mu.Lock()
			w.switching = false
			w.mu.Unlock()
		}()
		time.AfterFunc(wifiJoinFor, w.publish)
		if err := w.switchNetwork(ssid); err != nil {
			log.Printf("wi-fi switch to %q: %v", ssid, err)
			w.mu.Lock()
			w.joining = ""
			w.mu.Unlock()
			w.fail()
			return
		}
		w.poll()
	}()
	return true
}

func (w *wifi) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closePick()
}

func (w *wifi) closePick() {
	if !w.picking() {
		return
	}
	w.pickTill = time.Time{}
	w.strip(stripNote{}, 0)
}

func (w *wifi) fail() {
	w.mu.Lock()
	w.errorTil = time.Now().Add(3 * time.Second)
	w.publishLocked()
	w.mu.Unlock()
	time.AfterFunc(3*time.Second, w.publish)
}

type wifiAssociation uint8

const (
	wifiLinkUnknown wifiAssociation = iota
	wifiLinkDisconnected
	wifiLinkAssociated
)

type wifiLink struct {
	ssid        string
	router      netip.Addr
	association wifiAssociation
	hasIP       bool
}

var iphoneHotspot = netip.MustParsePrefix("172.20.10.0/28")

func (l wifiLink) phone() bool {
	return l.router.IsValid() && iphoneHotspot.Contains(l.router)
}

func ipconfigLink(summary string) wifiLink {
	var l wifiLink
	addresses := false
	for line := range strings.Lines(summary) {
		line = strings.TrimSpace(line)
		if line == "}" {
			addresses = false
		}
		k, v, ok := strings.Cut(line, " : ")
		switch {
		case !ok:
		case k == "LinkStatusActive" && v == "TRUE":
			l.association = wifiLinkAssociated
		case k == "LinkStatusActive" && v == "FALSE":
			l.association = wifiLinkDisconnected
		case k == "Addresses" && v == "<array> {":
			addresses = true
		case addresses:
			if a, err := netip.ParseAddr(v); err == nil && a.IsGlobalUnicast() {
				l.hasIP = true
			}
		case k == "Router" && !l.router.IsValid():
			if a, err := netip.ParseAddr(v); err == nil {
				l.router = a
			}
		}
	}
	return l
}

func wifiRecoveryAllowed(current func() (wifiLink, error), online func() bool) bool {
	disconnected := func() bool {
		l, err := current()
		return err == nil && l.association == wifiLinkDisconnected && !l.hasIP
	}
	return disconnected() && !online() && disconnected()
}

// vpnTunnel is a fork-free hint: a Viscosity (OpenVPN) link is a utun with IPv4, system utuns carry only IPv6.
func vpnTunnel() (bool, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return false, fmt.Errorf("vpn tunnel: %w", err)
	}
	for _, i := range ifs {
		if !strings.HasPrefix(i.Name, "utun") {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return false, fmt.Errorf("vpn tunnel %s: %w", i.Name, err)
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				return true, nil
			}
		}
	}
	return false, nil
}

func vpnStatus() (string, error) {
	vpns, err := vpnConnections()
	if err != nil || vpns == nil {
		return "", err
	}
	return vpnSummary(vpns), nil
}

func vpnSummary(vpns map[string]string) string {
	summary := "down"
	for _, state := range vpns {
		switch state {
		case "Connected":
			return "up"
		case "Disconnected":
		default:
			summary = "busy"
		}
	}
	return summary
}

func parseVPN(out string) (map[string]string, error) {
	if strings.TrimSpace(out) == "off" {
		return nil, nil
	}
	vpns := map[string]string{}
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, state, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			return nil, fmt.Errorf("viscosity line %q", line)
		}
		vpns[name] = state
	}
	return vpns, nil
}

func wifiLabel(name string) string {
	return clip(name, wifiNameMaxRune)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func wifiSVG(state, ssid string, phone bool, vpn string) string {
	color, fill, text := "#fff", "none", "#fff"
	switch state {
	case "off":
		color = gray
	case "joining":
		text = gray
	case "error":
		color = red
	case "joined", "nonet":
		fill = "#fff"
	}
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`)
	cy := iconCY
	name := "wifi-1"
	switch {
	case phone && fill != "none":
		name = "phone-fill"
	case phone:
		name = "phone"
	case state == "off" || state == "error":
		name = "wifi-off"
	case fill != "none":
		name = "wifi"
	}
	b.WriteString(iconAt(name, color, 50, cy, iconSize))
	if state == "nonet" || state == "unknown" {
		fmt.Fprintf(&b, `<circle cx="78" cy="%g" r="5" fill="%s"/>`, cy+22, amber)
	}
	if c, ok := map[string]string{"up": "#fff", "busy": amber, "down": red}[vpn]; ok {
		eye := "eye-fill"
		if vpn == "down" {
			eye = "eye-slash-fill"
		}
		b.WriteString(iconAt(eye, c, 84, 14, 22))
	}
	if ssid != "" {
		b.WriteString(strings.Replace(captionText(ssid, stripFont), `fill="#fff"`, `fill="`+text+`"`, 1))
	}
	b.WriteString(`</svg>`)
	return dataURI(b.String())
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
