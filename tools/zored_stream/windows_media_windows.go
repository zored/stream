package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/zored/stream/tools/zored_stream/internal/mediakey"
	"github.com/zored/stream/tools/zored_stream/internal/trackknob"
	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
)

func main() {
	volumeAddr := flag.String("volume", "127.0.0.1:47113", "media control address")
	usageAddr := flag.String("usage", "127.0.0.1:47116", "Codex usage HTTP address")
	seekAddr := flag.String("seek", "127.0.0.1:47119", "track knob address")
	aiAddr := flag.String("ai", "127.0.0.1:47117", "right strip gestures address")
	agentsAddr := flag.String("agents", "127.0.0.1:47120", "Orca chats HTTP address")
	brightnessAddr := flag.String("brightness", "127.0.0.1:47118", "display and controller brightness address")
	controllerBrightness := flag.Int("controller-brightness", 100, "initial controller brightness percentage")
	powerAddr := flag.String("power", "127.0.0.1:47122", "keep-awake address")
	headphonesAddr := flag.String("headphones", "127.0.0.1:47123", "headphones HTTP address")
	wifiAddr := flag.String("wifi", "127.0.0.1:47124", "Wi-Fi HTTP address")
	caffeine := flag.String("caffeine", "", "path to Caffeine (defaults to caffeine-1.98/caffeine64.exe beside the daemon)")
	kvmAddr := flag.String("kvm", "127.0.0.1:47125", "monitor KVM address")
	calendarAddr := flag.String("calendar", "127.0.0.1:47126", "Outlook calendar HTTP address")
	inputAddr := flag.String("input", "127.0.0.1:47127", "keyboard layout HTTP address")
	emojiAddr := flag.String("emoji", "127.0.0.1:47128", "emoji picker HTTP address")
	switchAddr := flag.String("switch", "127.0.0.1:47132", "window switcher HTTP address")
	unreadAddr := flag.String("unread", "127.0.0.1:47130", "unread Telegram chats HTTP address")
	weatherAddr := flag.String("weather", "127.0.0.1:47131", "weather HTTP address")
	weatherLat := flag.Float64("weather-lat", 55.7558, "weather latitude")
	weatherLon := flag.Float64("weather-lon", 37.6173, "weather longitude")
	usageProxy := flag.String("usage-proxy", "", "HTTP proxy for Open-Meteo")
	launcherPath := flag.String("gta-launcher", "", "path to GTA6 Launcher.exe (defaults to ai/steamdeck/launcher in the user profile)")
	flag.StringVar(&mediaCommandPort, "media-command-port", mediaCommandPort, "local helper command port")
	dialFile := flag.String("dial-config", "", "D100H JSON bindings file; empty = defaults")
	dialEnabled := flag.Bool("dial", true, "enable D100H GATT input")
	flag.Parse()
	dial, err := loadDialConfig(*dialFile, *volumeAddr)
	if err != nil {
		log.Fatal(err)
	}
	dial.Enabled = dial.Enabled && *dialEnabled
	if *launcherPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		*launcherPath = filepath.Join(home, "ai", "steamdeck", "launcher", "GTA6 Launcher.exe")
	}
	launcher := gtaLauncher{path: *launcherPath}
	v := &vars{sent: map[string]string{}}
	us := &usage{vars: v, every: 15 * time.Minute, wake: make(chan struct{}, 1)}
	orca := newOrca(v, func(uri string) { us.cover("orca", uri) })
	cs := newChats(v, func() {}, func(uri string) { us.cover("chats", uri) })
	cs.claimStrips = orca.close
	orcaControls := windowsOrcaControls{orca: orca, claimStrips: cs.close}
	hints := newKnobHints(v, readOrientation)
	overlay := newStripOverlay(v)
	em, sw := newEmoji(v, overlay), newSwitcher(v, overlay)
	pk := pickers{em, sw}
	wf := newWifi(v, "", "", nil, nil, us.say)
	pickerOpen := func() bool { return em.isOpen() || sw.isOpen() }
	hints.own("l0", pickerOpen)
	hints.own("r0", func() bool { return pickerOpen() || wf.capturing() })
	tileModes.add(mode{"wifi", wf.capturing, wf.close})
	tileModes.add(mode{"emoji", em.isOpen, em.close})
	tileModes.add(mode{"switch", sw.isOpen, sw.close})
	hints.own("r0", orca.capturing)
	hints.own("r1", orca.capturing)
	tileModes.add(mode{"orca", orca.capturing, orca.close})
	agentsMux := http.NewServeMux()
	handle(agentsMux, "/agent/focus", orcaControls.focus)
	handle(agentsMux, "/agent/new", orca.newWindowsChat)
	handle(agentsMux, "/agent/down", hintPress(hints, "r1", true, func() error { return orcaControls.down(0) }))
	handle(agentsMux, "/agent/up", hintPress(hints, "r1", false, func() error { return orcaControls.up(0) }))
	handle(agentsMux, "/agent/tile/down", func() error { return orcaControls.down(1) })
	handle(agentsMux, "/agent/tile/up", func() error { return orcaControls.up(1) })
	handle(agentsMux, "/agent/back", func() error { hints.turn("r1", -1); return orcaControls.turn(-1) })
	handle(agentsMux, "/agent/forward", func() error { hints.turn("r1", 1); return orcaControls.turn(1) })
	go orcaControls.watchFront()
	go orca.poll()
	go orca.animate()
	go runWindowsPoll(250*time.Millisecond, orca.expire)
	pw, err := newWindowsPower(*caffeine, v)
	if err != nil {
		log.Fatal(err)
	}
	powerMux := http.NewServeMux()
	handle(powerMux, "/power/toggle", pw.toggle)
	handle(powerMux, "/power/down", pw.down)
	handle(powerMux, "/power/up", pw.up)
	go func() { log.Fatal(http.ListenAndServe(*powerAddr, powerMux)) }()
	go func() {
		pw.poll()
		for range time.Tick(awakePollEvery) {
			pw.poll()
		}
	}()
	hp := newHeadphones(v)
	headphonesMux := http.NewServeMux()
	handle(headphonesMux, "/headphones/toggle", hp.toggle)
	go func() { log.Fatal(http.ListenAndServe(*headphonesAddr, headphonesMux)) }()
	go func() {
		hp.poll()
		for range time.Tick(headphonesPoll) {
			hp.poll()
		}
	}()
	np := &nowPlaying{vars: v, glyph: newGlyph(v), tint: newTint(v), trackLikes: true}
	likes := &windowsLikes{np: np, wake: make(chan struct{}, 1)}
	vol, err := newVolume(v)
	if err != nil {
		log.Fatal(err)
	}
	b := vol.bar
	br := newWindowsBrightness(b, *controllerBrightness)
	brightnessMux := http.NewServeMux()
	publishBrightness := func(action func() (int, error)) func() error {
		return func() error {
			level, err := action()
			if err == nil {
				v.set("ctl_brightness", strconv.Itoa(level))
			}
			return err
		}
	}
	brightnessTurn := func(direction int) func() error {
		return func() error {
			hints.turn("r0", direction)
			if orca.scroll(direction) || wf.turn(direction) || pk.turn(emojiRight, direction) {
				return nil
			}
			return publishBrightness(func() (int, error) { return br.turn(direction) })()
		}
	}
	handle(brightnessMux, "/brightness/down", brightnessTurn(-1))
	handle(brightnessMux, "/brightness/up", brightnessTurn(1))
	handle(brightnessMux, "/brightness/hold", hintPress(hints, "r0", true, func() error {
		if wf.confirmPick() {
			return nil
		}
		if took, err := pk.press(emojiRight); took {
			return err
		}
		return publishBrightness(br.hold)()
	}))
	handle(brightnessMux, "/brightness/release", hintPress(hints, "r0", false, func() error {
		pk.release(emojiRight)
		return publishBrightness(br.release)()
	}))
	go func() { log.Fatal(http.ListenAndServe(*brightnessAddr, windowsModes(brightnessMux))) }()
	sk := newSkip(v)
	usageMux := http.NewServeMux()
	usageMux.HandleFunc("GET /usage", us.serveJSON)
	handle(usageMux, "/usage/refresh", us.refresh)
	go us.run()
	go func() { log.Fatal(http.ListenAndServe(*usageAddr, usageMux)) }()
	wx, err := newWeather(v, *weatherLat, *weatherLon, *usageProxy)
	if err != nil {
		log.Fatal(err)
	}
	hints.own("l2", func() bool { return wx.browsing() && !cs.capturing() })
	for _, name := range []string{"l0", "l1", "l2"} {
		hints.own(name, cs.capturing)
	}
	tileModes.add(mode{"chats", cs.capturing, cs.close})
	tileModes.add(mode{"weather", wx.browsing, wx.close})
	go cs.animate()
	go cs.run(context.Background(), "tg", tgChats)
	go wx.run()
	go func() {
		for range time.Tick(time.Second) {
			cs.publish()
			wx.publish()
		}
	}()
	go np.glyph.animate()
	go np.tint.animate()
	go b.animate()
	go sk.animate()
	go np.run()
	go likes.run()
	vol.publish()
	go func() {
		for range time.Tick(250 * time.Millisecond) {
			if err := vol.poll(); err != nil {
				log.Printf("volume: %v", err)
			}
		}
	}()
	np.tint.publish()
	np.glyph.publish()
	b.publish()
	v.set("np_fade", "100")
	go func() {
		for range time.Tick(3 * time.Second) {
			np.publishProgress()
		}
	}()
	panel := &gtaPanel{vars: v, cells: map[string]*gtaCell{
		"ps5":   {up: wf.touch, hold: wf.power, command: launcher.action("--ps5")},
		"steam": {down: inputNext, command: launcher.action("--steam")},
		"stop":  {down: em.tile, command: launcher.action("--stop")},
		"power": {down: sw.tileDown, up: sw.tileUp, command: launcher.action("--power")},
	}}
	panel.publish()
	in := &input{vars: v}
	inputMux := http.NewServeMux()
	handle(inputMux, "/input/next", inputNext)
	go func() { log.Fatal(http.ListenAndServe(*inputAddr, inputMux)) }()
	go inputWatch(in.publish)
	go func() {
		for range time.Tick(10 * time.Second) {
			v.forget()
			us.draw()
			panel.publish()
			em.publish()
			sw.publish()
			wf.publish()
			v.set("ctl_brightness", strconv.Itoa(br.level()))
			np.publish()
			np.glyph.publish()
			np.tint.publish()
			b.publish()
		}
	}()
	seeker := &seeker{np: np, bar: b}
	knob := &trackknob.Knob{
		Seek: seeker.turn,
		Skip: func(d int) error {
			sk.show(d)
			if d < 0 {
				return winmedia.Post(18)
			}
			return winmedia.Post(17)
		},
		Play: func() error { return winmedia.Post(16) },
		Like: likes.press,
	}
	seekMux := http.NewServeMux()
	handle(seekMux, "/track/down", hintPress(hints, "l1", true, chatKnobPress(cs, 1, true, knob.Down)))
	handle(seekMux, "/track/up", hintPress(hints, "l1", false, chatKnobPress(cs, 1, false, knob.Up)))
	seekTurn := func(direction int) func() error {
		return func() error {
			hints.turn("l1", direction)
			if cs.msgTurn(direction) {
				return nil
			}
			return knob.Turn(direction)
		}
	}
	handle(seekMux, "/seek/back", seekTurn(-1))
	handle(seekMux, "/seek/forward", seekTurn(1))
	mux := http.NewServeMux()
	handle(mux, "/gta/ps5", launcher.action("--ps5"))
	handle(mux, "/gta/steam", launcher.action("--steam"))
	handle(mux, "/gta/stop", launcher.action("--stop"))
	handle(mux, "/gta/power", launcher.action("--power"))
	handle(mux, "/gta/open", func() error { panel.extend(); return nil })
	mux.HandleFunc("POST /gta/{tile}/{edge}", func(w http.ResponseWriter, r *http.Request) {
		tile, edge := r.PathValue("tile"), r.PathValue("edge")
		if panel.cells[tile] == nil || edge != "up" && edge != "down" && (tile != "ps5" || edge != "hold") {
			http.NotFound(w, r)
			return
		}
		if err := panel.edge(tile, edge); err != nil {
			log.Printf("%s: %v", r.URL.Path, err)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	cal := newCalendar(v, func() {}, func(uri string) { us.cover("calendar", uri) })
	calendarMux := http.NewServeMux()
	handle(calendarMux, "/tile/24/press", cal.press)
	handle(calendarMux, "/button/5/press", cal.press)
	if err := setupWindowsTimers(mux, v, hints, cal); err != nil {
		log.Fatal(err)
	}
	tileModes.add(mode{"calendar", cal.capturing, cal.close})
	hints.own("r2", cal.capturing)
	go func() { log.Fatal(http.ListenAndServe(*calendarAddr, windowsModes(calendarMux))) }()
	go func() {
		cal.poll()
		for range time.Tick(calPollEvery) {
			cal.poll()
		}
	}()
	go func() {
		cal.publish()
		for range time.Tick(time.Second) {
			cal.publish()
		}
	}()
	mux.HandleFunc("POST /key/{name}", mediakey.Handler(winmedia.Post))
	volumeAction := func(fn func() error) func() error {
		return func() error {
			if err := fn(); err != nil {
				return err
			}
			vol.publish()
			return nil
		}
	}
	volumeTurn := func(direction int) func() error {
		return func() error {
			hints.turn("l0", direction)
			if pk.turn(emojiLeft, direction) || cs.turn(direction) {
				return nil
			}
			return volumeAction(func() error { return vol.step(direction) })()
		}
	}
	handle(mux, "/volume/up", volumeTurn(1))
	handle(mux, "/volume/down", volumeTurn(-1))
	handle(mux, "/volume/mute", hintPress(hints, "l0", true, func() error {
		if took, err := pk.press(emojiLeft); took {
			return err
		}
		return chatKnobPress(cs, 0, true, volumeAction(vol.toggleMute))()
	}))
	handle(mux, "/volume/release", hintPress(hints, "l0", false, func() error {
		pk.release(emojiLeft)
		_, err := cs.knob(0, false)
		return err
	}))
	mux.HandleFunc("POST /volume/drag", func(w http.ResponseWriter, r *http.Request) {
		dy, err := strconv.ParseFloat(r.URL.Query().Get("dy"), 64)
		if err != nil {
			http.Error(w, "invalid dy", http.StatusBadRequest)
			return
		}
		if pk.drag(emojiLeft, dy) || cs.capturing() || orca.capturing() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err = vol.drag(dy); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		vol.publish()
		w.WriteHeader(http.StatusNoContent)
	})
	handle(mux, "/nowplaying/show", func() error { np.glyph.show(); return nil })
	handle(mux, "/nowplaying/like", likes.press)
	ts := &tileSwipe{actions: map[string]func() error{
		"l": func() error { sk.show(-1); return winmedia.Post(18) },
		"r": func() error { sk.show(1); return winmedia.Post(17) },
		"u": likes.press,
		"d": likes.dislike,
	}}
	mux.HandleFunc("POST /tile/swipe", ts.serve)
	handle(mux, "/nowplaying/tap", ts.tap(func() error { return winmedia.Post(16) }))
	weatherMux := http.NewServeMux()
	handle(weatherMux, "/tile/23/press", wx.press)
	unreadMux := http.NewServeMux()
	handle(unreadMux, "/tile/22/down", cs.down)
	handle(unreadMux, "/tile/22/up", cs.up)
	wx.registerKnob(unreadMux, cs, hints)
	cs.photos.serve(unreadMux, cs.closePhoto)
	startWindowsPickers(em, sw, wf, pk, *emojiAddr, *switchAddr, *wifiAddr, *aiAddr)
	go hints.run()
	go func() { log.Fatal(http.ListenAndServe(*agentsAddr, windowsModes(agentsMux))) }()
	go func() { log.Fatal(http.ListenAndServe(*unreadAddr, windowsModes(unreadMux))) }()
	go func() { log.Fatal(http.ListenAndServe(*weatherAddr, windowsModes(weatherMux))) }()
	go func() { log.Fatal(http.ListenAndServe(*kvmAddr, kvmRoutes(switchToMac))) }()
	go func() { log.Fatal(http.ListenAndServe(*seekAddr, windowsModes(seekMux))) }()
	startDial(context.Background(), dial, windowsDialActions{dialMedia{vol, br, seeker, winmedia.Post}})
	log.Fatal(http.ListenAndServe(*volumeAddr, windowsModes(mux)))
}

func windowsModes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method == http.MethodPost {
			tileModes.check()
			kickHints()
		}
	})
}

func hintPress(hints *knobHints, name string, down bool, action func() error) func() error {
	return func() error {
		hints.press(name, down)
		return action()
	}
}

func chatKnobPress(cs *chats, row int, down bool, fallback func() error) func() error {
	return func() error {
		if took, err := cs.knob(row, down); took {
			return err
		}
		return fallback()
	}
}
