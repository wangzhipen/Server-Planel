//go:build windows

package rfbserver

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procOpenInputDesktop          = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop          = user32.NewProc("SetThreadDesktop")
	procCloseDesktop              = user32.NewProc("CloseDesktop")
	procGetUserObjectInformationW = user32.NewProc("GetUserObjectInformationW")

	sas         = windows.NewLazySystemDLL("sas.dll")
	procSendSAS = sas.NewProc("SendSAS")
)

const (
	uoiName         = 2
	desktopAllRight = 0x01FF // every DESKTOP_* access right
)

// followScreen runs every screen call on one locked OS thread that is moved
// to the current input desktop first. Windows shows the sign-in screen, the
// lock screen and UAC prompts on the "Winlogon" desktop and everything else
// on "Default"; a capture bound to one of them goes black on the other.
// Switching needs a process that may open both desktops, which is the Agent
// helper started as SYSTEM in the console session.
const followInputQueueSize = 64

type followScreen struct {
	inner      *gdiScreen
	calls      chan func()
	inputCalls chan func()
	done       chan struct{}
	desk       uintptr
	name       string
}

// NewFollowingScreen captures whichever desktop has the user input of the
// calling process's session.
func NewFollowingScreen() (Screen, error) {
	f := &followScreen{
		calls:      make(chan func()),
		inputCalls: make(chan func(), followInputQueueSize),
		done:       make(chan struct{}),
	}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// The thread stays locked: it has been moved to another desktop and
		// must not be returned to the Go scheduler's pool.
		f.follow()
		screen, err := NewScreen()
		if err != nil {
			ready <- err
			return
		}
		f.inner = screen.(*gdiScreen)
		ready <- nil
		f.runLoop(f.follow, func() {
			f.inner.Close()
			if f.desk != 0 {
				procCloseDesktop.Call(f.desk)
			}
		})
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return f, nil
}

// runLoop drains high-priority input calls before servicing screen captures or
// clipboard polls so pointer/keyboard input never queues behind a heavy capture cycle.
func (f *followScreen) runLoop(before func(), onClose func()) {
	exec := func(call func()) {
		if before != nil {
			before()
		}
		call()
	}
	for {
		select {
		case call := <-f.inputCalls:
			exec(call)
			continue
		case <-f.done:
			if onClose != nil {
				onClose()
			}
			return
		default:
		}
		select {
		case call := <-f.inputCalls:
			exec(call)
		case call := <-f.calls:
			exec(call)
		case <-f.done:
			if onClose != nil {
				onClose()
			}
			return
		}
	}
}

// follow moves the thread to the input desktop when it has changed.
func (f *followScreen) follow() {
	desk, _, _ := procOpenInputDesktop.Call(0, 0, desktopAllRight)
	if desk == 0 {
		return
	}
	name := desktopName(desk)
	if name == f.name && f.desk != 0 {
		procCloseDesktop.Call(desk)
		return
	}
	if ok, _, _ := procSetThreadDesktop.Call(desk); ok == 0 {
		procCloseDesktop.Call(desk)
		return
	}
	if f.desk != 0 {
		procCloseDesktop.Call(f.desk)
	}
	f.desk, f.name = desk, name
	if f.inner != nil {
		// Device contexts belong to the old desktop.
		f.inner.mu.Lock()
		f.inner.release()
		f.inner.mu.Unlock()
	}
}

func desktopName(desk uintptr) string {
	buffer := make([]uint16, 64)
	var needed uint32
	if ok, _, _ := procGetUserObjectInformationW.Call(desk, uoiName, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*2), uintptr(unsafe.Pointer(&needed))); ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buffer)
}

var errClosed = errors.New("screen closed")

func (f *followScreen) run(call func()) {
	finished := make(chan struct{})
	select {
	case f.calls <- func() { call(); close(finished) }:
		<-finished
	case <-f.done:
	}
}

func (f *followScreen) runInput(call func()) {
	finished := make(chan struct{})
	select {
	case f.inputCalls <- func() { call(); close(finished) }:
		select {
		case <-finished:
		case <-f.done:
		}
	case <-f.done:
	}
}

func (f *followScreen) Capture() (frame *Frame, err error) {
	f.run(func() { frame, err = f.inner.Capture() })
	if frame == nil && err == nil {
		err = errClosed
	}
	return frame, err
}

func (f *followScreen) FrameRate() (rate int) {
	f.run(func() { rate = f.inner.FrameRate() })
	return rate
}

func (f *followScreen) Pointer(x, y int, buttons uint8) {
	f.runInput(func() { f.inner.Pointer(x, y, buttons) })
}

func (f *followScreen) Key(keysym uint32, down bool) {
	f.runInput(func() { f.inner.Key(keysym, down) })
}

func (f *followScreen) SetCursorInFrame(on bool) {
	f.run(func() { f.inner.SetCursorInFrame(on) })
}

func (f *followScreen) Cursor() (shape *Cursor, changed bool) {
	f.run(func() { shape, changed = f.inner.Cursor() })
	return shape, changed
}

func (f *followScreen) Clipboard() (text string, seq uint32, ok bool) {
	f.run(func() { text, seq, ok = f.inner.Clipboard() })
	return text, seq, ok
}

func (f *followScreen) SetClipboard(text string) {
	f.runInput(func() { f.inner.SetClipboard(text) })
}

func (f *followScreen) Displays() (list []DisplayInfo) {
	f.run(func() { list = f.inner.Displays() })
	return list
}

func (f *followScreen) ActiveDisplay() (idx int) {
	idx = -1
	f.run(func() { idx = f.inner.ActiveDisplay() })
	return idx
}

func (f *followScreen) SelectDisplay(index int) (selected int) {
	selected = -1
	f.runInput(func() { selected = f.inner.SelectDisplay(index) })
	return selected
}

func (f *followScreen) Close() {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
}

// sendSecureAttention asks Winlogon for the Ctrl+Alt+Del screen. Injected
// key presses never reach it; SendSAS does when the caller is SYSTEM and the
// SoftwareSASGeneration policy allows services to generate it.
func sendSecureAttention() {
	if procSendSAS.Find() != nil {
		return
	}
	const policy = `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`
	if key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, policy, registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
		if value, _, readErr := key.GetIntegerValue("SoftwareSASGeneration"); readErr != nil || value&1 == 0 {
			_ = key.SetDWordValue("SoftwareSASGeneration", uint32(value|1))
		}
		key.Close()
	}
	procSendSAS.Call(0)
}
