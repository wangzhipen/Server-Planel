//go:build windows

package main

import "unsafe"

// loadAppIcon reads the icon compiled into the exe (rsrc_windows_amd64.syso).
func loadAppIcon() uintptr {
	for _, name := range []uintptr{1, uintptr(unsafe.Pointer(utf16p("APP")))} {
		icon, _, _ := procLoadImageW.Call(moduleHandle(), name, imageIcon, 0, 0, lrDefaultColor|0x40)
		if icon != 0 {
			return icon
		}
	}
	return 0
}
