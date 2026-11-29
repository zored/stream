package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                 = windows.NewLazySystemDLL("ole32.dll")
	coInitialize          = ole32.NewProc("CoInitializeEx")
	coUninitialize        = ole32.NewProc("CoUninitialize")
	coCreate              = ole32.NewProc("CoCreateInstance")
	clsidDeviceEnumerator = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidDeviceEnumerator   = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidEndpointVolume     = windows.GUID{Data1: 0x5cdf2c82, Data2: 0x841e, Data3: 0x4546, Data4: [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
)

type comObject struct{ vtable *[32]uintptr }

//go:uintptrescapes
func comCall(object *comObject, method int, args ...uintptr) error {
	if object == nil {
		return fmt.Errorf("COM method %d: missing interface", method)
	}
	function := object.vtable[method]
	result, _, _ := syscall.SyscallN(function, append([]uintptr{uintptr(unsafe.Pointer(object))}, args...)...)
	if int32(result) < 0 {
		return fmt.Errorf("COM method %d: HRESULT %#x", method, uint32(result))
	}
	return nil
}

func withEndpoint(fn func(*comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitialize.Call(0, 0)
	if int32(hr) < 0 {
		return fmt.Errorf("CoInitializeEx: HRESULT %#x", uint32(hr))
	}
	defer coUninitialize.Call()
	var enumerator, device, endpoint *comObject
	hr, _, _ = coCreate.Call(uintptr(unsafe.Pointer(&clsidDeviceEnumerator)), 0, 23, uintptr(unsafe.Pointer(&iidDeviceEnumerator)), uintptr(unsafe.Pointer(&enumerator)))
	if int32(hr) < 0 {
		return fmt.Errorf("create audio enumerator: HRESULT %#x", uint32(hr))
	}
	if enumerator == nil {
		return fmt.Errorf("create audio enumerator: missing interface")
	}
	defer comCall(enumerator, 2)
	if err := comCall(enumerator, 4, 0, 1, uintptr(unsafe.Pointer(&device))); err != nil {
		return err
	}
	if device == nil {
		return fmt.Errorf("get default audio device: missing interface")
	}
	defer comCall(device, 2)
	if err := comCall(device, 3, uintptr(unsafe.Pointer(&iidEndpointVolume)), 23, 0, uintptr(unsafe.Pointer(&endpoint))); err != nil {
		return err
	}
	if endpoint == nil {
		return fmt.Errorf("activate audio endpoint volume: missing interface")
	}
	defer comCall(endpoint, 2)
	return fn(endpoint)
}

func readAudio() (int, bool, error) {
	var scalar float32
	var muted int32
	err := withEndpoint(func(endpoint *comObject) error {
		if err := comCall(endpoint, 9, uintptr(unsafe.Pointer(&scalar))); err != nil {
			return err
		}
		return comCall(endpoint, 15, uintptr(unsafe.Pointer(&muted)))
	})
	return int(math.Round(float64(scalar) * 100)), muted != 0, err
}

func writeVolume(value int) error {
	return withEndpoint(func(endpoint *comObject) error {
		return comCall(endpoint, 7, uintptr(math.Float32bits(float32(value)/100)), 0)
	})
}

func writeMute(muted bool) error {
	var value uintptr
	if muted {
		value = 1
	}
	return withEndpoint(func(endpoint *comObject) error { return comCall(endpoint, 14, value, 0) })
}
