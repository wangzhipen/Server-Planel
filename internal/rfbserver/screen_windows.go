//go:build windows

package rfbserver

import (
	"errors"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	procGetCursorInfo      = user32.NewProc("GetCursorInfo")
	procGetIconInfo        = user32.NewProc("GetIconInfo")
	procDrawIconEx         = user32.NewProc("DrawIconEx")
	procSetCursorPos       = user32.NewProc("SetCursorPos")
	procMouseEvent         = user32.NewProc("mouse_event")
	procKeybdEvent         = user32.NewProc("keybd_event")
	procVkKeyScanW         = user32.NewProc("VkKeyScanW")
	procMapVirtualKeyW     = user32.NewProc("MapVirtualKeyW")
	procSendInput          = user32.NewProc("SendInput")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procDeleteDC           = gdi32.NewProc("DeleteDC")

	dpiOnce sync.Once
)

const (
	smCXScreen     = 0
	smXVirtual     = 76
	smYVirtual     = 77
	smCXVirtual    = 78
	smCYVirtual    = 79
	srcCopy        = 0x00CC0020
	captureBlt     = 0x40000000
	cursorShowing  = 0x1
	diNormal       = 0x3
	keyExtended    = 0x1
	keyUp          = 0x2
	keyUnicode     = 0x4
	inputKeyboard  = 1
	wheelDelta     = 120
	mouseWheel     = 0x0800
	mouseHWheel    = 0x1000
	mouseLeftDown  = 0x0002
	mouseLeftUp    = 0x0004
	mouseRightDown = 0x0008
	mouseRightUp   = 0x0010
	mouseMidDown   = 0x0020
	mouseMidUp     = 0x0040
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type cursorInfo struct {
	Size   uint32
	Flags  uint32
	Cursor windows.Handle
	X, Y   int32
}

type iconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	Mask     windows.Handle
	Color    windows.Handle
}

type keyboardInput struct {
	Type  uint32
	_     uint32
	Vk    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	_     uint32
	Extra uintptr
	_     [8]byte
}

type gdiScreen struct {
	mu      sync.Mutex
	memDC   uintptr
	bitmap  uintptr
	bits    []byte
	originX int
	originY int
	width   int
	height  int
	buttons uint8
	ctrl    [2]bool
	alt     [2]bool
}

// NewScreen captures the primary display of the interactive desktop that the
// calling process belongs to. A service in session 0 must use a helper
// process started in the user's session instead.
func NewScreen() (Screen, error) {
	dpiOnce.Do(func() { _, _, _ = procSetProcessDPIAware.Call() })
	if w, _, _ := procGetSystemMetrics.Call(smCXScreen); w == 0 {
		return nil, errors.New("no interactive display is attached to this session")
	}
	return &gdiScreen{}, nil
}

func (s *gdiScreen) Capture() (*Frame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The virtual screen spans every monitor; its origin can be negative
	// when a display sits left of or above the primary one.
	vx, _, _ := procGetSystemMetrics.Call(smXVirtual)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtual)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtual)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtual)
	s.originX, s.originY = int(int32(vx)), int(int32(vy))
	width, height := int(int32(w)), int(int32(h))
	if width <= 0 || height <= 0 {
		return nil, errors.New("display has no size")
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)
	if s.memDC == 0 || width != s.width || height != s.height {
		s.release()
		s.memDC, _, _ = procCreateCompatibleDC.Call(screenDC)
		// A top-down 32-bit DIB section gives GDI-owned pixel memory that
		// BitBlt writes into directly; no GetDIBits copy is needed.
		header := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(width), Height: -int32(height), Planes: 1, BitCount: 32}
		info := make([]byte, unsafe.Sizeof(header)+16)
		*(*bitmapInfoHeader)(unsafe.Pointer(&info[0])) = header
		var bits unsafe.Pointer
		s.bitmap, _, _ = procCreateDIBSection.Call(s.memDC, uintptr(unsafe.Pointer(&info[0])), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if s.memDC == 0 || s.bitmap == 0 || bits == nil {
			s.release()
			return nil, errors.New("cannot allocate capture bitmap")
		}
		s.bits = unsafe.Slice((*byte)(bits), width*height*4)
		s.width, s.height = width, height
	}
	old, _, _ := procSelectObject.Call(s.memDC, s.bitmap)
	ok, _, _ := procBitBlt.Call(s.memDC, 0, 0, uintptr(width), uintptr(height), screenDC, uintptr(s.originX), uintptr(s.originY), srcCopy|captureBlt)
	if ok != 0 {
		s.drawCursor()
	}
	procGdiFlush.Call()
	procSelectObject.Call(s.memDC, old)
	if ok == 0 {
		return nil, errors.New("BitBlt failed (desktop locked or switching)")
	}
	pix := make([]byte, len(s.bits))
	copy(pix, s.bits)
	return &Frame{Width: width, Height: height, Pix: pix}, nil
}

func (s *gdiScreen) drawCursor() {
	info := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 || info.Flags&cursorShowing == 0 || info.Cursor == 0 {
		return
	}
	icon := iconInfo{}
	x, y := info.X-int32(s.originX), info.Y-int32(s.originY)
	if ok, _, _ := procGetIconInfo.Call(uintptr(info.Cursor), uintptr(unsafe.Pointer(&icon))); ok != 0 {
		x -= int32(icon.XHotspot)
		y -= int32(icon.YHotspot)
		if icon.Mask != 0 {
			procDeleteObject.Call(uintptr(icon.Mask))
		}
		if icon.Color != 0 {
			procDeleteObject.Call(uintptr(icon.Color))
		}
	}
	procDrawIconEx.Call(s.memDC, uintptr(x), uintptr(y), uintptr(info.Cursor), 0, 0, 0, 0, diNormal)
}

func (s *gdiScreen) release() {
	if s.bitmap != 0 {
		procDeleteObject.Call(s.bitmap)
		s.bitmap = 0
		s.bits = nil
	}
	if s.memDC != 0 {
		procDeleteDC.Call(s.memDC)
		s.memDC = 0
	}
}

func (s *gdiScreen) Close() {
	s.mu.Lock()
	s.release()
	s.mu.Unlock()
}

func (s *gdiScreen) Pointer(x, y int, buttons uint8) {
	s.mu.Lock()
	x, y = x+s.originX, y+s.originY
	s.mu.Unlock()
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	s.mu.Lock()
	previous := s.buttons
	s.buttons = buttons
	s.mu.Unlock()
	changed := previous ^ buttons
	press := func(bit uint8, down, up uintptr) {
		if changed&bit == 0 {
			return
		}
		if buttons&bit != 0 {
			procMouseEvent.Call(down, 0, 0, 0, 0)
		} else {
			procMouseEvent.Call(up, 0, 0, 0, 0)
		}
	}
	press(1, mouseLeftDown, mouseLeftUp)
	press(2, mouseMidDown, mouseMidUp)
	press(4, mouseRightDown, mouseRightUp)
	wheel := func(bit uint8, flag uintptr, delta int32) {
		if changed&bit != 0 && buttons&bit != 0 {
			procMouseEvent.Call(flag, 0, 0, uintptr(uint32(delta)), 0)
		}
	}
	wheel(8, mouseWheel, wheelDelta)
	wheel(16, mouseWheel, -wheelDelta)
	wheel(32, mouseHWheel, -wheelDelta)
	wheel(64, mouseHWheel, wheelDelta)
}

func (s *gdiScreen) Key(keysym uint32, down bool) {
	switch keysym {
	case 0xFFE3, 0xFFE4:
		s.ctrl[keysym-0xFFE3] = down
	case 0xFFE9, 0xFFEA:
		s.alt[keysym-0xFFE9] = down
	case 0xFFFF, 0xFF9F:
		// Ctrl+Alt+Del cannot be injected as keys; ask Winlogon instead.
		if (s.ctrl[0] || s.ctrl[1]) && (s.alt[0] || s.alt[1]) {
			if down {
				sendSecureAttention()
			}
			return
		}
	}
	if vk, extended, ok := virtualKey(keysym); ok {
		sendVK(vk, extended, down)
		return
	}
	r := keysymRune(keysym)
	if r == 0 {
		return
	}
	if scan, _, _ := procVkKeyScanW.Call(uintptr(r)); int16(scan) != -1 && byte(scan) != 0xFF {
		sendVK(uint16(byte(scan)), false, down)
		return
	}
	if r > 0xFFFF || unsafe.Sizeof(uintptr(0)) != 8 {
		return
	}
	flags := uint32(keyUnicode)
	if !down {
		flags |= keyUp
	}
	input := keyboardInput{Type: inputKeyboard, Scan: uint16(r), Flags: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
}

func sendVK(vk uint16, extended, down bool) {
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	flags := uintptr(0)
	if extended {
		flags |= keyExtended
	}
	if !down {
		flags |= keyUp
	}
	procKeybdEvent.Call(uintptr(vk), scan, flags, 0)
}

// keysymRune maps Latin-1 and Unicode keysyms (0x01000000 | code point).
func keysymRune(keysym uint32) rune {
	switch {
	case keysym >= 0x20 && keysym <= 0xFF:
		return rune(keysym)
	case keysym&0xFF000000 == 0x01000000:
		return rune(keysym & 0x00FFFFFF)
	}
	return 0
}

// virtualKey maps X11 function keysyms to Windows virtual-key codes.
func virtualKey(keysym uint32) (uint16, bool, bool) {
	if keysym >= 0xFFBE && keysym <= 0xFFC9 { // F1–F12
		return uint16(0x70 + keysym - 0xFFBE), false, true
	}
	if keysym >= 0xFFB0 && keysym <= 0xFFB9 { // keypad digits
		return uint16(0x60 + keysym - 0xFFB0), false, true
	}
	type key struct {
		vk       uint16
		extended bool
	}
	table := map[uint32]key{
		0xFF08: {0x08, false}, 0xFF09: {0x09, false}, 0xFF0D: {0x0D, false}, 0xFF1B: {0x1B, false},
		0xFF13: {0x13, false}, 0xFF14: {0x91, false}, 0xFF61: {0x2C, true}, 0xFF63: {0x2D, true},
		0xFFFF: {0x2E, true}, 0xFF50: {0x24, true}, 0xFF57: {0x23, true}, 0xFF55: {0x21, true},
		0xFF56: {0x22, true}, 0xFF51: {0x25, true}, 0xFF52: {0x26, true}, 0xFF53: {0x27, true},
		0xFF54: {0x28, true}, 0xFF67: {0x5D, true}, 0xFF7F: {0x90, true}, 0xFFE5: {0x14, false},
		0xFFE1: {0xA0, false}, 0xFFE2: {0xA1, false}, 0xFFE3: {0xA2, false}, 0xFFE4: {0xA3, true},
		0xFFE9: {0xA4, false}, 0xFFEA: {0xA5, true}, 0xFFE7: {0x5B, true}, 0xFFE8: {0x5C, true},
		0xFFEB: {0x5B, true}, 0xFFEC: {0x5C, true}, 0xFE03: {0xA5, true},
		0xFF8D: {0x0D, true}, 0xFFAA: {0x6A, false}, 0xFFAB: {0x6B, false}, 0xFFAD: {0x6D, false},
		0xFFAE: {0x6E, false}, 0xFFAF: {0x6F, true}, 0xFF95: {0x24, false}, 0xFF96: {0x25, false},
		0xFF97: {0x26, false}, 0xFF98: {0x27, false}, 0xFF99: {0x28, false}, 0xFF9C: {0x23, false},
		0xFF9B: {0x22, false}, 0xFF9A: {0x21, false}, 0xFF9E: {0x2D, false}, 0xFF9F: {0x2E, false},
	}
	if item, ok := table[keysym]; ok {
		return item.vk, item.extended, true
	}
	return 0, false, false
}
