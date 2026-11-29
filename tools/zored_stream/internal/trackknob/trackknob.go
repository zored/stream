package trackknob

import (
	"log"
	"sync"
	"time"
)

const Hold = 400 * time.Millisecond

// trackKnob: turn seeks, press + turn skips tracks, a click plays / pauses, a hold likes.
type Knob struct {
	mu      sync.Mutex
	pressed bool
	used    bool
	hold    *time.Timer
	Seek    func(direction int) error
	Skip    func(direction int) error
	Play    func() error
	Like    func() error
}

func (k *Knob) Down() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.pressed, k.used = true, false
	k.hold = time.AfterFunc(Hold, func() {
		k.mu.Lock()
		if !k.pressed || k.used {
			k.mu.Unlock()
			return
		}
		k.used = true
		k.mu.Unlock()
		if err := k.Like(); err != nil {
			log.Printf("track knob: like: %v", err)
		}
	})
	return nil
}

func (k *Knob) Up() error {
	k.mu.Lock()
	if k.hold != nil {
		k.hold.Stop()
	}
	used := k.used
	k.pressed = false
	k.mu.Unlock()
	if used {
		return nil
	}
	return k.Play()
}

func (k *Knob) Turn(direction int) error {
	k.mu.Lock()
	pressed := k.pressed
	if pressed {
		k.used = true
	}
	k.mu.Unlock()
	if pressed {
		return k.Skip(direction)
	}
	return k.Seek(direction)
}
