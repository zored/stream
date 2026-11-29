package main

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsAudioRender  = 0
	windowsAudioCapture = 1
	windowsAudioRoles   = 3
	windowsAudioSpeaker = 1
	windowsAudioPhones  = 3
	windowsAudioMic     = 4
)

type windowsAudioPropertyKey struct {
	format windows.GUID
	id     uint32
}

type windowsAudioPropertyValue struct {
	kind uint16
	_    [3]uint16
	data [2]uintptr
}

var (
	headphonesFreeCOM   = ole32.NewProc("CoTaskMemFree")
	headphonesClearProp = ole32.NewProc("PropVariantClear")
	headphonesPolicy    = windows.GUID{Data1: 0x870af99c, Data2: 0x171d, Data3: 0x4f9e, Data4: [8]byte{0xaf, 0x0d, 0xe6, 0x3d, 0xf4, 0x0c, 0x2b, 0xc9}}
	headphonesPolicyIID = windows.GUID{Data1: 0xf8679f50, Data2: 0x850a, Data3: 0x41cf, Data4: [8]byte{0x9c, 0x72, 0x43, 0x0f, 0x29, 0x02, 0x90, 0xc8}}
	headphonesNameKey   = windowsAudioPropertyKey{windows.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, 14}
	headphonesFormKey   = windowsAudioPropertyKey{windows.GUID{Data1: 0x1da5d803, Data2: 0xd492, Data3: 0x4edd, Data4: [8]byte{0x8c, 0x23, 0xe0, 0xc0, 0xff, 0xee, 0x7f, 0x0e}}, 0}
)

type windowsAudioEndpoint struct {
	id   string
	name string
	form uint32
}

func withHeadphonesCOM(fn func(*comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitialize.Call(0, 0)
	if int32(hr) < 0 {
		return fmt.Errorf("headphones CoInitializeEx: HRESULT %#x", uint32(hr))
	}
	defer coUninitialize.Call()
	enumerator, err := headphonesCreate(&clsidDeviceEnumerator, &iidDeviceEnumerator)
	if err != nil {
		return err
	}
	defer comCall(enumerator, 2)
	return fn(enumerator)
}

func headphonesCreate(class, iid *windows.GUID) (*comObject, error) {
	var object *comObject
	hr, _, _ := coCreate.Call(uintptr(unsafe.Pointer(class)), 0, 23,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&object)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("headphones CoCreateInstance %v: HRESULT %#x", class, uint32(hr))
	}
	return object, nil
}

//go:uintptrescapes
func headphonesCOMCall(object *comObject, method int, args ...uintptr) error {
	return comCall(object, method, args...)
}

func headphonesEndpointID(device *comObject) (string, error) {
	var id *uint16
	if err := headphonesCOMCall(device, 5, uintptr(unsafe.Pointer(&id))); err != nil {
		return "", err
	}
	defer headphonesFreeCOM.Call(uintptr(unsafe.Pointer(id)))
	return windows.UTF16PtrToString(id), nil
}

func headphonesEndpointInfo(device *comObject) (windowsAudioEndpoint, error) {
	var endpoint windowsAudioEndpoint
	id, err := headphonesEndpointID(device)
	if err != nil {
		return endpoint, err
	}
	var store *comObject
	if err := headphonesCOMCall(device, 4, 0, uintptr(unsafe.Pointer(&store))); err != nil {
		return endpoint, err
	}
	defer comCall(store, 2)
	var name, form windowsAudioPropertyValue
	if err := headphonesCOMCall(store, 5, uintptr(unsafe.Pointer(&headphonesNameKey)), uintptr(unsafe.Pointer(&name))); err != nil {
		return endpoint, err
	}
	defer headphonesClearProp.Call(uintptr(unsafe.Pointer(&name)))
	if name.kind != 31 {
		return endpoint, fmt.Errorf("audio endpoint %q has no friendly name", id)
	}
	if err := headphonesCOMCall(store, 5, uintptr(unsafe.Pointer(&headphonesFormKey)), uintptr(unsafe.Pointer(&form))); err != nil {
		return endpoint, err
	}
	defer headphonesClearProp.Call(uintptr(unsafe.Pointer(&form)))
	endpoint = windowsAudioEndpoint{id: id, name: windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&name.data[0])))}
	if form.kind == 19 {
		endpoint.form = *(*uint32)(unsafe.Pointer(&form.data[0]))
	}
	return endpoint, nil
}

func headphonesWindowsDefault(enumerator *comObject, flow, role uintptr) (*comObject, error) {
	var device *comObject
	err := headphonesCOMCall(enumerator, 4, flow, role, uintptr(unsafe.Pointer(&device)))
	return device, err
}

func (h *headphones) poll() {
	var endpoint windowsAudioEndpoint
	err := withHeadphonesCOM(func(enumerator *comObject) error {
		device, err := headphonesWindowsDefault(enumerator, windowsAudioRender, 1)
		if err != nil {
			return err
		}
		defer comCall(device, 2)
		endpoint, err = headphonesEndpointInfo(device)
		return err
	})
	if err != nil {
		log.Printf("headphones poll: %v", err)
		h.publish()
		return
	}
	h.mu.Lock()
	h.output = strings.ToLower(endpoint.name)
	if !h.busy {
		h.on = strings.Contains(h.output, headphonesName)
	}
	h.mu.Unlock()
	h.publish()
}

func headphonesWindowsEndpoints(enumerator *comObject, flow uintptr) ([]windowsAudioEndpoint, error) {
	var collection *comObject
	if err := headphonesCOMCall(enumerator, 3, flow, 1, uintptr(unsafe.Pointer(&collection))); err != nil {
		return nil, err
	}
	defer comCall(collection, 2)
	var count uint32
	if err := headphonesCOMCall(collection, 3, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	endpoints := make([]windowsAudioEndpoint, 0, count)
	for i := uint32(0); i < count; i++ {
		var device *comObject
		if err := headphonesCOMCall(collection, 4, uintptr(i), uintptr(unsafe.Pointer(&device))); err != nil {
			return nil, err
		}
		endpoint, err := headphonesEndpointInfo(device)
		comCall(device, 2)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, nil
}

func headphonesWindowsTarget(endpoints []windowsAudioEndpoint, flow uintptr, on bool) (windowsAudioEndpoint, error) {
	best := -1
	var target windowsAudioEndpoint
	for _, endpoint := range endpoints {
		name := strings.ToLower(endpoint.name)
		accentum := strings.Contains(name, headphonesName)
		priority := -1
		switch {
		case on && accentum:
			priority = 0
			if flow == windowsAudioRender && endpoint.form == windowsAudioPhones {
				priority = 1
			}
		case !on && !accentum && flow == windowsAudioRender:
			if strings.Contains(name, speakersName) {
				priority = 1
			} else if endpoint.form == windowsAudioSpeaker {
				priority = 0
			}
		case !on && !accentum && flow == windowsAudioCapture:
			if strings.Contains(name, "webcam") || strings.Contains(name, "camera") || strings.Contains(name, speakersName) {
				priority = 1
			} else if endpoint.form == windowsAudioMic {
				priority = 0
			}
		}
		if priority > best {
			target, best = endpoint, priority
		}
	}
	if best < 0 {
		return target, fmt.Errorf("no active audio endpoint for flow %d, Accentum requested: %t", flow, on)
	}
	return target, nil
}

func headphonesSetWindowsDefault(policy *comObject, id string, role uintptr) error {
	value, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	const setDefaultEndpoint = 13
	return headphonesCOMCall(policy, setDefaultEndpoint, uintptr(unsafe.Pointer(value)), role)
}

func switchHeadphones(on bool) error {
	return withHeadphonesCOM(func(enumerator *comObject) error {
		type change struct {
			role  uintptr
			oldID string
			newID string
		}
		var changes []change
		for _, flow := range []uintptr{windowsAudioRender, windowsAudioCapture} {
			endpoints, err := headphonesWindowsEndpoints(enumerator, flow)
			if err != nil {
				return err
			}
			target, err := headphonesWindowsTarget(endpoints, flow, on)
			if err != nil {
				return err
			}
			for role := uintptr(0); role < windowsAudioRoles; role++ {
				device, err := headphonesWindowsDefault(enumerator, flow, role)
				if err != nil {
					return err
				}
				old, err := headphonesEndpointID(device)
				comCall(device, 2)
				if err != nil {
					return err
				}
				if old != target.id {
					changes = append(changes, change{role, old, target.id})
				}
			}
		}
		policy, err := headphonesCreate(&headphonesPolicy, &headphonesPolicyIID)
		if err != nil {
			return err
		}
		defer comCall(policy, 2)
		for i, route := range changes {
			if err := headphonesSetWindowsDefault(policy, route.newID, route.role); err != nil {
				for j := i - 1; j >= 0; j-- {
					previous := changes[j]
					err = errors.Join(err, headphonesSetWindowsDefault(policy, previous.oldID, previous.role))
				}
				return fmt.Errorf("switch Windows audio endpoint: %w", err)
			}
		}
		return nil
	})
}
