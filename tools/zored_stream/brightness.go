package main

import "sync"

const controllerMinBrightness = 10

type brightness struct {
	displayMu     sync.Mutex
	mu            sync.Mutex
	controller    bool
	ctl           int
	accel         accel
	bar           *bar
	adjustDisplay func(int) (int, error)
}

func (b *brightness) turn(direction int) (int, error) {
	b.mu.Lock()
	amount := b.accel.step(direction)
	if b.controller {
		b.ctl = max(controllerMinBrightness, min(100, b.ctl+amount))
		b.bar.show("ctl", float64(b.ctl))
		ctl := b.ctl
		b.mu.Unlock()
		return ctl, nil
	}
	b.mu.Unlock()

	b.displayMu.Lock()
	defer b.displayMu.Unlock()
	level, err := b.adjustDisplay(amount)
	if err != nil {
		return 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.controller {
		b.bar.show("mac", float64(level))
	}
	return b.ctl, nil
}

func (b *brightness) level() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ctl
}

func (b *brightness) hold() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.controller = true
	b.bar.show("ctl", float64(b.ctl))
	return b.ctl, nil
}

func (b *brightness) release() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.controller = false
	return b.ctl, nil
}
