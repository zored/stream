package main

import (
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
	"golang.org/x/sys/windows"
)

var (
	switchUser32        = windows.NewLazySystemDLL("user32.dll")
	switchEnumWindows   = switchUser32.NewProc("EnumWindows")
	switchWindowVisible = switchUser32.NewProc("IsWindowVisible")
	switchWindowOwner   = switchUser32.NewProc("GetWindow")
	switchWindowStyle   = switchUser32.NewProc("GetWindowLongW")
	switchWindowPID     = switchUser32.NewProc("GetWindowThreadProcessId")
	switchWindowText    = switchUser32.NewProc("GetWindowTextW")
	switchWindowTextLen = switchUser32.NewProc("GetWindowTextLengthW")
	switchGetShell      = switchUser32.NewProc("GetShellWindow")
	switchGetForeground = switchUser32.NewProc("GetForegroundWindow")
	switchSetForeground = switchUser32.NewProc("SetForegroundWindow")
	switchIsIconic      = switchUser32.NewProc("IsIconic")
	switchShowWindow    = switchUser32.NewProc("ShowWindowAsync")
	switchPostMessage   = switchUser32.NewProc("PostMessageW")
)

type windowsSwitcher struct {
	mu    sync.RWMutex
	paths map[int]string
	icons map[string]image.Image
}

func (w *switcher) initPlatform() {
	backend := &windowsSwitcher{icons: make(map[string]image.Image)}
	w.list, w.windows, w.raise = backend.apps, switchWindows, switchRaise
	w.closeWin, w.quit = switchClose, switchQuit
	w.render, w.listPNG, w.bigPNG, w.idlePNG = backend.strip, switchListPNG, backend.big, backend.recent
	w.frontPid = func() int { return switchPID(switchForeground()) }
}

func switchForeground() uintptr {
	hwnd, _, _ := switchGetForeground.Call()
	return hwnd
}

func switchPID(hwnd uintptr) int {
	var pid uint32
	switchWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return int(pid)
}

var switchEnumCallback = windows.NewCallback(func(hwnd uintptr, result *[]uintptr) uintptr {
	const (
		gwOwner        = 4
		wsExToolWindow = 0x80
		wsExAppWindow  = 0x40000
		dwmwaCloaked   = 14
	)
	visible, _, _ := switchWindowVisible.Call(hwnd)
	if visible == 0 {
		return 1
	}
	if shell, _, _ := switchGetShell.Call(); hwnd == shell {
		return 1
	}
	const gwlExStyle int32 = -20
	styleIndex := gwlExStyle
	style, _, _ := switchWindowStyle.Call(hwnd, uintptr(styleIndex))
	owner, _, _ := switchWindowOwner.Call(hwnd, gwOwner)
	if style&wsExAppWindow == 0 && (owner != 0 || style&wsExToolWindow != 0) {
		return 1
	}
	var cloaked uint32
	_ = windows.DwmGetWindowAttribute(windows.HWND(hwnd), dwmwaCloaked, unsafe.Pointer(&cloaked), uint32(unsafe.Sizeof(cloaked)))
	if cloaked == 0 && switchPID(hwnd) != 0 {
		*result = append(*result, hwnd)
	}
	return 1
})

func switchHandles(pid int) ([]uintptr, error) {
	var handles []uintptr
	ok, _, err := switchEnumWindows.Call(switchEnumCallback, uintptr(unsafe.Pointer(&handles)))
	if ok == 0 {
		return nil, fmt.Errorf("EnumWindows: %w", err)
	}
	if pid != 0 {
		handles = slices.DeleteFunc(handles, func(hwnd uintptr) bool { return switchPID(hwnd) != pid })
	}
	return handles, nil
}

func switchTitle(hwnd uintptr) string {
	length, _, _ := switchWindowTextLen.Call(hwnd)
	if length == 0 {
		return ""
	}
	text := make([]uint16, length+1)
	switchWindowText.Call(hwnd, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
	return windows.UTF16ToString(text)
}

func switchProcessPath(pid int) string {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(proc)
	path := make([]uint16, 32768)
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(proc, 0, &path[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(path[:size])
}

func (s *windowsSwitcher) apps() ([]switchApp, error) {
	handles, err := switchHandles(0)
	if err != nil {
		return nil, err
	}
	var apps []switchApp
	paths := make(map[int]string)
	front := switchPID(switchForeground())
	for _, hwnd := range handles {
		pid := switchPID(hwnd)
		if _, seen := paths[pid]; pid == 0 || seen {
			continue
		}
		path := switchProcessPath(pid)
		name := switchTitle(hwnd)
		if path != "" {
			name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		if name == "" {
			name = fmt.Sprintf("pid %d", pid)
		}
		paths[pid] = path
		app := switchApp{pid: pid, name: name}
		if pid == front {
			apps = slices.Insert(apps, 0, app)
		} else {
			apps = append(apps, app)
		}
	}
	s.mu.Lock()
	s.paths = paths
	s.mu.Unlock()
	return apps, nil
}

func switchWindows(pid int) ([]switchWindow, error) {
	handles, err := switchHandles(pid)
	if err != nil {
		return nil, err
	}
	entries := make([]switchWindow, len(handles))
	for i, hwnd := range handles {
		entries[i] = switchWindow{title: switchTitle(hwnd), target: int(hwnd)}
	}
	return entries, nil
}

func switchRaise(pid, target int) error {
	var hwnd uintptr
	if target == -1 {
		handles, err := switchHandles(pid)
		if err != nil {
			return err
		}
		if len(handles) == 0 {
			return fmt.Errorf("pid %d has no available windows", pid)
		}
		hwnd = handles[0]
	} else {
		hwnd = uintptr(target)
	}
	if switchPID(hwnd) != pid {
		return fmt.Errorf("window %#x no longer belongs to pid %d", hwnd, pid)
	}
	if switchForeground() == hwnd {
		return nil
	}
	if minimized, _, _ := switchIsIconic.Call(hwnd); minimized != 0 {
		if ok, _, err := switchShowWindow.Call(hwnd, windows.SW_RESTORE); ok == 0 {
			return fmt.Errorf("restore window %#x: %w", hwnd, err)
		}
	}
	if ok, _, _ := switchSetForeground.Call(hwnd); ok != 0 {
		return nil
	}
	if err := winmedia.UnlockForeground(); err != nil {
		return err
	}
	if ok, _, _ := switchSetForeground.Call(hwnd); ok == 0 && switchForeground() != hwnd {
		return fmt.Errorf("Windows denied foreground activation for window %#x", hwnd)
	}
	return nil
}

func switchRequestClose(hwnd uintptr, pid int) error {
	const wmClose = 0x0010
	if switchPID(hwnd) != pid {
		return fmt.Errorf("window %#x no longer belongs to pid %d", hwnd, pid)
	}
	if ok, _, err := switchPostMessage.Call(hwnd, wmClose, 0, 0); ok == 0 {
		return fmt.Errorf("post WM_CLOSE to window %#x: %w", hwnd, err)
	}
	return nil
}

func switchClose(pid, target int) error {
	hwnd := uintptr(target)
	if err := switchRequestClose(hwnd, pid); err != nil {
		return err
	}
	deadline := time.Now().Add(150 * time.Millisecond)
	for time.Now().Before(deadline) && switchPID(hwnd) == pid {
		if visible, _, _ := switchWindowVisible.Call(hwnd); visible == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func switchQuit(pid int) error {
	handles, err := switchHandles(pid)
	if err != nil {
		return err
	}
	for _, hwnd := range handles {
		err = errors.Join(err, switchRequestClose(hwnd, pid))
	}
	return err
}
