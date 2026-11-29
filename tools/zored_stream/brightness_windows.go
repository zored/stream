package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	brightnessDXVA2        = windows.NewLazySystemDLL("dxva2.dll")
	monitorFromRect        = windows.NewLazySystemDLL("user32.dll").NewProc("MonitorFromRect")
	physicalMonitorCount   = brightnessDXVA2.NewProc("GetNumberOfPhysicalMonitorsFromHMONITOR")
	getPhysicalMonitors    = brightnessDXVA2.NewProc("GetPhysicalMonitorsFromHMONITOR")
	destroyPhysicalMonitor = brightnessDXVA2.NewProc("DestroyPhysicalMonitor")
	getMonitorBrightness   = brightnessDXVA2.NewProc("GetMonitorBrightness")
	setMonitorBrightness   = brightnessDXVA2.NewProc("SetMonitorBrightness")
)

func newWindowsBrightness(b *bar, initialController int) *brightness {
	return &brightness{
		bar: b, ctl: max(controllerMinBrightness, min(100, initialController)),
		adjustDisplay: adjustWindowsDisplayBrightness,
	}
}

func primaryBrightnessMonitor() (windows.Handle, error) {
	const monitorDefaultToPrimary = 1
	origin := [4]int32{0, 0, 1, 1}
	logical, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&origin)), monitorDefaultToPrimary)
	if logical == 0 {
		return 0, errors.New("no primary display")
	}
	var count uint32
	ok, _, err := physicalMonitorCount.Call(logical, uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return 0, fmt.Errorf("count primary display's physical monitors: %w", err)
	}
	if count != 1 {
		return 0, fmt.Errorf("primary display has %d physical monitors, want one for brightness control", count)
	}
	var physical struct {
		handle      windows.Handle
		description [128]uint16
	}
	ok, _, err = getPhysicalMonitors.Call(logical, 1, uintptr(unsafe.Pointer(&physical)))
	if ok == 0 {
		return 0, fmt.Errorf("open primary display's physical monitor: %w", err)
	}
	return physical.handle, nil
}

func adjustWindowsDisplayBrightness(amount int) (level int, err error) {
	monitor, err := primaryBrightnessMonitor()
	if err != nil {
		return 0, err
	}
	defer func() {
		ok, _, closeErr := destroyPhysicalMonitor.Call(uintptr(monitor))
		if ok == 0 {
			err = errors.Join(err, fmt.Errorf("close primary display's physical monitor: %w", closeErr))
		}
	}()
	var minimum, current, maximum uint32
	ok, _, readErr := getMonitorBrightness.Call(uintptr(monitor), uintptr(unsafe.Pointer(&minimum)),
		uintptr(unsafe.Pointer(&current)), uintptr(unsafe.Pointer(&maximum)))
	if ok == 0 {
		return 0, fmt.Errorf("read primary display DDC/CI brightness: %w", readErr)
	}
	if minimum >= maximum || current < minimum || current > maximum {
		return 0, fmt.Errorf("invalid primary display brightness range %d to %d (current %d)", minimum, maximum, current)
	}
	span := uint64(maximum - minimum)
	currentPercent := int((uint64(current-minimum)*100 + span/2) / span)
	targetPercent := max(0, min(100, currentPercent+amount))
	if targetPercent == currentPercent {
		return currentPercent, nil
	}
	target := minimum + uint32((uint64(targetPercent)*span+50)/100)
	if target == current {
		return currentPercent, nil
	}
	ok, _, writeErr := setMonitorBrightness.Call(uintptr(monitor), uintptr(target))
	if ok == 0 {
		return 0, fmt.Errorf("set primary display DDC/CI brightness: %w", writeErr)
	}
	return int((uint64(target-minimum)*100 + span/2) / span), nil
}
