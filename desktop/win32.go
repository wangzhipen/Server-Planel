//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	procDwmSetWindowAttribute         = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClientArea  = dwmapi.NewProc("DwmExtendFrameIntoClientArea")

	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procGetClientRect            = user32.NewProc("GetClientRect")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procReleaseCapture           = user32.NewProc("ReleaseCapture")
	procGetKeyState              = user32.NewProc("GetKeyState")
	procIsZoomed                 = user32.NewProc("IsZoomed")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsWindowEnabled          = user32.NewProc("IsWindowEnabled")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi   = user32.NewProc("GetSystemMetricsForDpi")
	procSetProcessDpiContext     = user32.NewProc("SetProcessDpiAwarenessContext")
	procLoadCursorW              = user32.NewProc("LoadCursorW")
	procLoadImageW               = user32.NewProc("LoadImageW")
	procSetWindowTextW           = user32.NewProc("SetWindowTextW")
	procGetWindowPlacement       = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement       = user32.NewProc("SetWindowPlacement")
	procGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW        = user32.NewProc("SetWindowLongPtrW")
	procMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	procMonitorFromRect          = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procFillRect                 = user32.NewProc("FillRect")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procGetSystemMenu            = user32.NewProc("GetSystemMenu")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procFlashWindowEx            = user32.NewProc("FlashWindowEx")
	procRegisterHotKey           = user32.NewProc("RegisterHotKey")
	procRegisterWindowMessageW   = user32.NewProc("RegisterWindowMessageW")
	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procPrintWindow              = user32.NewProc("PrintWindow")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procEnableWindow             = user32.NewProc("EnableWindow")
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procGetUserDefaultUILanguage = kernel32.NewProc("GetUserDefaultUILanguage")
	procCreateSolidBrush         = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject             = gdi32.NewProc("DeleteObject")
	procCreateCompatibleDC       = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection         = gdi32.NewProc("CreateDIBSection")
	procSelectObject             = gdi32.NewProc("SelectObject")
	procDeleteDC                 = gdi32.NewProc("DeleteDC")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW            = shell32.NewProc("ShellExecuteW")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
	procGetSaveFileNameW         = comdlg32.NewProc("GetSaveFileNameW")
	procCoInitializeEx           = ole32.NewProc("CoInitializeEx")
)

const (
	wmDestroy          = 0x0002
	wmMove             = 0x0003
	wmSize             = 0x0005
	wmActivate         = 0x0006
	wmSetFocus         = 0x0007
	wmClose            = 0x0010
	wmEraseBkgnd       = 0x0014
	wmGetMinMaxInfo    = 0x0024
	wmCopyData         = 0x004A
	wmPowerBroadcast   = 0x0218
	wmMouseActivate    = 0x0021
	maNoActivate       = 3
	pbtResumeSuspend   = 0x0007
	pbtResumeAutomatic = 0x0012
	copyDataQuit       = 2
	wmNCCalcSize       = 0x0083
	wmNCLButtonDown    = 0x00A1
	wmSysCommand       = 0x0112
	wmHotkey           = 0x0312
	wmDpiChanged       = 0x02E0
	wmExitSizeMove     = 0x0232
	wmQueryEndSession  = 0x0011
	wmEndSession       = 0x0016
	wmSettingChange    = 0x001A
	wmLButtonUp        = 0x0202
	wmRButtonUp        = 0x0205
	wmLButtonDblClk    = 0x0203
	wmApp              = 0x8000
	wmUITask           = wmApp + 1
	wmTray             = wmApp + 2
	ninBalloonUserClik = 0x0405
	ninSelect          = 0x0400
	ninKeySelect       = 0x0401
	wmContextMenu      = 0x007B

	wsOverlappedWindow = 0x00CF0000
	wsPopup            = 0x80000000
	wsVisible          = 0x10000000
	wsCaption          = 0x00C00000
	wsThickFrame       = 0x00040000
	wsMinimizeBox      = 0x00020000
	wsMaximizeBox      = 0x00010000
	wsSysMenu          = 0x00080000
	wsExToolWindow     = 0x00000080
	wsExTopmost        = 0x00000008

	csDropShadow = 0x00020000
	csDblClks    = 0x0008

	swHide       = 0
	swShow       = 5
	swMinimize   = 6
	swMaximize   = 3
	swRestore    = 9
	swShowNormal = 1
	swShowNoAct  = 4

	hwndTopmost     = ^uintptr(0)
	hwndNoTopmost   = ^uintptr(1)
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
	swpNoOwnerZOrd  = 0x0200

	smCxSizeFrame    = 32
	smCySizeFrame    = 33
	smCxPaddedBorder = 92
	htCaption        = 2
	htLeft           = 10
	htRight          = 11
	htTop            = 12
	htTopLeft        = 13
	htTopRight       = 14
	htBottom         = 15
	htBottomLeft     = 16
	htBottomRight    = 17
	vkTab            = 0x09
	vkShift          = 0x10
	vkControl        = 0x11
	vkMenu           = 0x12
	vkF5             = 0x74
	vkF11            = 0x7A
	vkF12            = 0x7B
	vkOemComma       = 0xBC
	idcArrow         = 32512
	imageIcon        = 1
	lrDefaultColor   = 0
	gwlStyle         = -16
	monitorNearest   = 2
	waInactive       = 0
	mfString         = 0
	mfSeparator      = 0x0800
	mfPopup          = 0x0010
	mfDisabled       = 0x0002
	mfGrayed         = 0x0001
	tpmReturnCmd     = 0x0100
	tpmRightButton   = 0x0002
	tpmBottomAlign   = 0x0020
	flashwAll        = 3
	flashwTimerNoFG  = 12
	nimAdd           = 0
	nimModify        = 1
	nimDelete        = 2
	nimSetVersion    = 4
	// notifyIconVersion 3 adds keyboard use of the icon (NIN_KEYSELECT,
	// WM_CONTEXTMENU) and keeps the old callback layout.
	notifyIconVersion = 3
	nifMessage        = 1
	nifIcon           = 2
	nifTip            = 4
	nifInfo           = 0x10
	niifInfo          = 1
	niifWarning       = 2
	niifError         = 3
	mbYesNo           = 0x04
	mbOK              = 0x00
	mbIconInfo        = 0x40
	mbIconWarn        = 0x30
	mbDefaultNo       = 0x100 // MB_DEFBUTTON2
	mbYesNoCancel     = 0x03
	idCancel          = 2
	idYes             = 6
	idNo              = 7
	pwRenderFull      = 2
	modAlt            = 1
	modControl        = 2
	modNoRepeat       = 0x4000
	errorAlreadyExist = 183
	scMaximize        = 0xF030
	scMinimize        = 0xF020
	scClose           = 0xF060
	scMove            = 0xF010
	scSize            = 0xF000
	scRestore         = 0xF120

	dwmwaUseImmersiveDarkMode   = 20
	dwmwaWindowCornerPreference = 33
	dwmwaBorderColor            = 34
	dwmwcpRound                 = 2
)

type dwmMargins struct {
	Left, Right, Top, Bottom int32
}

// frameBorderColor computes a crisp, theme-aware 1px outer window border color
// for Windows 11 DWMWA_BORDER_COLOR so light and dark frameless windows stand
// out cleanly against matching wallpapers or neighboring windows.
func frameBorderColor(bg [3]uint8, dark, active bool) [3]uint8 {
	var target uint8 = 48
	weight := 0.34
	if !active {
		weight = 0.20
	}
	if dark {
		target = 230
		weight = 0.26
		if !active {
			weight = 0.15
		}
	}
	blend := func(c uint8) uint8 {
		v := float64(c)*(1-weight) + float64(target)*weight
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v + 0.5)
	}
	return [3]uint8{blend(bg[0]), blend(bg[1]), blend(bg[2])}
}

// applyWindowFrame configures Windows 10/11 DWM visual frame attributes:
// subtle 1px top DWM shadow/border extension, rounded corners, dark-mode title
// styling, and a theme-matched outer border color. Silently no-ops on older
// Windows builds that do not support newer attributes.
func applyWindowFrame(hwnd uintptr, bg [3]uint8, dark, active bool) {
	if hwnd == 0 {
		return
	}
	if procDwmExtendFrameIntoClientArea.Find() == nil {
		// 1px top margin restores the crisp DWM top border & drop shadow lost
		// when WM_NCCALCSIZE removes the standard caption bar.
		m := dwmMargins{Top: 1}
		_, _, _ = procDwmExtendFrameIntoClientArea.Call(hwnd, uintptr(unsafe.Pointer(&m)))
	}
	if procDwmSetWindowAttribute.Find() != nil {
		return
	}
	var darkVal uint32
	if dark {
		darkVal = 1
	}
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&darkVal)), unsafe.Sizeof(darkVal))
	corner := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
	bc := frameBorderColor(bg, dark, active)
	col := uint32(colorRef(bc[0], bc[1], bc[2]))
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&col)), unsafe.Sizeof(col))
}

func isForegroundWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	fg, _, _ := procGetForegroundWindow.Call()
	return fg == hwnd
}

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

func (r rect) w() int32 { return r.Right - r.Left }
func (r rect) h() int32 { return r.Bottom - r.Top }

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type minMaxInfo struct {
	Reserved     point
	MaxSize      point
	MaxPosition  point
	MinTrackSize point
	MaxTrackSize point
}

type ncCalcSizeParams struct {
	Rgrc [3]rect
	Pos  uintptr
}

type windowPlacement struct {
	Length  uint32
	Flags   uint32
	ShowCmd uint32
	MinPos  point
	MaxPos  point
	Normal  rect
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type copyDataStruct struct {
	Data uintptr
	Size uint32
	Ptr  uintptr
}

type flashInfo struct {
	Size    uint32
	Hwnd    uintptr
	Flags   uint32
	Count   uint32
	Timeout uint32
}

type notifyIconData struct {
	Size        uint32
	Hwnd        uintptr
	ID          uint32
	Flags       uint32
	CallbackMsg uint32
	Icon        uintptr
	Tip         [128]uint16
	State       uint32
	StateMask   uint32
	Info        [256]uint16
	Version     uint32
	InfoTitle   [64]uint16
	InfoFlags   uint32
	GUID        windows.GUID
	BalloonIcon uintptr
}

func utf16p(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		empty := uint16(0)
		return &empty
	}
	return p
}

func up(s string) uintptr { return uintptr(unsafe.Pointer(utf16p(s))) }

func copyUTF16(dst []uint16, s string) {
	encoded, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(encoded) > len(dst) {
		encoded = encoded[:len(dst)]
		encoded[len(dst)-1] = 0
	}
	copy(dst, encoded)
}

func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

func registerClass(name string, style uint32, proc uintptr, icon uintptr, brush uintptr) {
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	class := wndClassEx{
		Style:      style,
		WndProc:    proc,
		Instance:   moduleHandle(),
		Icon:       icon,
		IconSm:     icon,
		Cursor:     cursor,
		Background: brush,
		ClassName:  utf16p(name),
	}
	class.Size = uint32(unsafe.Sizeof(class))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class)))
}

func createWindow(exStyle uint32, class, title string, style uint32, x, y, w, h int32, owner uintptr) uintptr {
	hwnd, _, _ := procCreateWindowExW.Call(uintptr(exStyle), up(class), up(title), uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), owner, 0, moduleHandle(), 0)
	return hwnd
}

func defProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func windowRect(hwnd uintptr) rect {
	var r rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func clientRect(hwnd uintptr) rect {
	var r rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func dpiOf(hwnd uintptr) uint32 {
	d, _, _ := procGetDpiForWindow.Call(hwnd)
	if d == 0 {
		return 96
	}
	return uint32(d)
}

func metricForDpi(index int32, dpi uint32) int32 {
	r, _, _ := procGetSystemMetricsForDpi.Call(uintptr(index), uintptr(dpi))
	return int32(r)
}

func isZoomed(hwnd uintptr) bool {
	r, _, _ := procIsZoomed.Call(hwnd)
	return r != 0
}

func isIconic(hwnd uintptr) bool {
	r, _, _ := procIsIconic.Call(hwnd)
	return r != 0
}

func isVisible(hwnd uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func isEnabled(hwnd uintptr) bool {
	r, _, _ := procIsWindowEnabled.Call(hwnd)
	return r != 0
}

func keyDown(vk int32) bool {
	r, _, _ := procGetKeyState.Call(uintptr(vk))
	return int16(r) < 0
}

func monitorWork(hwnd uintptr) monitorInfo {
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	return info
}

func messageBox(owner uintptr, text, title string, flags uint32) int {
	r, _, _ := procMessageBoxW.Call(owner, up(text), up(title), uintptr(flags))
	return int(r)
}

func shellOpen(target string) {
	procShellExecuteW.Call(0, up("open"), up(target), 0, 0, swShowNormal)
}

func colorRef(r, g, b uint8) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

// comCall invokes one method of a COM object by its vtable slot.
func comCall(object uintptr, slot int, args ...uintptr) uintptr {
	vtable := *(*uintptr)(unsafe.Pointer(object))
	method := *(*uintptr)(unsafe.Pointer(vtable + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{object}, args...)
	r, _, _ := syscall.SyscallN(method, all...)
	return r
}
