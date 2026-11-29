package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakePower(t *testing.T, running *bool) (*power, *[]string) {
	calls := new([]string)
	p := &power{vars: &vars{sent: map[string]string{}}, os: powerBackend{
		active:     func() (bool, error) { return *running, nil },
		start:      func() error { *calls = append(*calls, "start"); *running = true; return nil },
		end:        func() error { *calls = append(*calls, "end"); *running = false; return nil },
		activity:   func() error { *calls = append(*calls, "active"); return nil },
		sleep:      func() error { *calls = append(*calls, "sleep"); return nil },
		screensOff: func() (bool, error) { return false, nil },
		locked:     func() (bool, error) { return false, nil },
	}}
	postVar = func(string, string) error { return nil }
	t.Cleanup(func() { postVar = post })
	return p, calls
}

func tapPower(t *testing.T, p *power) {
	t.Helper()
	if err := p.down(); err != nil {
		t.Fatal(err)
	}
	if err := p.up(); err != nil {
		t.Fatal(err)
	}
}

func TestTapTogglesWithoutRestart(t *testing.T) {
	running := false
	p, calls := fakePower(t, &running)
	for range 3 {
		tapPower(t, p)
	}
	if got := strings.Join(*calls, ","); got != "start,end,active,start" {
		t.Errorf("calls = %s, want start,end,active,start", got)
	}
}

func TestTapEndsSessionStartedElsewhere(t *testing.T) {
	running := false
	p, calls := fakePower(t, &running)
	running = true
	tapPower(t, p)
	running = false
	tapPower(t, p)
	if got := strings.Join(*calls, ","); got != "end,active,start" {
		t.Errorf("calls = %s, want end,active,start: a tap on a stale tile must not restart a running session", got)
	}
}

func TestHoldSleeps(t *testing.T) {
	running := true
	p, calls := fakePower(t, &running)
	p.downAt = time.Now().Add(-2 * time.Second)
	if err := p.up(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, ","); got != "end,sleep" {
		t.Errorf("calls = %s, want end,sleep", got)
	}
	*calls = nil
	p.downAt = time.Now().Add(-4 * time.Second)
	if err := p.up(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Errorf("release past 3 s: calls = %v, want none", *calls)
	}
}

func TestTouchRateLimited(t *testing.T) {
	calls := 0
	a := &activity{declare: func() error { calls++; return nil }}
	a.touch()
	a.touch()
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	a.last = time.Now().Add(-touchEvery)
	a.touch()
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestAmphetamineSuppressesScreensOff(t *testing.T) {
	sent := map[string]string{}
	p, _ := fakePower(t, new(bool))
	postVar = func(name, value string) error { sent[name] = value; return nil }
	p.os.screensOff = func() (bool, error) { return true, nil }
	p.active = true
	p.publish()
	if sent["screen_off"] != "0" || sent["power_svg"] != powerSVG("on", false) {
		t.Errorf("active session, screens off: screen_off = %q, want 0 and the filled sun", sent["screen_off"])
	}
	p.active = false
	p.publish()
	if sent["screen_off"] != "1" || sent["power_svg"] != powerSVG("sleep", false) {
		t.Errorf("no session, screens off: screen_off = %q, want 1 and the moon", sent["screen_off"])
	}
}

func TestScreensOffMoonThenLock(t *testing.T) {
	sent := map[string]string{}
	p, _ := fakePower(t, new(bool))
	postVar = func(name, value string) error { sent[name] = value; return nil }
	p.os.screensOff = func() (bool, error) { return true, nil }
	p.os.locked = func() (bool, error) { return true, nil }
	p.publish()
	if sent["screen_off"] != "1" || sent["power_svg"] != powerSVG("sleep", false) {
		t.Errorf("screen_off = %q, power_svg sleep = %v", sent["screen_off"], sent["power_svg"] == powerSVG("sleep", false))
	}
	p.os.screensOff = func() (bool, error) { return false, nil }
	p.publish()
	if sent["screen_off"] != "0" || sent["power_svg"] != powerSVG("off", true) {
		t.Errorf("locked after wake: screen_off = %q, want 0 and the sun with the lock beside it", sent["screen_off"])
	}
	p.os.locked = func() (bool, error) { return false, nil }
	p.publish()
	if sent["power_svg"] != powerSVG("off", false) {
		t.Error("unlocked: want the sun without the lock")
	}
}

func TestPowerHoldFrame(t *testing.T) {
	p, calls := fakePower(t, new(bool))
	p.os.locked = func() (bool, error) { return true, nil }
	p.downAt = time.Now().Add(-2 * time.Second)
	p.publish()
	if got := p.vars.sent["power_svg"]; got != powerSVG("arm", false) {
		t.Error("armed hold should show the filled moon without a lock")
	}
	p.downAt = time.Now().Add(-4 * time.Second)
	p.publish()
	if got := p.vars.sent["power_svg"]; got != powerSVG("off", true) {
		t.Error("canceled hold should show the sun with the lock")
	}
	if len(*calls) != 0 {
		t.Errorf("hold before release called %v", *calls)
	}
}

func TestPowerPollTracksScreenWithUnchangedSession(t *testing.T) {
	p, _ := fakePower(t, new(bool))
	p.poll()
	p.os.screensOff = func() (bool, error) { return true, nil }
	p.poll()
	if p.vars.sent["screen_off"] != "1" || p.vars.sent["power_svg"] != powerSVG("sleep", false) {
		t.Error("screen off should redraw the tile even when keep-awake is unchanged")
	}
	p.os.screensOff = func() (bool, error) { return false, nil }
	p.os.locked = func() (bool, error) { return true, nil }
	p.poll()
	if p.vars.sent["screen_off"] != "0" || p.vars.sent["power_svg"] != powerSVG("off", true) {
		t.Error("screen wake while locked should redraw the sun and lock")
	}
}

func TestLockSitsBesideTheSun(t *testing.T) {
	for _, state := range []string{"on", "off"} {
		svg, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(powerSVG(state, true), "data:image/svg+xml;base64,"))
		if err != nil {
			t.Fatal(err)
		}
		sun := map[string]string{"on": "sun-fill", "off": "sun"}[state]
		if !strings.Contains(string(svg), iconAt(sun, "#fff", 50, iconCY, iconSize)) {
			t.Errorf("%s: want the sun kept under the lock", state)
		}
		if !strings.Contains(string(svg), iconAt("lock-fill", gray, lockCX, lockCY, lockSize)) {
			t.Errorf("%s: want a gray lock in the corner", state)
		}
	}
	if lockCX+lockSize/2 > 94 || lockCY-lockSize/2 < 6 {
		t.Errorf("lock leaves the 6%% inset: cx %g cy %g", lockCX, lockCY)
	}
}

func TestSleepMoonIsHollow(t *testing.T) {
	if powerSVG("sleep", false) != dataURI(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`+iconAt("moon", "#fff", 50, 50, iconSize)+`</svg>`) {
		t.Error("screens-off moon: want the outline moon, centered")
	}
}

func TestDaemonNeverWritesClamshellSleep(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "kPMSetClamshellSleepState") {
			t.Errorf("%s: writes the shared clamshell-sleep bit; it clobbers powerd's desktop mode and sleeps a lid-closed Mac (invariants S8)", f)
		}
	}
}
