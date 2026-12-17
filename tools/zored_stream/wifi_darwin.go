package main

/*
#cgo LDFLAGS: -framework CoreWLAN -framework Foundation
#include <stdlib.h>
#include "wifi_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"
)

func wifiPower() (bool, error) {
	switch C.wifi_power() {
	case 1:
		return true, nil
	case 0:
		return false, nil
	}
	return false, errors.New("wi-fi: no interface")
}

func wifiSetPower(on bool) error {
	flag := 0
	if on {
		flag = 1
	}
	if C.wifi_set_power(C.int(flag)) == 0 {
		return fmt.Errorf("wi-fi: set power %v failed", on)
	}
	return nil
}

func wifiCurrent() (wifiLink, error) {
	out, err := exec.Command("/usr/sbin/ipconfig", "getsummary", "en0").Output()
	if err != nil {
		return wifiLink{}, fmt.Errorf("ipconfig getsummary: %w", err)
	}
	l := ipconfigLink(string(out))
	var ssid *C.char
	if C.wifi_ssid(&ssid) == 0 {
		return l, errors.New("wi-fi: CoreWiFi has no CWFInterface")
	}
	defer C.free(unsafe.Pointer(ssid))
	l.ssid = C.GoString(ssid)
	if l.ssid != "" {
		l.association = wifiLinkAssociated
	}
	return l, nil
}

const wifiMenu = `on run argv
	set mode to item 1 of argv
	tell application "System Events" to tell process "ControlCenter"
		set items_ to menu bar items of menu bar 1
		repeat 25 times
			if (count of windows) is 0 then exit repeat
			delay 0.1
		end repeat
		repeat with i from 1 to count of items_
			if description of item i of items_ starts with "Control Center" then
				perform action "AXPress" of item i of items_
				exit repeat
			end if
		end repeat
		repeat 10 times
			if (count of windows) > 0 then exit repeat
			delay 0.1
		end repeat
		if (count of windows) is 0 then error "Control Center did not open"
		delay 0.3
		set tile to missing value
		repeat with e in (UI elements of group 1 of window 1)
			try
				if value of attribute "AXIdentifier" of e is "controlcenter-wifi" then set tile to e
			end try
		end repeat
		if tile is missing value then
			key code 53
			error "no wi-fi tile in Control Center"
		end if
		perform (first action of tile whose name contains "show details")
		set previous to {}
		repeat 20 times
			delay 0.2
			set nodes to {}
			try
				set nodes to entire contents of window 1
			end try
			set found to {}
			repeat with e in nodes
				set id_ to ""
				try
					set id_ to value of attribute "AXIdentifier" of e
				end try
				if id_ starts with "wifi-network-" then
					considering case
						if mode is "join" and id_ is "wifi-network-" & item 2 of argv then
							click e
							delay 0.3
							key code 53
							return "ok"
						end if
					end considering
					set end of found to text 14 thru -1 of id_
				end if
			end repeat
			if mode is "list" and found is not {} and found is previous then
				key code 53
				set AppleScript's text item delimiters to linefeed
				return found as text
			end if
			set previous to found
		end repeat
		key code 53
		if mode is "list" then return ""
		error "not in the Wi-Fi menu: " & item 2 of argv
	end tell
end run`

var wifiMenuMu sync.Mutex

const wifiMenuJoinFor = 35 * time.Second

func wifiNativeMenu(ssid string) (string, string, error) {
	wifiMenuMu.Lock()
	defer wifiMenuMu.Unlock()
	var name, current, failure *C.char
	if ssid != "" {
		name = C.CString(ssid)
		defer C.free(unsafe.Pointer(name))
	}
	out := C.wifi_menu(name, &current, &failure)
	defer C.free(unsafe.Pointer(current))
	if failure != nil {
		defer C.free(unsafe.Pointer(failure))
		return "", "", errors.New(C.GoString(failure))
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out), C.GoString(current), nil
}

func wifiMenuRun(args ...string) (string, error) {
	wifiMenuMu.Lock()
	defer wifiMenuMu.Unlock()
	out, err := exec.Command("/usr/bin/osascript", append([]string{"-e", wifiMenu}, args...)...).CombinedOutput()
	if err != nil {
		log.Printf("wi-fi menu %q retry: %s", args, strings.TrimSpace(string(out)))
		time.Sleep(time.Second)
		out, err = exec.Command("/usr/bin/osascript", append([]string{"-e", wifiMenu}, args...)...).CombinedOutput()
	}
	if err != nil {
		return "", fmt.Errorf("wi-fi menu %q: %w: %s", args, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func wifiList(fresh bool) ([]string, error) {
	flag := 0
	if fresh {
		flag = 1
	}
	var failure *C.char
	out := C.wifi_list(C.int(flag), &failure)
	if failure != nil {
		defer C.free(unsafe.Pointer(failure))
		return nil, errors.New(C.GoString(failure))
	}
	defer C.free(unsafe.Pointer(out))
	if list := C.GoString(out); list != "" {
		return strings.Split(list, "\n"), nil
	}
	return nil, nil
}

func wifiJoinCore(ssid string, recovery C.int) error {
	name := C.CString(ssid)
	defer C.free(unsafe.Pointer(name))
	failure := C.wifi_join(name, recovery)
	if failure == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(failure))
	return errors.New(C.GoString(failure))
}

func wifiJoin(ssid string) error {
	if C.wifi_requires_menu() != 0 {
		return wifiJoinMenu(ssid)
	}
	err := wifiJoinCore(ssid, 0)
	if err == nil {
		log.Printf("wi-fi join %q: CoreWiFi associated", ssid)
		return nil
	}
	log.Printf("wi-fi join %q: %v, trying Control Center", ssid, err)
	_, err = wifiMenuRun("join", ssid)
	return err
}

func wifiJoinMenu(ssid string) error {
	log.Printf("wi-fi join %q: requesting through Control Center", ssid)
	if _, _, err := wifiNativeMenu(ssid); err != nil {
		return err
	}
	var last error
	deadline := time.Now().Add(wifiMenuJoinFor)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		_, current, err := wifiNativeMenu("")
		if err != nil {
			last = err
			continue
		}
		if current == ssid {
			log.Printf("wi-fi join %q: Control Center confirmed association", ssid)
			return nil
		}
		last = fmt.Errorf("Control Center reports current network %q", current)
	}
	return fmt.Errorf("Control Center did not confirm association: %w", last)
}

func wifiRecoveryReady() bool {
	return wifiRecoveryAllowed(func() (wifiLink, error) {
		on, err := wifiPower()
		if err != nil || !on {
			return wifiLink{}, err
		}
		return wifiCurrent()
	}, wifiOnline)
}

//export wifi_may_recover
func wifi_may_recover() C.int {
	if wifiRecoveryReady() {
		return 1
	}
	return 0
}

const viscosityState = `if application "Viscosity" is running then
	tell application "Viscosity"
		set out to ""
		repeat with c in connections
			set out to out & (name of c) & tab & (state of c) & linefeed
		end repeat
		return out
	end tell
end if
return "off"`

func vpnConnections() (map[string]string, error) {
	out, err := exec.Command("/usr/bin/osascript", "-e", viscosityState).Output()
	if err != nil {
		return nil, fmt.Errorf("viscosity state: %w", err)
	}
	return parseVPN(string(out))
}

func vpnRun(script string, args ...string) error {
	out, err := exec.Command("/usr/bin/osascript", append([]string{"-e", script}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("viscosity: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func vpnDisconnectAll() error {
	return vpnRun(`tell application "Viscosity" to disconnectall`)
}

func vpnConnect(name string) error {
	return vpnRun("on run argv\n\ttell application \"Viscosity\" to connect (item 1 of argv)\nend run", name)
}

func (w *wifi) poll() {
	on, err := wifiPower()
	if err != nil {
		log.Print(err)
		return
	}
	var link wifiLink
	if on {
		if link, err = wifiCurrent(); err != nil {
			log.Print(err)
			link.association = wifiLinkUnknown
		}
	}
	tunnel, err := vpnTunnel()
	if err != nil {
		log.Print(err)
	}
	w.mu.Lock()
	stale := tunnel != w.tunnel || w.vpn == "busy" || time.Since(w.vpnAt) >= vpnRereadEvery
	w.mu.Unlock()
	vpn := ""
	if stale {
		if vpn, err = vpnStatus(); err != nil {
			log.Print(err)
		}
	}
	w.mu.Lock()
	if stale {
		w.vpn, w.tunnel, w.vpnAt = vpn, tunnel, time.Now()
	}
	changed := link.ssid != w.ssid || link.association != w.link
	w.on, w.ssid, w.phone, w.link = on, link.ssid, link.phone(), link.association
	switch {
	case !on || link.association != wifiLinkDisconnected || link.hasIP:
		w.lostAt = time.Time{}
	case w.lostAt.IsZero():
		w.lostAt = time.Now()
	}
	lost := w.recoverDueLocked()
	w.recovering = w.recovering || lost
	if link.ssid != "" && link.ssid == w.joining {
		w.joining = ""
	}
	w.publishLocked()
	w.mu.Unlock()
	if changed {
		go w.probe()
	}
	if lost {
		go w.recover()
	}
}

func (w *wifi) probe() bool {
	online := wifiOnline()
	w.mu.Lock()
	w.online = online
	restore, ssid := false, w.ssid
	if online {
		if w.ssid != "" && w.ssid != w.fallback {
			w.last = w.ssid
		}
		if w.vpnOwed {
			w.vpnOwed, restore = false, true
		}
	}
	w.publishLocked()
	w.mu.Unlock()
	if restore {
		go w.restoreVPN(ssid, false)
	}
	return online
}

func (w *wifi) recover() {
	defer func() {
		w.mu.Lock()
		w.recovering, w.recoverAt, w.joining = false, time.Now().Add(wifiRecoverWait), ""
		w.publishLocked()
		w.mu.Unlock()
	}()
	w.mu.Lock()
	targets := recoverTargets(w.last, w.fallback, w.ssid)
	w.mu.Unlock()
	log.Printf("wi-fi recover: no network for %v, trying %q", wifiLostFor, targets)
	if w.vpnName != "" {
		if !wifiRecoveryReady() {
			return
		}
		if err := vpnDisconnectAll(); err != nil {
			log.Print(err)
			return
		}
		w.mu.Lock()
		w.vpnOwed = true
		w.mu.Unlock()
	}
	for _, ssid := range targets {
		if !wifiRecoveryReady() {
			return
		}
		w.mu.Lock()
		w.joining, w.joinTill = ssid, time.Now().Add(wifiJoinFor+wifiJoinFor)
		w.publishLocked()
		w.mu.Unlock()
		if err := wifiJoinCore(ssid, 1); err != nil {
			log.Printf("wi-fi recover: %v", err)
			continue
		}
		if w.waitOnline(ssid) {
			log.Printf("wi-fi recover: online through %q", ssid)
			return
		}
		log.Printf("wi-fi recover: %q has no internet", ssid)
	}
	w.fail()
}

func (w *wifi) waitOnline(ssid string) bool {
	for deadline := time.Now().Add(wifiJoinFor); time.Now().Before(deadline); {
		time.Sleep(time.Second)
		if l, err := wifiCurrent(); err != nil || l.ssid != ssid || !l.router.IsValid() {
			continue
		}
		w.poll()
		if w.probe() {
			return true
		}
	}
	return false
}

func (w *wifi) scan() {
	if C.wifi_requires_menu() != 0 {
		out, current, err := wifiNativeMenu("")
		if err == nil {
			var list []string
			if out != "" {
				list = strings.Split(out, "\n")
			}
			log.Printf("wi-fi picker: Control Center returned %d networks, current=%q", len(list), current)
			for _, ssid := range w.cycle {
				log.Printf("wi-fi picker: %q visible=%t", ssid, slices.Contains(list, ssid))
			}
			w.setList(list)
			return
		}
		w.scanFailed(err)
		return
	}
	list, err := wifiList(false)
	if err == nil {
		w.setList(list)
		if list, err = wifiList(true); err == nil {
			w.refreshList(list)
			return
		}
		log.Print(err)
		return
	}
	w.scanFailed(err)
}

func (w *wifi) scanFailed(err error) {
	log.Printf("wi-fi picker: %v", err)
	w.mu.Lock()
	w.loading = false
	if w.picking() {
		w.showLocked()
	}
	w.mu.Unlock()
	w.fail()
}

func (w *wifi) switchNetwork(ssid string) (err error) {
	confirmed := false
	if w.vpnName != "" {
		if err := vpnDisconnectAll(); err != nil {
			return err
		}
		w.mu.Lock()
		w.vpnOwed = false
		w.mu.Unlock()
		defer func() { go w.restoreVPN(ssid, confirmed) }()
	}
	err = wifiJoin(ssid)
	confirmed = err == nil && C.wifi_requires_menu() != 0
	if confirmed {
		w.mu.Lock()
		if w.joining == ssid {
			w.joining = ""
		}
		w.mu.Unlock()
	}
	return err
}

func (w *wifi) restoreVPN(ssid string, confirmed bool) {
	deadline := time.Now().Add(wifiJoinFor)
	for {
		l, err := wifiCurrent()
		if err == nil && (l.ssid == ssid || confirmed && l.ssid == "") && l.router.IsValid() {
			break
		}
		if time.Now().After(deadline) {
			log.Printf("viscosity: %q has no link after %v, connecting anyway", ssid, wifiJoinFor)
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	time.Sleep(vpnAfter)
	for attempt := 1; attempt <= 2; attempt++ {
		if err := vpnConnect(w.vpnName); err != nil {
			log.Print(err)
		}
		for range 20 {
			time.Sleep(time.Second)
			vpns, err := vpnConnections()
			if err == nil && vpns[w.vpnName] == "Connected" {
				w.poll()
				return
			}
		}
		log.Printf("viscosity: %s not connected after attempt %d", w.vpnName, attempt)
	}
	w.poll()
}
