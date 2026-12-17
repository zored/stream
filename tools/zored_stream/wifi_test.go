package main

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRecoverTargets(t *testing.T) {
	for _, c := range []struct {
		last, fallback, ssid string
		want                 []string
	}{
		{"home", "bo phone", "", []string{"home", "bo phone"}},
		{"", "bo phone", "", []string{"bo phone"}},
		{"bo phone", "bo phone", "", []string{"bo phone"}},
		{"", "", "", nil},
	} {
		if got := recoverTargets(c.last, c.fallback, c.ssid); !slices.Equal(got, c.want) {
			t.Errorf("recoverTargets(%q, %q, %q) = %q, want %q", c.last, c.fallback, c.ssid, got, c.want)
		}
	}
}

func TestRecoverDue(t *testing.T) {
	awake := true
	fresh := func() *wifi {
		awake = true
		return &wifi{fallback: "bo phone", awake: func() bool { return awake }, on: true, link: wifiLinkDisconnected, lostAt: time.Now().Add(-wifiLostFor)}
	}
	if !fresh().recoverDueLocked() {
		t.Error("awake, no network for 30 s, wi-fi on: want recovery")
	}
	for name, spoil := range map[string]func(w *wifi){
		"sun off":    func(*wifi) { awake = false },
		"wi-fi off":  func(w *wifi) { w.on = false },
		"online":     func(w *wifi) { w.online = true },
		"just lost":  func(w *wifi) { w.lostAt = time.Now() },
		"never lost": func(w *wifi) { w.lostAt = time.Time{} },
		"joined":     func(w *wifi) { w.ssid, w.link = "home", wifiLinkAssociated },
		"unknown":    func(w *wifi) { w.link = wifiLinkUnknown },
		"hidden":     func(w *wifi) { w.link = wifiLinkAssociated },
		"running":    func(w *wifi) { w.recovering = true },
		"picking":    func(w *wifi) { w.pickTill = time.Now().Add(time.Minute) },
		"joining":    func(w *wifi) { w.joining, w.joinTill = "x", time.Now().Add(time.Minute) },
		"backoff":    func(w *wifi) { w.recoverAt = time.Now().Add(time.Minute) },
	} {
		w := fresh()
		spoil(w)
		if w.recoverDueLocked() {
			t.Errorf("%s: recovery must not start", name)
		}
	}
}

func TestWifiLabel(t *testing.T) {
	if got := wifiLabel("Момент и ВайФай 5G"); got != "Момент и ВайФа" {
		t.Errorf("wifiLabel = %q", got)
	}
}

func TestIpconfigLink(t *testing.T) {
	if l := ipconfigLink("<dictionary> {\n  SSID : bo phone\n  Router : 172.20.10.1\n}"); !l.phone() {
		t.Errorf("hotspot: %+v", l)
	}
	if l := ipconfigLink("  SSID : <redacted>\n  Router : 192.168.4.1\n"); l.phone() || !l.router.IsValid() {
		t.Errorf("router: %+v", l)
	}
	if l := ipconfigLink("  SSID : <redacted>\n"); l.router.IsValid() {
		t.Errorf("no router: %+v", l)
	}
	if l := ipconfigLink("  LinkStatusActive : TRUE\n  SSID : <redacted>\n    Addresses : <array> {\n      0 : 192.168.4.2\n    }\n"); l.association != wifiLinkAssociated || !l.hasIP {
		t.Errorf("redacted but connected with IP: %+v", l)
	}
	if l := ipconfigLink("  LinkStatusActive : FALSE\n    Addresses : <array> {\n      0 : fe80::1\n    }\n"); l.association != wifiLinkDisconnected || l.hasIP {
		t.Errorf("disconnected with link-local IP: %+v", l)
	}
	if l := ipconfigLink(""); l.association != wifiLinkUnknown || l.hasIP {
		t.Errorf("missing link summary: %+v", l)
	}
}

func TestWifiRecoveryAllowed(t *testing.T) {
	down := wifiLink{association: wifiLinkDisconnected}
	up := wifiLink{association: wifiLinkAssociated, hasIP: true}
	for _, tc := range []struct {
		name   string
		before wifiLink
		after  wifiLink
		err    error
		online bool
		want   bool
	}{
		{name: "offline and disconnected", before: down, after: down, want: true},
		{name: "unreadable link", err: errors.New("no link status")},
		{name: "unknown SSID and link state"},
		{name: "associated despite failed probe", before: up},
		{name: "assigned IP despite link-down", before: wifiLink{association: wifiLinkDisconnected, hasIP: true}},
		{name: "reachable", before: down, after: down, online: true},
		{name: "rejoined during probe", before: down, after: up},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := tc.before
			allowed := wifiRecoveryAllowed(func() (wifiLink, error) { return link, tc.err }, func() bool {
				link = tc.after
				return tc.online
			})
			if allowed != tc.want {
				t.Errorf("recovery allowed = %v, want %v", allowed, tc.want)
			}
		})
	}
}

func TestWifiScansPreserveSelection(t *testing.T) {
	w := &wifi{list: []string{"bo phone"}, pick: 0, pickTill: time.Now().Add(wifiPickFor), strip: func(stripNote, time.Duration) {}}
	w.setList([]string{"VK_Team"})
	if got := w.list[w.pick]; got != "bo phone" {
		t.Fatalf("cached scan selected %q", got)
	}
	w.refreshList([]string{"zored_smart", "bo phone", "VK_Team"})
	if got := w.list[w.pick]; got != "bo phone" {
		t.Fatalf("fresh scan selected %q", got)
	}
}

func TestWifiScanWaitsForSelection(t *testing.T) {
	w := &wifi{pick: -1, pickTill: time.Now().Add(wifiPickFor), strip: func(stripNote, time.Duration) {}}
	w.setList([]string{"bo phone", "VK_Team"})
	if w.pick != -1 || !w.confirmPick() || w.joining != "" {
		t.Fatal("scan selected a network without user input")
	}
	if !w.turn(1) || w.list[w.pick] != "bo phone" {
		t.Fatal("first turn did not select the first network")
	}
}

func TestVPN(t *testing.T) {
	vpns, err := parseVPN("barbos-100-5\tConnected\nBarbos_SE\tDisconnected\n\n")
	if err != nil || vpnSummary(vpns) != "up" {
		t.Errorf("up: %v %v", vpns, err)
	}
	if got := vpnSummary(map[string]string{"a": "Disconnected", "b": "Connecting"}); got != "busy" {
		t.Errorf("busy: %s", got)
	}
	if got := vpnSummary(map[string]string{"a": "Disconnected"}); got != "down" {
		t.Errorf("down: %s", got)
	}
	if vpns, err := parseVPN("off\n"); err != nil || vpns != nil {
		t.Errorf("off: %v %v", vpns, err)
	}
}

func TestNextCycle(t *testing.T) {
	cycle := splitList(" bo phone, VK_Team ,zored_smart,")
	if len(cycle) != 3 || cycle[0] != "bo phone" || cycle[1] != "VK_Team" {
		t.Fatalf("splitList: %q", cycle)
	}
	for cur, want := range map[string]string{"bo phone": "VK_Team", "VK_Team": "zored_smart", "zored_smart": "bo phone", "": "bo phone", "zored_5G": "bo phone"} {
		if got := nextCycle(cycle, cur); got != want {
			t.Errorf("nextCycle(%q) = %q, want %q", cur, got, want)
		}
	}
}

func TestTouchCyclesWhilePicking(t *testing.T) {
	w := &wifi{on: true, ssid: "zored_smart", cycle: []string{"bo phone", "VK_Team", "zored_smart"}, strip: func(stripNote, time.Duration) {}}
	w.list, w.pick, w.pickTill = []string{"VK_Team", "zored_smart"}, 1, time.Now().Add(wifiPickFor)
	for _, want := range []string{"bo phone", "VK_Team", "zored_smart", "bo phone"} {
		if err := w.touch(); err != nil {
			t.Fatal(err)
		}
		if got := w.list[w.pick]; got != want {
			t.Fatalf("pick %q, want %q", got, want)
		}
		if w.joining != "" {
			t.Fatalf("touch started a join to %q", w.joining)
		}
	}
}
