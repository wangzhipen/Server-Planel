//go:build windows

package rfbserver

import (
	"errors"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware         = user32.NewProc("SetProcessDPIAware")
	procGetCursorInfo      = user32.NewProc("GetCursorInfo")
	procGetIconInfo        = user32.NewProc("GetIconInfo")
	procDrawIconEx         = user32.NewProc("DrawIconEx")
	procSetCursorPos       = user32.NewProc("SetCursorPos")
	procMouseEvent         = user32.NewProc("mouse_event")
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
	procGetObjectW         = gdi32.NewProc("GetObjectW")
	procGetDeviceCaps      = gdi32.NewProc("GetDeviceCaps")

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
	refreshHz int
	mu        sync.Mutex
	memDC     uintptr
	bitmap    uintptr
	bits      []byte
	originX   int
	originY   int
	width     int
	height    int
	buttons   uint8
	ctrl      [2]bool
	alt       [2]bool
	win       bool
	// activeDisplay selects one physical monitor (0..N-1) or -1 for the
	// combined virtual desktop spanning every monitor.
	activeDisplay int
	// Optional GPU-accelerated DXGI Desktop Duplication for single-monitor
	// captures, with automatic fallback to GDI BitBlt on UAC/Winlogon/HDR.
	dxgi        *dxgiDuplicator
	dxgiRetryAt time.Time
	dxgiLast    []byte
	// Two pixel buffers used in turn: the server keeps only the previous
	// frame, so the one before it can be overwritten.
	frames [2][]byte
	turn   int
	// The client draws the pointer itself once it supports the Cursor
	// encoding; until then it is painted into the frame.
	noCursorInFrame bool
	lastCursor      windows.Handle
	cursorSent      bool
}

// NewScreen captures the primary display of the interactive desktop that the
// calling process belongs to. A service in session 0 must use a helper
// process started in the user's session instead.
func NewScreen() (Screen, error) {
	dpiOnce.Do(func() {
		// Prefer Per-Monitor Aware V2 (DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4)
		// for crisp 2K/4K and mixed-DPI displays; fall back to legacy SetProcessDPIAware.
		const perMonitorAwareV2 = ^uintptr(3) // (HANDLE)-4
		if procSetProcessDpiAwarenessCtx.Find() == nil {
			if r, _, _ := procSetProcessDpiAwarenessCtx.Call(perMonitorAwareV2); r != 0 {
				return
			}
		}
		_, _, _ = procSetProcessDPIAware.Call()
	})
	if w, _, _ := procGetSystemMetrics.Call(smCXScreen); w == 0 {
		return nil, errors.New("no interactive display is attached to this session")
	}
	rate := 60
	if dc, _, _ := procGetDC.Call(0); dc != 0 {
		if refresh, _, _ := procGetDeviceCaps.Call(dc, 116); refresh >= 30 && refresh <= 1000 {
			rate = min(60, int(refresh))
		}
		procReleaseDC.Call(0, dc)
	}
	return &gdiScreen{refreshHz: rate, activeDisplay: -1}, nil
}

func (s *gdiScreen) FrameRate() int { return s.refreshHz }

func (s *gdiScreen) targetRect() (originX, originY, width, height int, singleMonitor bool) {
	displays := enumMonitors()
	if s.activeDisplay >= 0 && s.activeDisplay < len(displays) {
		m := displays[s.activeDisplay]
		return m.X, m.Y, m.Width, m.Height, true
	}
	if len(displays) == 1 {
		m := displays[0]
		return m.X, m.Y, m.Width, m.Height, true
	}
	// The virtual screen spans every monitor; its origin can be negative
	// when a display sits left of or above the primary one.
	vx, _, _ := procGetSystemMetrics.Call(smXVirtual)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtual)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtual)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtual)
	return int(int32(vx)), int(int32(vy)), int(int32(w)), int(int32(h)), false
}

func (s *gdiScreen) closeDXGI() {
	if s.dxgi != nil {
		s.dxgi.Close()
		s.dxgi = nil
	}
}

func (s *gdiScreen) captureDXGI(originX, originY, width, height int) (*Frame, bool) {
	// When the client does not draw the cursor locally, keep GDI so the
	// cursor icon is composited cleanly into the captured pixels.
	if !s.noCursorInFrame {
		return nil, false
	}
	if s.dxgi != nil && !s.dxgi.matches(originX, originY, width, height) {
		s.closeDXGI()
		s.dxgiLast = nil
	}
	if s.dxgi == nil {
		if time.Now().Before(s.dxgiRetryAt) {
			return nil, false
		}
		s.dxgi = newDXGIDuplicator(originX, originY, width, height)
		if s.dxgi == nil {
			s.dxgiRetryAt = time.Now().Add(2 * time.Second)
			return nil, false
		}
		s.dxgiLast = nil
	}
	need := width * height * 4
	nextTurn := s.turn ^ 1
	if len(s.frames[nextTurn]) != need {
		s.frames[nextTurn] = make([]byte, need)
	}
	changed, ok := s.dxgi.Acquire(s.frames[nextTurn])
	if !ok {
		s.closeDXGI()
		s.dxgiLast = nil
		s.dxgiRetryAt = time.Now().Add(2 * time.Second)
		return nil, false
	}
	if !changed {
		if len(s.dxgiLast) == need {
			// No desktop present since the previous capture: reuse the last
			// frame buffer directly (zero copy) so dirtyRects sees no change.
			return &Frame{Width: width, Height: height, Pix: s.dxgiLast}, true
		}
		// First frame after initialization timed out before any present:
		// seed from GDI once while keeping the DXGI session ready.
		return nil, false
	}
	s.turn = nextTurn
	s.dxgiLast = s.frames[nextTurn]
	return &Frame{Width: width, Height: height, Pix: s.frames[nextTurn]}, true
}

func (s *gdiScreen) Capture() (*Frame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	originX, originY, width, height, singleMonitor := s.targetRect()
	s.originX, s.originY = originX, originY
	if width <= 0 || height <= 0 {
		return nil, errors.New("display has no size")
	}
	if singleMonitor {
		if frame, ok := s.captureDXGI(originX, originY, width, height); ok {
			return frame, nil
		}
	} else if s.dxgi != nil {
		s.closeDXGI()
		s.dxgiLast = nil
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
	if ok != 0 && !s.noCursorInFrame {
		s.drawCursor()
	}
	procGdiFlush.Call()
	procSelectObject.Call(s.memDC, old)
	if ok == 0 {
		return nil, errors.New("BitBlt failed (desktop locked or switching)")
	}
	s.turn ^= 1
	if len(s.frames[s.turn]) != len(s.bits) {
		s.frames[s.turn] = make([]byte, len(s.bits))
	}
	pix := s.frames[s.turn]
	copy(pix, s.bits)
	if s.dxgi != nil && s.dxgi.matches(originX, originY, width, height) {
		s.dxgiLast = pix
	}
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

func (s *gdiScreen) SetCursorInFrame(on bool) {
	s.mu.Lock()
	s.noCursorInFrame = !on
	s.cursorSent = false
	s.mu.Unlock()
}

type bitmapObject struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	Bits       uintptr
}

// Cursor renders the current pointer on black and on white: pixels that are
// black on one and white on the other are transparent, the rest are visible
// (inverting pixels, as in the text I-beam, become black).
func (s *gdiScreen) Cursor() (*Cursor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	if ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return nil, false
	}
	handle := info.Cursor
	if info.Flags&cursorShowing == 0 {
		handle = 0
	}
	if s.cursorSent && handle == s.lastCursor {
		return nil, false
	}
	s.lastCursor, s.cursorSent = handle, true
	if handle == 0 {
		return &Cursor{Width: 1, Height: 1, Pix: make([]byte, 4), Mask: []byte{0}}, true
	}
	icon := iconInfo{}
	if ok, _, _ := procGetIconInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&icon))); ok == 0 {
		return nil, false
	}
	width, height := 32, 32
	var bitmap bitmapObject
	if icon.Color != 0 {
		if n, _, _ := procGetObjectW.Call(uintptr(icon.Color), unsafe.Sizeof(bitmap), uintptr(unsafe.Pointer(&bitmap))); n != 0 {
			width, height = int(bitmap.Width), int(bitmap.Height)
		}
	} else if icon.Mask != 0 {
		// A monochrome cursor stacks the AND and XOR masks vertically.
		if n, _, _ := procGetObjectW.Call(uintptr(icon.Mask), unsafe.Sizeof(bitmap), uintptr(unsafe.Pointer(&bitmap))); n != 0 {
			width, height = int(bitmap.Width), int(bitmap.Height)/2
		}
	}
	if icon.Mask != 0 {
		procDeleteObject.Call(uintptr(icon.Mask))
	}
	if icon.Color != 0 {
		procDeleteObject.Call(uintptr(icon.Color))
	}
	if width <= 0 || height <= 0 || width > 256 || height > 256 {
		return nil, false
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, false
	}
	defer procReleaseDC.Call(0, screenDC)
	dc, _, _ := procCreateCompatibleDC.Call(screenDC)
	if dc == 0 {
		return nil, false
	}
	defer procDeleteDC.Call(dc)
	header := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(width), Height: -int32(height), Planes: 1, BitCount: 32}
	headerBytes := make([]byte, unsafe.Sizeof(header)+16)
	*(*bitmapInfoHeader)(unsafe.Pointer(&headerBytes[0])) = header
	var bits unsafe.Pointer
	dib, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&headerBytes[0])), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil, false
	}
	defer procDeleteObject.Call(dib)
	old, _, _ := procSelectObject.Call(dc, dib)
	defer procSelectObject.Call(dc, old)
	pixels := unsafe.Slice((*byte)(bits), width*height*4)
	render := func(fill byte) []byte {
		for i := range pixels {
			pixels[i] = fill
		}
		procDrawIconEx.Call(dc, 0, 0, uintptr(handle), uintptr(width), uintptr(height), 0, 0, diNormal)
		procGdiFlush.Call()
		return append([]byte(nil), pixels...)
	}
	onBlack, onWhite := render(0), render(0xFF)
	shape := &Cursor{Width: width, Height: height, HotX: int(icon.XHotspot), HotY: int(icon.YHotspot), Pix: make([]byte, width*height*4)}
	rowBytes := (width + 7) / 8
	shape.Mask = make([]byte, rowBytes*height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 4
			b, w := onBlack[i:i+3], onWhite[i:i+3]
			blackBackground := b[0] == 0 && b[1] == 0 && b[2] == 0
			whiteBackground := w[0] == 0xFF && w[1] == 0xFF && w[2] == 0xFF
			if blackBackground && whiteBackground {
				continue // transparent
			}
			// Alpha from how much the background shows through.
			alpha := 255 - (int(w[1]) - int(b[1]))
			if alpha < 96 {
				continue
			}
			if b[0] == 0xFF && b[1] == 0xFF && b[2] == 0xFF && w[0] == 0 && w[1] == 0 && w[2] == 0 {
				// Inverting pixel: draw it black.
			} else {
				for c := 0; c < 3; c++ {
					value := int(b[c]) * 255 / max(alpha, 1)
					shape.Pix[i+c] = byte(min(value, 255))
				}
			}
			shape.Pix[i+3] = 0xFF
			shape.Mask[y*rowBytes+x/8] |= 0x80 >> (x % 8)
		}
	}
	return shape, true
}

func (s *gdiScreen) release() {
	s.closeDXGI()
	s.dxgiLast = nil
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
	case 0xFFEB, 0xFFEC, 0xFFE7, 0xFFE8:
		s.win = down
	case 0xFFFF, 0xFF9F:
		// Ctrl+Alt+Del cannot be injected as keys; ask Winlogon instead.
		if s.ctrlDown() && (s.alt[0] || s.alt[1]) {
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
	shortcut := s.ctrlDown() || s.alt[0] || s.alt[1] || s.win
	// Text goes in as Unicode characters: independent of the keyboard
	// layout and the input method (a Chinese IME swallowed spaces and the
	// layout lookup dropped the Shift of capitals). Shortcuts and the space
	// bar keep virtual keys so Ctrl+C, Alt+F4 or a focused button still work.
	if (shortcut || r == ' ') && r <= 0xFFFF {
		if scan, _, _ := procVkKeyScanW.Call(uintptr(r)); int16(scan) != -1 && byte(scan) != 0xFF {
			sendVK(uint16(byte(scan)), false, down)
			return
		}
	}
	sendUnicode(r, down)
}

func (s *gdiScreen) ctrlDown() bool { return s.ctrl[0] || s.ctrl[1] }

func sendInput(inputs []keyboardInput) {
	if len(inputs) == 0 || unsafe.Sizeof(uintptr(0)) != 8 {
		return
	}
	procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
}

// sendUnicode types one character; code points above the BMP go as a
// UTF-16 surrogate pair.
func sendUnicode(r rune, down bool) {
	flags := uint32(keyUnicode)
	if !down {
		flags |= keyUp
	}
	var inputs []keyboardInput
	for _, unit := range utf16.Encode([]rune{r}) {
		inputs = append(inputs, keyboardInput{Type: inputKeyboard, Scan: unit, Flags: flags})
	}
	sendInput(inputs)
}

func sendVK(vk uint16, extended, down bool) {
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	flags := uint32(0)
	if extended {
		flags |= keyExtended
	}
	if !down {
		flags |= keyUp
	}
	sendInput([]keyboardInput{{Type: inputKeyboard, Vk: vk, Scan: uint16(scan), Flags: flags}})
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
