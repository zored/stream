//go:build windows

package main

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

type windowsDialActions struct {
	dialMedia
}

var _ IDialActions = windowsDialActions{}

func (windowsDialActions) input(language string) error {
	inputSwitchMu.Lock()
	defer inputSwitchMu.Unlock()
	window, focus, thread, err := inputForeground()
	if err != nil {
		return err
	}
	const (
		primaryLanguageMask = 0x03ff
		english             = 0x09
		russian             = 0x19
		inputLanguageChange = 0x0050
	)
	primary := uintptr(english)
	if language == "ru" {
		primary = russian
	}
	count, _, err := inputListLayouts.Call(0, 0)
	if count == 0 {
		return fmt.Errorf("get active keyboard layouts: %w", err)
	}
	layouts := make([]uintptr, count)
	count, _, err = inputListLayouts.Call(count, uintptr(unsafe.Pointer(&layouts[0])))
	if count == 0 {
		return fmt.Errorf("read active keyboard layouts: %w", err)
	}
	for _, layout := range layouts[:count] {
		if layout&primaryLanguageMask != primary {
			continue
		}
		if front, _, _ := inputForegroundWindow.Call(); front != window {
			return errors.New("keyboard layout: foreground window changed")
		}
		if current, _, _ := inputGetLayout.Call(thread); current == layout {
			return nil
		}
		ok, _, err := inputPostMessage.Call(focus, inputLanguageChange, 0, layout)
		if ok == 0 {
			return fmt.Errorf("request %s layout: %w", language, err)
		}
		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			if current, _, _ := inputGetLayout.Call(thread); current == layout {
				return nil
			}
			time.Sleep(15 * time.Millisecond)
		}
		return fmt.Errorf("focused window did not apply the requested %s layout", language)
	}
	return fmt.Errorf("no enabled Windows keyboard layout for %s", language)
}
