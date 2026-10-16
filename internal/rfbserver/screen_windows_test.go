//go:build windows

package rfbserver

import (
	"image"
	"image/png"
	"os"
	"testing"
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
