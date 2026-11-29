package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
	"golang.org/x/sys/windows"
)

type orcaRuntime struct {
	endpoint string
	token    string
	pid      uint32
}

type orcaRPCError struct {
	Code    string
	Message string
}

func (e orcaRPCError) Error() string {
	return e.Code + ": " + e.Message
}

func loadOrcaRuntime() (orcaRuntime, error) {
	profile := os.Getenv("ORCA_USER_DATA_PATH")
	if profile == "" {
		appData := os.Getenv("APPDATA")
		if appData == "" {
			return orcaRuntime{}, errors.New("APPDATA is unavailable")
		}
		profile = filepath.Join(appData, "orca")
	}
	data, err := os.ReadFile(filepath.Join(profile, "orca-runtime.json"))
	if err != nil {
		return orcaRuntime{}, fmt.Errorf("read Orca runtime metadata: %w", err)
	}
	var meta struct {
		AuthToken  string
		PID        uint32
		Transports []struct{ Kind, Endpoint string }
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return orcaRuntime{}, fmt.Errorf("decode Orca runtime metadata: %w", err)
	}
	for _, transport := range meta.Transports {
		if transport.Kind == "named-pipe" && strings.HasPrefix(transport.Endpoint, `\\.\pipe\`) && meta.AuthToken != "" && meta.PID != 0 {
			return orcaRuntime{endpoint: transport.Endpoint, token: meta.AuthToken, pid: meta.PID}, nil
		}
	}
	return orcaRuntime{}, errors.New("Orca runtime metadata has no local named pipe")
}

func (r orcaRuntime) call(method string, params, result any) error {
	endpoint, err := windows.UTF16PtrFromString(r.endpoint)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(endpoint, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return fmt.Errorf("connect to Orca: %w", err)
	}
	pipe := os.NewFile(uintptr(handle), "Orca runtime pipe")
	defer pipe.Close()
	if err := pipe.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	request := struct {
		ID        string `json:"id"`
		AuthToken string `json:"authToken"`
		Method    string `json:"method"`
		Params    any    `json:"params"`
	}{"stream-controller", r.token, method, params}
	if err := json.NewEncoder(pipe).Encode(request); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	var response struct {
		ID     string
		OK     bool
		Result json.RawMessage
		Error  orcaRPCError
	}
	if err := json.NewDecoder(io.LimitReader(pipe, 16<<20)).Decode(&response); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	if response.ID != request.ID {
		return fmt.Errorf("%s: unexpected Orca reply ID", method)
	}
	if !response.OK {
		return fmt.Errorf("%s: %w", method, response.Error)
	}
	return json.Unmarshal(response.Result, result)
}

type orcaTabSnapshot struct {
	Worktree    string
	ActiveTabID string
	Tabs        []struct{ ID, Title, SessionID string }
}

func (s orcaTabSnapshot) activeChat() string {
	for _, tab := range s.Tabs {
		if tab.ID == s.ActiveTabID {
			return tab.SessionID
		}
	}
	return ""
}

func (s orcaTabSnapshot) chatTab(session string) string {
	for _, tab := range s.Tabs {
		if tab.SessionID == session {
			return tab.ID
		}
	}
	return ""
}

func orcaWorkspaceSelector(worktree string) string {
	if strings.HasPrefix(worktree, "folder:") {
		return worktree
	}
	return "id:" + worktree
}

var (
	orcaUser32        = windows.NewLazySystemDLL("user32.dll")
	orcaIsIconic      = orcaUser32.NewProc("IsIconic")
	orcaShowWindow    = orcaUser32.NewProc("ShowWindowAsync")
	orcaGetForeground = orcaUser32.NewProc("GetForegroundWindow")
	orcaSetForeground = orcaUser32.NewProc("SetForegroundWindow")
	orcaWindowPID     = orcaUser32.NewProc("GetWindowThreadProcessId")
	orcaEnumWindows   = orcaUser32.NewProc("EnumWindows")
	orcaWindowVisible = orcaUser32.NewProc("IsWindowVisible")
	orcaWindowOwner   = orcaUser32.NewProc("GetWindow")
	orcaClassName     = orcaUser32.NewProc("GetClassNameW")
)

func orcaPID(hwnd uintptr) uint32 {
	var pid uint32
	orcaWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func (r orcaRuntime) foregroundWindow() uintptr {
	hwnd, _, _ := orcaGetForeground.Call()
	if orcaPID(hwnd) == r.pid {
		return hwnd
	}
	return 0
}

var orcaFindWindow = syscall.NewCallback(func(hwnd uintptr, search *orcaWindowSearch) uintptr {
	if orcaPID(hwnd) != search.pid {
		return 1
	}
	visible, _, _ := orcaWindowVisible.Call(hwnd)
	owner, _, _ := orcaWindowOwner.Call(hwnd, 4)
	if visible == 0 || owner != 0 {
		return 1
	}
	var class [64]uint16
	orcaClassName.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if windows.UTF16ToString(class[:]) != "Chrome_WidgetWin_1" {
		return 1
	}
	search.hwnd = hwnd
	return 0
})

type orcaWindowSearch struct {
	pid  uint32
	hwnd uintptr
}

func (r orcaRuntime) foreground() error {
	if r.foregroundWindow() != 0 {
		return nil
	}
	search := orcaWindowSearch{pid: r.pid}
	orcaEnumWindows.Call(orcaFindWindow, uintptr(unsafe.Pointer(&search)))
	if search.hwnd == 0 {
		return errors.New("Orca desktop window is unavailable")
	}
	if iconic, _, _ := orcaIsIconic.Call(search.hwnd); iconic != 0 {
		if restored, _, err := orcaShowWindow.Call(search.hwnd, windows.SW_RESTORE); restored == 0 {
			return fmt.Errorf("restore Orca window: %v", err)
		}
	}
	if err := winmedia.UnlockForeground(); err != nil {
		return err
	}
	if focused, _, _ := orcaSetForeground.Call(search.hwnd); focused == 0 && r.foregroundWindow() == 0 {
		return errors.New("Windows denied Orca foreground activation")
	}
	return nil
}
