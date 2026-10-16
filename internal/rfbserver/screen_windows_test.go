//go:build windows

package rfbserver

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestCaptureInteractiveScreen runs only when the test process owns an
// interactive desktop; set RFB_CAPTURE_OUT to save the frame as PNG.
func TestCaptureInteractiveScreen(t *testing.T) {
	screen, err := NewScreen()
	if err != nil {
		t.Skip(err)
	}
	defer screen.Close()
	frame, err := screen.Capture()
	if err != nil {
		t.Skip(err)
	}
	if frame.Width <= 0 || len(frame.Pix) != frame.Width*frame.Height*4 {
		t.Fatalf("frame %dx%d with %d bytes", frame.Width, frame.Height, len(frame.Pix))
	}
	nonBlack := 0
	for i := 0; i < len(frame.Pix); i += 4 * 97 {
		if frame.Pix[i]|frame.Pix[i+1]|frame.Pix[i+2] != 0 {
			nonBlack++
		}
	}
	t.Logf("captured %dx%d, %d sampled non-black pixels", frame.Width, frame.Height, nonBlack)
	if out := os.Getenv("RFB_CAPTURE_OUT"); out != "" {
		img := image.NewRGBA(image.Rect(0, 0, frame.Width, frame.Height))
		for i := 0; i < len(frame.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = frame.Pix[i+2], frame.Pix[i+1], frame.Pix[i], 255
		}
		file, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, img); err != nil {
			t.Fatal(err)
		}
	}
}

// TestClipboardRoundTrip touches the real clipboard, so it only runs with
// RFB_CLIPBOARD_TEST=1 and restores the previous text afterwards.
func TestClipboardRoundTrip(t *testing.T) {
	if os.Getenv("RFB_CLIPBOARD_TEST") != "1" {
		t.Skip("set RFB_CLIPBOARD_TEST=1")
	}
	screen := &gdiScreen{}
	before, seq, ok := screen.Clipboard()
	if !ok {
		t.Skip("clipboard unavailable")
	}
	defer screen.SetClipboard(before)
	want := "远程桌面剪贴板 roundtrip ✓"
	screen.SetClipboard(want)
	got, next, ok := screen.Clipboard()
	if !ok || got != want || next == seq {
		t.Fatalf("clipboard got %q seq %d→%d ok=%v", got, seq, next, ok)
	}
}

// TestFollowingScreen captures through the desktop-following thread twice
// and closes it; calls after Close must not block.
func TestFollowingScreen(t *testing.T) {
	screen, err := NewFollowingScreen()
	if err != nil {
		t.Skip(err)
	}
	for i := 0; i < 2; i++ {
		frame, err := screen.Capture()
		if err != nil {
			t.Skip(err)
		}
		if frame.Width <= 0 || len(frame.Pix) != frame.Width*frame.Height*4 {
			t.Fatalf("frame %dx%d with %d bytes", frame.Width, frame.Height, len(frame.Pix))
		}
		t.Logf("capture %d: %dx%d on %q", i, frame.Width, frame.Height, screen.(*followScreen).name)
	}
	screen.Close()
	if _, err := screen.Capture(); err == nil {
		t.Fatal("capture after close succeeded")
	}
	screen.Key(0x61, true)
}

// TestLiveFollowingSession drives a real session on this desktop: full
// frame, a 3-pixel pointer move that must reach the system cursor, and an
// incremental update afterwards. It moves the mouse, so it only runs with
// RFB_LIVE_TEST=1.
func TestLiveFollowingSession(t *testing.T) {
	if os.Getenv("RFB_LIVE_TEST") != "1" {
		t.Skip("set RFB_LIVE_TEST=1")
	}
	screen, err := NewFollowingScreen()
	if err != nil {
		t.Skip(err)
	}
	server, client := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), server, screen, "live") }()
	r := bufio.NewReaderSize(client, 1<<20)
	_ = client.SetDeadline(time.Now().Add(20 * time.Second))
	version := make([]byte, 12)
	io.ReadFull(r, version)
	client.Write([]byte("RFB 003.008\n"))
	io.ReadFull(r, make([]byte, 2))
	client.Write([]byte{1})
	io.ReadFull(r, make([]byte, 4))
	client.Write([]byte{1})
	init := make([]byte, 24)
	io.ReadFull(r, init)
	w, h := binary.BigEndian.Uint16(init), binary.BigEndian.Uint16(init[2:])
	io.ReadFull(r, make([]byte, binary.BigEndian.Uint32(init[20:])))
	encodings := []byte{2, 0, 0, 2, 0, 0, 0, 0} // Raw and the Cursor pseudo-encoding
	cursorEncoding := encCursor
	encodings = binary.BigEndian.AppendUint32(encodings, uint32(cursorEncoding))
	client.Write(encodings)
	cursors := 0
	request := func(incremental byte) {
		msg := []byte{3, incremental, 0, 0, 0, 0}
		msg = binary.BigEndian.AppendUint16(msg, w)
		msg = binary.BigEndian.AppendUint16(msg, h)
		client.Write(msg)
	}
	readUpdate := func() int {
		head := make([]byte, 4)
		if _, err := io.ReadFull(r, head); err != nil {
			t.Fatal(err)
		}
		n := int(binary.BigEndian.Uint16(head[2:]))
		for i := 0; i < n; i++ {
			rect := make([]byte, 12)
			io.ReadFull(r, rect)
			rw, rh := binary.BigEndian.Uint16(rect[4:]), binary.BigEndian.Uint16(rect[6:])
			switch int32(binary.BigEndian.Uint32(rect[8:])) {
			case encRaw:
				io.ReadFull(r, make([]byte, int(rw)*int(rh)*4))
			case encCursor:
				io.ReadFull(r, make([]byte, int(rw)*int(rh)*4))
				mask := make([]byte, (int(rw)+7)/8*int(rh))
				io.ReadFull(r, mask)
				visible := 0
				for _, b := range mask {
					for ; b != 0; b &= b - 1 {
						visible++
					}
				}
				t.Logf("cursor %dx%d hotspot %d,%d, %d visible pixels", rw, rh, binary.BigEndian.Uint16(rect), binary.BigEndian.Uint16(rect[2:]), visible)
				if os.Getenv("RFB_CURSOR_DUMP") == "1" {
					rowBytes := (int(rw) + 7) / 8
					for y := 0; y < int(rh); y++ {
						line := make([]byte, rw)
						for x := range line {
							line[x] = '.'
							if mask[y*rowBytes+x/8]&(0x80>>(x%8)) != 0 {
								line[x] = '#'
							}
						}
						t.Log(string(line))
					}
				}
				cursors++
			}
		}
		return n
	}
	start := time.Now()
	request(0)
	t.Logf("full frame %dx%d, %d rects in %v", w, h, readUpdate(), time.Since(start))

	var before, after struct{ X, Y int32 }
	getCursor := user32.NewProc("GetCursorPos")
	getCursor.Call(uintptr(unsafe.Pointer(&before)))
	move := func(x, y int32) {
		msg := []byte{5, 0}
		msg = binary.BigEndian.AppendUint16(msg, uint16(x))
		msg = binary.BigEndian.AppendUint16(msg, uint16(y))
		client.Write(msg)
	}
	move(before.X+3, before.Y)
	time.Sleep(200 * time.Millisecond)
	getCursor.Call(uintptr(unsafe.Pointer(&after)))
	start = time.Now()
	request(1)
	rects := readUpdate()
	t.Logf("cursor %v -> %v; incremental update with %d rects after %v", before, after, rects, time.Since(start))
	move(before.X, before.Y)
	if cursors == 0 {
		t.Errorf("no cursor shape was sent")
	}
	if after.X != before.X+3 {
		t.Errorf("pointer input did not reach the cursor")
	}
	client.Close()
	<-done
}

// TestLiveTyping types mixed text into a PowerShell prompt it opens and
// reads back what arrived. It takes the keyboard focus, so it only runs with
// RFB_TYPE_TEST=1.
func TestLiveTyping(t *testing.T) {
	if os.Getenv("RFB_TYPE_TEST") != "1" {
		t.Skip("set RFB_TYPE_TEST=1")
	}
	out := filepath.Join(t.TempDir(), "typed.txt")
	title := "SP-TYPE-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	script := "$host.UI.RawUI.WindowTitle='" + title + "'; $l = Read-Host 'typing test'; Set-Content -LiteralPath '" + out + "' -Value $l -Encoding UTF8"
	cmd := exec.Command("powershell.exe", "-NoProfile", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} // CREATE_NEW_CONSOLE
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	findWindow := user32.NewProc("FindWindowW")
	setForeground := user32.NewProc("SetForegroundWindow")
	var hwnd uintptr
	for i := 0; i < 50 && hwnd == 0; i++ {
		time.Sleep(100 * time.Millisecond)
		hwnd, _, _ = findWindow.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(title))))
	}
	if hwnd == 0 {
		t.Skip("test window not found")
	}
	screen := &gdiScreen{}
	// A synthetic Alt press lets this process move the foreground window.
	sendVK(0x12, false, true)
	sendVK(0x12, false, false)
	setForeground.Call(hwnd)
	time.Sleep(500 * time.Millisecond)
	want := "Remote-Type 测试 OK é 123 ABC xyz"
	for _, r := range want {
		keysym := uint32(r)
		if r > 0xFF {
			keysym = 0x01000000 + uint32(r)
		}
		screen.Key(keysym, true)
		screen.Key(keysym, false)
	}
	screen.Key(0xFF0D, true)
	screen.Key(0xFF0D, false)
	for i := 0; i < 50; i++ {
		if data, err := os.ReadFile(out); err == nil {
			got := strings.TrimSpace(strings.TrimPrefix(string(data), string(rune(0xFEFF))))
			if got != want {
				t.Fatalf("typed %q, want %q", got, want)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("nothing arrived")
}
