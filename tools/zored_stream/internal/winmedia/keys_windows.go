//go:build windows && (amd64 || arm64)

package winmedia

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	sendInput        = user32.NewProc("SendInput")
	getAsyncKeyState = user32.NewProc("GetAsyncKeyState")
)

type keyboardInput struct {
	virtualKey uint16
	scanCode   uint16
	flags      uint32
	time       uint32
	_          uint32
	extraInfo  uintptr
}

type mouseInput struct {
	dx, dy, wheel int32
	flags, time   uint32
	extraInfo     uintptr
}

type input struct {
	kind uint32
	_    uint32
	data [4]uintptr
}

func VirtualKey(key int) (uint16, error) {
	keys := map[int]uint16{0: 0xaf, 1: 0xae, 7: 0xad, 16: 0xb3, 17: 0xb0, 18: 0xb1}
	value, ok := keys[key]
	if !ok {
		return 0, fmt.Errorf("unknown media key %d", key)
	}
	return value, nil
}

func Post(key int) error {
	vk, err := VirtualKey(key)
	if err != nil {
		return err
	}
	return tapKey(vk)
}

func UnlockForeground() error {
	const alt = 0x12
	for _, modifier := range []uintptr{0x10, 0x11, alt, 0x5b, 0x5c} {
		state, _, _ := getAsyncKeyState.Call(modifier)
		if state&0x8000 != 0 {
			return nil
		}
	}
	return tapKey(alt)
}

func tapKey(vk uint16) error {
	return sendInputs([]input{keyInput(vk, true), keyInput(vk, false)})
}

func keyInput(vk uint16, down bool) input {
	in := input{kind: 1}
	key := keyboardInput{virtualKey: vk}
	if !down {
		key.flags = 2
	}
	*(*keyboardInput)(unsafe.Pointer(&in.data[0])) = key
	return in
}

func SetKey(vk uint16, down bool) error {
	return sendInputs([]input{keyInput(vk, down)})
}

func TapTab(reverse bool) error {
	const tab, shift = 0x09, 0x10
	if !reverse {
		return tapKey(tab)
	}
	state, _, _ := getAsyncKeyState.Call(shift)
	if state&0x8000 != 0 {
		return tapKey(tab)
	}
	if err := sendInputs([]input{keyInput(shift, true), keyInput(tab, true), keyInput(tab, false), keyInput(shift, false)}); err != nil {
		return errors.Join(err, sendInputs([]input{keyInput(tab, false), keyInput(shift, false)}))
	}
	return nil
}

func ScrollWheel(vertical, horizontal int) error {
	const wheel, horizontalWheel, delta = 0x0800, 0x1000, 120
	var events []input
	for _, axis := range []struct {
		lines int
		flag  uint32
	}{{vertical, wheel}, {horizontal, horizontalWheel}} {
		if axis.lines == 0 {
			continue
		}
		var in input
		*(*mouseInput)(unsafe.Pointer(&in.data[0])) = mouseInput{wheel: int32(axis.lines * delta), flags: axis.flag}
		events = append(events, in)
	}
	if len(events) == 0 {
		return nil
	}
	return sendInputs(events)
}

func sendInputs(inputs []input) error {
	n, _, callErr := sendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if n != uintptr(len(inputs)) {
		return fmt.Errorf("SendInput sent %d of %d events: %v", n, len(inputs), callErr)
	}
	return nil
}
