package main

import (
	"errors"
	"testing"
)

func TestWindowsBrightnessControllerWorksWithoutDDC(t *testing.T) {
	b := newWindowsBrightness(newBar(nil, "", 0), 5)
	var displaySteps []int
	unavailable := errors.New("monitor unavailable")
	b.adjustDisplay = func(amount int) (int, error) {
		displaySteps = append(displaySteps, amount)
		return 0, unavailable
	}
	if _, err := b.turn(-1); !errors.Is(err, unavailable) {
		t.Fatalf("display turn error = %v, want %v", err, unavailable)
	}
	if level, err := b.hold(); err != nil || level != 10 {
		t.Fatalf("hold = (%d, %v), want (10, nil)", level, err)
	}
	if level, err := b.turn(-1); err != nil || level != 10 {
		t.Fatalf("held downward turn = (%d, %v), want (10, nil)", level, err)
	}
	if level, err := b.turn(1); err != nil || level != 11 {
		t.Fatalf("held upward turn = (%d, %v), want (11, nil)", level, err)
	}
	if level, err := b.release(); err != nil || level != 11 {
		t.Fatalf("release = (%d, %v), want (11, nil)", level, err)
	}
	if len(displaySteps) != 1 || displaySteps[0] != -1 {
		t.Fatalf("display steps = %v, want [-1]", displaySteps)
	}
}
