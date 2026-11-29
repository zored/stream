package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsPower struct {
	path string
}

func newWindowsPower(path string, v *vars) (*power, error) {
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(filepath.Dir(exe), "caffeine-1.98", "caffeine64.exe")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := &windowsPower{path: path}
	watchWindowsDisplay()
	return &power{vars: v, os: powerBackend{
		active: p.active, start: p.start, end: p.end,
		activity: declareUserActivity, sleep: sleepSystem, screensOff: displaysAsleep, locked: screenLocked,
	}}, nil
}

func (p *power) toggle() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishLocked()
	return p.toggleLocked()
}

func (p *windowsPower) active() (bool, error) {
	process, err := p.process()
	if err != nil {
		return false, fmt.Errorf("find Caffeine: %w", err)
	}
	if process == 0 {
		return false, nil
	}
	windows.CloseHandle(process)
	return true, nil
}

func (p *windowsPower) start() error {
	cmd := exec.Command(p.path, "-allowss")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Caffeine: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return fmt.Errorf("Caffeine exited during startup (check for another instance): %v", err)
	case <-time.After(250 * time.Millisecond):
		return nil
	}
}

func (p *windowsPower) end() error {
	process, err := p.process()
	if err != nil {
		return fmt.Errorf("find Caffeine: %w", err)
	}
	if process == 0 {
		return nil
	}
	defer windows.CloseHandle(process)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, p.path, "-appexit").Run(); err != nil {
		return fmt.Errorf("stop Caffeine: %w", err)
	}
	status, err := windows.WaitForSingleObject(process, 1000)
	if err != nil {
		return fmt.Errorf("wait for Caffeine to stop: %w", err)
	}
	if status != windows.WAIT_OBJECT_0 {
		return errors.New("Caffeine did not stop within 1 second")
	}
	return nil
}

func (p *windowsPower) process() (windows.Handle, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	name := filepath.Base(p.path)
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			continue
		}
		process, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, entry.ProcessID)
		if errors.Is(openErr, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if openErr != nil {
			return 0, openErr
		}
		var path [windows.MAX_LONG_PATH]uint16
		size := uint32(len(path))
		queryErr := windows.QueryFullProcessImageName(process, 0, &path[0], &size)
		if queryErr == nil && strings.EqualFold(windows.UTF16ToString(path[:size]), p.path) {
			var status uint32
			status, queryErr = windows.WaitForSingleObject(process, 0)
			if queryErr == nil && status == uint32(windows.WAIT_TIMEOUT) {
				return process, nil
			}
		}
		windows.CloseHandle(process)
		if queryErr != nil {
			return 0, queryErr
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return 0, nil
	}
	return 0, err
}

var (
	powerProfDLL          = windows.NewLazySystemDLL("powrprof.dll")
	suspendState          = powerProfDLL.NewProc("SetSuspendState")
	registerPowerSetting  = powerProfDLL.NewProc("PowerSettingRegisterNotification")
	adjustPowerPrivileges = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")
	executionState        = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	querySession          = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
)

func sleepSystem() (err error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Errorf("open token for sleep: %w", err)
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeShutdownPrivilege")
	if err != nil {
		return err
	}
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, name, &luid); err != nil {
		return fmt.Errorf("look up sleep privilege: %w", err)
	}
	request := windows.Tokenprivileges{PrivilegeCount: 1}
	request.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	var previous windows.Tokenprivileges
	var size uint32
	ok, _, callErr := adjustPowerPrivileges.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&request)),
		unsafe.Sizeof(previous), uintptr(unsafe.Pointer(&previous)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || callErr != windows.ERROR_SUCCESS {
		return fmt.Errorf("enable sleep privilege: %w", callErr)
	}
	defer func() {
		if restoreErr := windows.AdjustTokenPrivileges(token, false, &previous, 0, nil, nil); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore sleep privilege: %w", restoreErr))
		}
	}()
	ok, _, callErr = suspendState.Call(0, 0, 0)
	if byte(ok) == 0 {
		return fmt.Errorf("SetSuspendState: %w", callErr)
	}
	return nil
}

func declareUserActivity() error {
	const displayRequired = 0x00000002
	result, _, _ := executionState.Call(displayRequired)
	if result == 0 {
		return errors.New("SetThreadExecutionState failed")
	}
	return nil
}

var (
	windowsDisplayOnce sync.Once
	windowsDisplayOff  atomic.Bool
	sessionDisplayGUID = windows.GUID{Data1: 0x2b84c20e, Data2: 0xad23, Data3: 0x4ddf, Data4: [8]byte{0x93, 0xdb, 0x05, 0xff, 0xbd, 0x7e, 0xfc, 0xa5}}
)

type displayPowerSetting struct {
	setting windows.GUID
	size    uint32
	state   uint32
}

func watchWindowsDisplay() {
	const (
		deviceNotifyCallback = 2
		powerSettingChange   = 0x8013
	)
	windowsDisplayOnce.Do(func() {
		subscription := struct {
			callback uintptr
			context  uintptr
		}{callback: windows.NewCallback(func(_ uintptr, event uintptr, setting *displayPowerSetting) uintptr {
			if event == powerSettingChange && setting != nil && setting.setting == sessionDisplayGUID && setting.size == 4 {
				windowsDisplayOff.Store(setting.state == 0)
			}
			return 0
		})}
		var registration windows.Handle
		result, _, _ := registerPowerSetting.Call(uintptr(unsafe.Pointer(&sessionDisplayGUID)), deviceNotifyCallback,
			uintptr(unsafe.Pointer(&subscription)), uintptr(unsafe.Pointer(&registration)))
		if result != 0 {
			log.Printf("PowerSettingRegisterNotification: %v", windows.Errno(result))
		}
	})
}

func displaysAsleep() (bool, error) {
	return windowsDisplayOff.Load(), nil
}

func screenLocked() (bool, error) {
	const (
		wtsCurrentSession = 0xffffffff
		wtsSessionInfoEx  = 25
	)
	// WTSINFOEXW has an 8-byte-aligned union. Only its first three fields are needed.
	type sessionInfo struct {
		level uint32
		_     uint32
		id    uint32
		state uint32
		flags int32
	}
	var info *sessionInfo
	var size uint32
	result, _, err := querySession.Call(0, wtsCurrentSession, wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)))
	if result == 0 {
		return false, fmt.Errorf("WTSQuerySessionInformationW: %w", err)
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	if info == nil || uintptr(size) < unsafe.Sizeof(*info) || info.level != 1 {
		return false, errors.New("WTSQuerySessionInformationW: invalid session information")
	}
	switch info.flags {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, fmt.Errorf("WTSQuerySessionInformationW: unknown lock state %d", info.flags)
	}
}
