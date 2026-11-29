package main

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	sleepArmAfter    = time.Second
	sleepCancelAfter = 3 * time.Second
	awakePollEvery   = 2 * time.Second
	awakeRereadEvery = 30 * time.Second
	lockSize         = 18.0
	lockCX           = 94 - lockSize/2
	lockCY           = 6 + lockSize/2
)

const touchEvery = 5 * time.Second

var touched = &activity{declare: declareUserActivity}

type activity struct {
	mu      sync.Mutex
	last    time.Time
	declare func() error
}

func (a *activity) touch() {
	a.mu.Lock()
	due := time.Since(a.last) >= touchEvery
	if due {
		a.last = time.Now()
	}
	a.mu.Unlock()
	if due {
		if err := a.declare(); err != nil {
			log.Print(err)
		}
	}
}

type powerBackend struct {
	active     func() (bool, error)
	start      func() error
	end        func() error
	asserted   func() (bool, error)
	activity   func() error
	sleep      func() error
	screensOff func() (bool, error)
	locked     func() (bool, error)
}

type power struct {
	mu     sync.Mutex
	frame  frame
	vars   *vars
	active bool
	readAt time.Time
	downAt time.Time
	timers []*time.Timer
	os     powerBackend
}

func (p *power) awake() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

func (p *power) publish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.publishLocked()
}

func (p *power) publishLocked() {
	held := time.Since(p.downAt)
	dark, err := p.os.screensOff()
	if err != nil {
		log.Print(err)
	}
	dark = dark && !p.active
	lock, err := p.os.locked()
	if err != nil {
		log.Print(err)
	}
	p.vars.set("screen_off", map[bool]string{true: "1", false: "0"}[dark])
	state := "on"
	switch {
	case !p.downAt.IsZero() && held >= sleepArmAfter && held < sleepCancelAfter:
		state = "arm"
	case dark:
		state = "sleep"
	case !p.active:
		state = "off"
	}
	lock = lock && (state == "on" || state == "off")
	p.vars.set("power_svg", p.frame.render(fmt.Sprint(state, lock), func() string { return powerSVG(state, lock) }))
}

func (p *power) poll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.os.asserted != nil {
		asserted, err := p.os.asserted()
		if err != nil {
			log.Print(err)
			return
		}
		fresh := !p.readAt.IsZero() && asserted == p.active && (!asserted || time.Since(p.readAt) < awakeRereadEvery)
		if fresh {
			return
		}
	}
	active, err := p.os.active()
	if err != nil {
		log.Print(err)
	} else {
		p.active, p.readAt = active, time.Now()
	}
	p.publishLocked()
}

func (p *power) down() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopTimers()
	p.downAt = time.Now()
	p.timers = []*time.Timer{
		time.AfterFunc(sleepArmAfter, p.publish),
		time.AfterFunc(sleepCancelAfter, p.publish),
	}
	return nil
}

func (p *power) up() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.downAt.IsZero() {
		return errors.New("release without press")
	}
	held := time.Since(p.downAt)
	p.downAt = time.Time{}
	p.stopTimers()
	defer p.publishLocked()
	switch {
	case held < sleepArmAfter:
		return p.toggleLocked()
	case held < sleepCancelAfter:
		active, err := p.os.active()
		if err != nil {
			return err
		}
		p.active, p.readAt = active, time.Now()
		if err := p.end(); err != nil {
			return err
		}
		p.publishLocked()
		return p.os.sleep()
	}
	return nil
}

// toggleLocked asks Amphetamine first: "start new session" over a running one ends it and starts again, and every end can sleep a lid-closed Mac.
func (p *power) toggleLocked() error {
	active, err := p.os.active()
	if err != nil {
		return err
	}
	p.active, p.readAt = active, time.Now()
	if !active {
		if err := p.os.start(); err != nil {
			return err
		}
		p.active = true
		return nil
	}
	if err := p.end(); err != nil {
		return err
	}
	return p.os.activity()
}

func (p *power) end() error {
	if !p.active {
		return nil
	}
	if err := p.os.end(); err != nil {
		return err
	}
	p.active = false
	return nil
}

func (p *power) stopTimers() {
	for _, t := range p.timers {
		t.Stop()
	}
	p.timers = nil
}

func powerSVG(state string, lock bool) string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`)
	if lock {
		b.WriteString(iconAt("lock-fill", gray, lockCX, lockCY, lockSize))
	}
	switch state {
	case "sleep":
		b.WriteString(iconAt("moon", "#fff", 50, 50, iconSize))
	case "arm":
		b.WriteString(iconAt("moon-fill", "#fff", 50, iconCY, iconSize))
	case "on":
		b.WriteString(iconAt("sun-fill", "#fff", 50, iconCY, iconSize))
	default:
		b.WriteString(iconAt("sun", "#fff", 50, iconCY, iconSize))
	}
	b.WriteString(`</svg>`)
	return dataURI(b.String())
}
