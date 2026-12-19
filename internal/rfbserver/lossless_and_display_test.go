package rfbserver

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func readCompactLength(r *bytes.Reader) (int, error) {
	b0, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	n := int(b0 & 0x7f)
	if b0&0x80 == 0 {
		return n, nil
	}
	b1, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	n |= int(b1&0x7f) << 7
	if b1&0x80 == 0 {
		return n, nil
	}
	b2, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	n |= int(b2) << 14
	return n, nil
}

func TestWriteTightUsesLosslessBasicZlibForTextTilesAndUltraQuality(t *testing.T) {
	// Create a 32x16 text-like tile with 3 distinct crisp colors (dark bg,
	// white text, blue accent).
	w, h := 32, 16
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			switch {
			case y == 4 && x%2 == 0:
				pix[off], pix[off+1], pix[off+2] = 0xFF, 0xFF, 0xFF // white
			case y == 8 && x < 10:
				pix[off], pix[off+1], pix[off+2] = 0xE8, 0x80, 0x20 // BGRA accent
			default:
				pix[off], pix[off+1], pix[off+2] = 0x1E, 0x1E, 0x1E // dark bg
			}
			pix[off+3] = 0xFF
		}
	}
	frame := &Frame{Width: w, Height: h, Pix: pix}

	var buf bytes.Buffer
	bw := bufio.NewWriter(&buf)
	if err := writeTight(bw, frame, image.Rect(0, 0, w, h), serverFormat, 6); err != nil {
		t.Fatalf("writeTight failed: %v", err)
	}
	_ = bw.Flush()

	raw := buf.Bytes()
	if len(raw) < 14 {
		t.Fatalf("tight output too short: %d", len(raw))
	}
	// Skip 12-byte rect header; control byte must be 0x01 (Basic CopyFilter + reset stream 0).
	if raw[12] != 0x01 {
		t.Fatalf("expected lossless Tight Basic control byte 0x01, got 0x%02x", raw[12])
	}
	reader := bytes.NewReader(raw[13:])
	compLen, err := readCompactLength(reader)
	if err != nil {
		t.Fatalf("readCompactLength failed: %v", err)
	}
	comp := make([]byte, compLen)
	if _, err := io.ReadFull(reader, comp); err != nil {
		t.Fatalf("read compressed payload failed: %v", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(comp))
	if err != nil {
		t.Fatalf("zlib.NewReader failed: %v", err)
	}
	defer zr.Close()
	decoded, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("zlib inflate failed: %v", err)
	}
	if len(decoded) != w*h*3 {
		t.Fatalf("decoded RGB length = %d, want %d", len(decoded), w*h*3)
	}
	// Verify pixel (0, 8) kept exact lossless RGB (R=0x20, G=0x80, B=0xE8).
	idx := (8*w + 0) * 3
	if decoded[idx] != 0x20 || decoded[idx+1] != 0x80 || decoded[idx+2] != 0xE8 {
		t.Fatalf("lossless RGB mismatch at (0,8): got (%02x,%02x,%02x)", decoded[idx], decoded[idx+1], decoded[idx+2])
	}
}

func TestWriteTightUsesJPEGForHighColorPhotoAtBalancedQuality(t *testing.T) {
	// Create a 32x32 gradient with >64 distinct colors.
	w, h := 32, 32
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			pix[off] = byte(x * 8)
			pix[off+1] = byte(y * 8)
			pix[off+2] = byte((x + y) * 4)
			pix[off+3] = 0xFF
		}
	}
	frame := &Frame{Width: w, Height: h, Pix: pix}

	// Balanced (quality=6) picks JPEG (0x90) for photographic gradients.
	var balanced bytes.Buffer
	bw := bufio.NewWriter(&balanced)
	if err := writeTight(bw, frame, image.Rect(0, 0, w, h), serverFormat, 6); err != nil {
		t.Fatalf("writeTight(balanced) failed: %v", err)
	}
	_ = bw.Flush()
	if balanced.Bytes()[12] != 0x90 {
		t.Fatalf("expected JPEG (0x90) for high-color gradient at quality=6, got 0x%02x", balanced.Bytes()[12])
	}

	// Ultra (quality=9) always picks lossless Tight Basic (0x01).
	var ultra bytes.Buffer
	uw := bufio.NewWriter(&ultra)
	if err := writeTight(uw, frame, image.Rect(0, 0, w, h), serverFormat, 9); err != nil {
		t.Fatalf("writeTight(ultra) failed: %v", err)
	}
	_ = uw.Flush()
	if ultra.Bytes()[12] != 0x01 {
		t.Fatalf("expected lossless (0x01) at quality=9, got 0x%02x", ultra.Bytes()[12])
	}
}

type multiDisplayFakeScreen struct {
	mu       sync.Mutex
	active   int
	displays []DisplayInfo
	selected chan int
}

func (m *multiDisplayFakeScreen) Capture() (*Frame, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, h := 64, 32
	if m.active >= 0 && m.active < len(m.displays) {
		w, h = m.displays[m.active].Width, m.displays[m.active].Height
	}
	return &Frame{Width: w, Height: h, Pix: make([]byte, w*h*4)}, nil
}

func (m *multiDisplayFakeScreen) Pointer(int, int, uint8) {}
func (m *multiDisplayFakeScreen) Key(uint32, bool)        {}
func (m *multiDisplayFakeScreen) Close()                  {}
func (m *multiDisplayFakeScreen) Displays() []DisplayInfo { return m.displays }
func (m *multiDisplayFakeScreen) ActiveDisplay() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}
func (m *multiDisplayFakeScreen) SelectDisplay(index int) int {
	m.mu.Lock()
	if index < 0 || index >= len(m.displays) {
		index = -1
	}
	m.active = index
	m.mu.Unlock()
	select {
	case m.selected <- index:
	default:
	}
	return index
}

func TestSwitchDisplayKeysymCyclesDisplays(t *testing.T) {
	screen := &multiDisplayFakeScreen{
		active: -1,
		displays: []DisplayInfo{
			{Index: 0, Width: 32, Height: 32, Primary: true},
			{Index: 1, X: 32, Width: 48, Height: 32},
		},
		selected: make(chan int, 4),
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() { _ = Serve(ctx, serverConn, screen, "multi-test") }()

	// RFB 3.8 handshake (security None).
	_ = clientConn.SetDeadline(time.Now().Add(3 * time.Second))
	ver := make([]byte, 12)
	if _, err := io.ReadFull(clientConn, ver); err != nil {
		t.Fatalf("read version: %v", err)
	}
	_, _ = clientConn.Write([]byte("RFB 003.008\n"))
	secTypes := make([]byte, 2)
	_, _ = io.ReadFull(clientConn, secTypes)
	_, _ = clientConn.Write([]byte{1})
	secRes := make([]byte, 4)
	_, _ = io.ReadFull(clientConn, secRes)
	_, _ = clientConn.Write([]byte{1}) // ClientInit
	serverInitHead := make([]byte, 24)
	_, _ = io.ReadFull(clientConn, serverInitHead)
	nameLen := binary.BigEndian.Uint32(serverInitHead[20:24])
	_, _ = io.ReadFull(clientConn, make([]byte, nameLen))

	// Advertise DesktopSize so resolution changes are permitted.
	encMsg := []byte{2, 0, 0, 1}
	desktopSizeEnc := encDesktopSize
	encMsg = binary.BigEndian.AppendUint32(encMsg, uint32(desktopSizeEnc))
	_, _ = clientConn.Write(encMsg)

	sendSwitch := func() int {
		msg := []byte{4, 1, 0, 0}
		msg = binary.BigEndian.AppendUint32(msg, keysymSwitchDisplay)
		_, _ = clientConn.Write(msg)
		select {
		case idx := <-screen.selected:
			return idx
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for display switch")
			return -99
		}
	}

	if got := sendSwitch(); got != 0 {
		t.Fatalf("first switch selected %d, want 0", got)
	}
	if got := sendSwitch(); got != 1 {
		t.Fatalf("second switch selected %d, want 1", got)
	}
	if got := sendSwitch(); got != -1 {
		t.Fatalf("third switch selected %d, want -1 (all monitors)", got)
	}
}
