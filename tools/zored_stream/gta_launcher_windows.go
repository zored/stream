package main

import (
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const gtaPanelFor = 8 * time.Second

type gtaPanel struct {
	mu       sync.Mutex
	vars     *vars
	deadline time.Time
	timer    *time.Timer
	cells    map[string]*gtaCell
}

type gtaCell struct {
	mu             sync.Mutex
	pressed, armed bool
	gta            bool
	down, up, hold func() error
	command        func() error
}

func (p *gtaPanel) publish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.publishLocked()
}

func (p *gtaPanel) publishLocked() {
	value := "0"
	if time.Now().Before(p.deadline) {
		value = "1"
	}
	p.vars.set("gta_on", value)
}

func (p *gtaPanel) extendLocked() {
	p.deadline = time.Now().Add(gtaPanelFor)
	if p.timer == nil {
		p.timer = time.AfterFunc(gtaPanelFor, p.publish)
	} else {
		p.timer.Reset(gtaPanelFor)
	}
	p.publishLocked()
}

func (p *gtaPanel) extend() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.extendLocked()
}

func (p *gtaPanel) edge(tile, edge string) error {
	c := p.cells[tile]
	c.mu.Lock()
	defer c.mu.Unlock()
	switch edge {
	case "down":
		p.mu.Lock()
		c.gta = time.Now().Before(p.deadline)
		c.pressed, c.armed = true, true
		if c.gta {
			p.extendLocked()
		}
		p.mu.Unlock()
		if !c.gta && c.down != nil {
			return c.down()
		}
	case "hold":
		if c.pressed && c.gta {
			p.mu.Lock()
			p.extendLocked()
			p.mu.Unlock()
		} else if c.pressed && c.armed && c.hold != nil {
			c.armed = false
			return c.hold()
		}
	case "up":
		if !c.pressed {
			return nil
		}
		c.pressed = false
		if c.gta {
			p.extend()
			return c.command()
		}
		if c.armed && c.up != nil {
			return c.up()
		}
	}
	return nil
}

type gtaLauncher struct {
	path string
	mu   sync.Mutex
}

func (g *gtaLauncher) action(argument string) func() error {
	return func() error {
		if !g.mu.TryLock() {
			return errors.New("GTA6 Launcher is handling another action")
		}
		cmd := exec.Command(g.path, argument)
		if err := cmd.Start(); err != nil {
			g.mu.Unlock()
			return fmt.Errorf("start GTA6 Launcher %s: %w", argument, err)
		}
		go func() {
			defer g.mu.Unlock()
			if err := cmd.Wait(); err != nil {
				log.Printf("GTA6 Launcher %s: %v (see %s)", argument, err, filepath.Join(filepath.Dir(g.path), "launcher.log"))
			}
		}()
		return nil
	}
}
