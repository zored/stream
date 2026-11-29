package main

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	inputUser32           = windows.NewLazySystemDLL("user32.dll")
	inputKernel32         = windows.NewLazySystemDLL("kernel32.dll")
	inputForegroundWindow = inputUser32.NewProc("GetForegroundWindow")
	inputWindowThread     = inputUser32.NewProc("GetWindowThreadProcessId")
	inputGUIThread        = inputUser32.NewProc("GetGUIThreadInfo")
	inputGetLayout        = inputUser32.NewProc("GetKeyboardLayout")
	inputListLayouts      = inputUser32.NewProc("GetKeyboardLayoutList")
	inputPostMessage      = inputUser32.NewProc("PostMessageW")
	inputLocaleInfo       = inputKernel32.NewProc("GetLocaleInfoW")
	inputSwitchMu         sync.Mutex
)

type inputGUIThreadInfo struct {
	size, flags                                        uint32
	active, focus, capture, menuOwner, moveSize, caret uintptr
	caretRect                                          [4]int32
}

func inputForeground() (window, focus, thread uintptr, err error) {
	window, _, _ = inputForegroundWindow.Call()
	if window == 0 {
		return 0, 0, 0, errors.New("keyboard layout: no foreground window")
	}
	thread, _, err = inputWindowThread.Call(window, 0)
	if thread == 0 {
		return 0, 0, 0, fmt.Errorf("keyboard layout GetWindowThreadProcessId: %w", err)
	}
	info := inputGUIThreadInfo{}
	info.size = uint32(unsafe.Sizeof(info))
	result, _, err := inputGUIThread.Call(thread, uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return 0, 0, 0, fmt.Errorf("keyboard layout GetGUIThreadInfo: %w", err)
	}
	focus = window
	if info.focus != 0 && info.focus != window {
		focus = info.focus
		thread, _, err = inputWindowThread.Call(focus, 0)
		if thread == 0 {
			return 0, 0, 0, fmt.Errorf("keyboard layout focused thread: %w", err)
		}
	}
	return window, focus, thread, nil
}

func inputCurrent() (string, error) {
	_, _, thread, err := inputForeground()
	if err != nil {
		return "", err
	}
	layout, _, _ := inputGetLayout.Call(thread)
	if layout == 0 {
		return "", errors.New("keyboard layout: foreground thread has no layout")
	}
	const iso639LanguageName = 0x59
	var buf [16]uint16
	result, _, callErr := inputLocaleInfo.Call(layout&0xffff, iso639LanguageName,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if result == 0 {
		return "", fmt.Errorf("keyboard layout GetLocaleInfoW: %w", callErr)
	}
	return windows.UTF16ToString(buf[:]), nil
}

func inputNext() error {
	inputSwitchMu.Lock()
	defer inputSwitchMu.Unlock()
	window, target, thread, err := inputForeground()
	if err != nil {
		return err
	}
	current, _, _ := inputGetLayout.Call(thread)
	count, _, _ := inputListLayouts.Call(0, 0)
	if current == 0 || count == 0 {
		return errors.New("keyboard layout: no active layout list")
	}
	layouts := make([]uintptr, count)
	count, _, _ = inputListLayouts.Call(count, uintptr(unsafe.Pointer(&layouts[0])))
	if count == 0 {
		return errors.New("keyboard layout: GetKeyboardLayoutList returned no layouts")
	}
	layouts = layouts[:count]
	if len(layouts) == 1 && layouts[0] == current {
		return nil
	}
	next := layouts[0]
	for i, layout := range layouts {
		if layout == current {
			next = layouts[(i+1)%len(layouts)]
			break
		}
	}
	if front, _, _ := inputForegroundWindow.Call(); front != window {
		return errors.New("keyboard layout: foreground window changed")
	}
	const inputLanguageChangeRequest = 0x0050
	result, _, callErr := inputPostMessage.Call(target, inputLanguageChangeRequest, 0, next)
	if result == 0 {
		return fmt.Errorf("keyboard layout PostMessageW: %w", callErr)
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if observed, _, _ := inputGetLayout.Call(thread); observed == next {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return errors.New("keyboard layout: focused window did not apply the requested layout")
}

func inputWatch(changed func()) {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	var last, lastError string
	var published time.Time
	for {
		lang, err := inputCurrent()
		if err != nil {
			if err.Error() != lastError {
				log.Print(err)
				lastError = err.Error()
			}
		} else {
			lastError = ""
			if lang != last || time.Since(published) >= time.Second {
				last, published = lang, time.Now()
				changed()
			}
		}
		<-ticker.C
	}
}
