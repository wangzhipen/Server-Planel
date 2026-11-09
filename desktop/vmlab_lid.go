//go:build windows

package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Closing a laptop's lid sleeps Windows whatever the client asks, and the
// machines stop with it. The preparation list shows whether the lid sleeps
// while plugged in, and can set it to do nothing then; on battery it is left
// as the person chose.

var (
	powrprof                   = windows.NewLazySystemDLL("powrprof.dll")
	procPowerGetActiveScheme   = powrprof.NewProc("PowerGetActiveScheme")
	procPowerReadACValueIndex  = powrprof.NewProc("PowerReadACValueIndex")
	procPowerWriteACValueIndex = powrprof.NewProc("PowerWriteACValueIndex")
	procPowerSetActiveScheme   = powrprof.NewProc("PowerSetActiveScheme")
	procGetSystemPowerStatus   = kernel32.NewProc("GetSystemPowerStatus")
	procLocalFree              = kernel32.NewProc("LocalFree")

	// GUID_SYSTEM_BUTTON_SUBGROUP and GUID_LIDCLOSE_ACTION.
	guidButtons  = windows.GUID{Data1: 0x4f971e89, Data2: 0xeebd, Data3: 0x4455, Data4: [8]byte{0xa8, 0xde, 0x9e, 0x59, 0x04, 0x0e, 0x73, 0x47}}
	guidLidClose = windows.GUID{Data1: 0x5ca83367, Data2: 0x6e45, Data3: 0x459f, Data4: [8]byte{0xa2, 0x7b, 0x47, 0x6b, 0x1d, 0x01, 0xc9, 0x36}}
)

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

// hasBattery says whether this computer runs on a battery: a laptop, with a lid.
func hasBattery() bool {
	var status systemPowerStatus
	if ok, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return false
	}
	return status.BatteryFlag != 128 && status.BatteryFlag != 255 // 128: no battery, 255: unknown
}

func activeScheme() (*windows.GUID, func(), error) {
	if procPowerGetActiveScheme.Find() != nil {
		return nil, nil, errors.New("the power settings cannot be read here")
	}
	var scheme *windows.GUID
	if result, _, _ := procPowerGetActiveScheme.Call(0, uintptr(unsafe.Pointer(&scheme))); result != 0 || scheme == nil {
		return nil, nil, errors.New("the power plan cannot be read")
	}
	return scheme, func() { procLocalFree.Call(uintptr(unsafe.Pointer(scheme))) }, nil
}

// lidSleepsOnAC says whether closing the lid while plugged in does
// something (sleep, hibernate or shut down) rather than nothing.
func lidSleepsOnAC() (bool, error) {
	scheme, free, err := activeScheme()
	if err != nil {
		return false, err
	}
	defer free()
	var value uint32
	if result, _, _ := procPowerReadACValueIndex.Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&guidButtons)), uintptr(unsafe.Pointer(&guidLidClose)), uintptr(unsafe.Pointer(&value))); result != 0 {
		return false, errors.New("the lid setting cannot be read")
	}
	return value != 0, nil
}

// keepAwakeWithLidClosed sets the active plan's lid action to "do nothing"
// while plugged in.
func keepAwakeWithLidClosed() error {
	scheme, free, err := activeScheme()
	if err != nil {
		return err
	}
	defer free()
	if result, _, _ := procPowerWriteACValueIndex.Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&guidButtons)), uintptr(unsafe.Pointer(&guidLidClose)), 0); result != 0 {
		return errors.New("Windows did not change the lid setting")
	}
	if result, _, _ := procPowerSetActiveScheme.Call(0, uintptr(unsafe.Pointer(scheme))); result != 0 {
		return errors.New("Windows did not apply the lid setting")
	}
	return nil
}
