//go:build windows

package rfbserver

import (
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                 = kernel32.NewProc("GlobalFree")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procCreateClipboardWindow      = user32.NewProc("CreateWindowExW")
	procDestroyClipboardWindow     = user32.NewProc("DestroyWindow")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// openClipboard retries briefly: another application may hold it.
func openClipboard() bool {
	for attempt := 0; attempt < 10; attempt++ {
		if ok, _, _ := procOpenClipboard.Call(0); ok != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// EmptyClipboard needs a real owner for subsequent SetClipboardData calls.
// A hidden message-only window owns the copied data without stealing focus.
func openClipboardWriter() (func(), bool) {
	class := windows.StringToUTF16Ptr("STATIC")
	window, _, _ := procCreateClipboardWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if window == 0 {
		return nil, false
	}
	for attempt := 0; attempt < 10; attempt++ {
		if ok, _, _ := procOpenClipboard.Call(window); ok != 0 {
			return func() { procCloseClipboard.Call(); procDestroyClipboardWindow.Call(window) }, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	procDestroyClipboardWindow.Call(window)
	return nil, false
}

func (s *gdiScreen) Clipboard() (string, uint32, bool) {
	seq, _, _ := procGetClipboardSequenceNumber.Call()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClipboard() {
		return "", 0, false
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", uint32(seq), true
	}
	pointer, _, _ := procGlobalLock.Call(handle)
	if pointer == 0 {
		return "", uint32(seq), false
	}
	defer procGlobalUnlock.Call(handle)
	text := windows.UTF16PtrToString((*uint16)(globalPointer(pointer)))
	return text, uint32(seq), true
}

func (s *gdiScreen) SetClipboard(text string) {
	encoded := utf16.Encode([]rune(text))
	encoded = append(encoded, 0)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	closeWriter, ok := openClipboardWriter()
	if !ok {
		return
	}
	defer closeWriter()
	procEmptyClipboard.Call()
	size := uintptr(len(encoded) * 2)
	handle, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if handle == 0 {
		return
	}
	pointer, _, _ := procGlobalLock.Call(handle)
	if pointer == 0 {
		procGlobalFree.Call(handle)
		return
	}
	copy(unsafe.Slice((*uint16)(globalPointer(pointer)), len(encoded)), encoded)
	procGlobalUnlock.Call(handle)
	if ok, _, _ := procSetClipboardData.Call(cfUnicodeText, handle); ok == 0 {
		procGlobalFree.Call(handle)
	}
}

// globalPointer converts a GlobalLock address (memory owned by Windows, not
// the Go heap) without tripping vet's uintptr check.
func globalPointer(address uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&address))
}
