package rfbserver

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type fakeScreen struct {
	mu      sync.Mutex
	frame   *Frame
	pointer [3]int
	keys    []uint32
}

func newFake(w, h int) *fakeScreen {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+1], pix[i+2] = 0x20, 0x40, 0x80
	}
	return &fakeScreen{frame: &Frame{Width: w, Height: h, Pix: pix}}
}

func (f *fakeScreen) Capture() (*Frame, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copyPix := append([]byte(nil), f.frame.Pix...)
	return &Frame{Width: f.frame.Width, Height: f.frame.Height, Pix: copyPix}, nil
}
func (f *fakeScreen) Pointer(x, y int, b uint8) {
	f.mu.Lock()
	f.pointer = [3]int{x, y, int(b)}
	f.mu.Unlock()
}
func (f *fakeScreen) Key(k uint32, down bool) {
	f.mu.Lock()
	if down {
		f.keys = append(f.keys, k)
	}
	f.mu.Unlock()
}
func (f *fakeScreen) Close() {}

func (f *fakeScreen) paint(x0, y0, x1, y1 int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*f.frame.Width + x) * 4
			f.frame.Pix[i], f.frame.Pix[i+1], f.frame.Pix[i+2] = byte(x), byte(y), byte(x^y)
		}
	}
}

func readRect(t *testing.T, r *bufio.Reader) (image.Rectangle, int32, []byte) {
	t.Helper()
	h := make([]byte, 12)
	if _, err := io.ReadFull(r, h); err != nil {
		t.Fatal(err)
	}
	x, y := int(binary.BigEndian.Uint16(h)), int(binary.BigEndian.Uint16(h[2:]))
	w, hh := int(binary.BigEndian.Uint16(h[4:])), int(binary.BigEndian.Uint16(h[6:]))
	enc := int32(binary.BigEndian.Uint32(h[8:]))
	rect := image.Rect(x, y, x+w, y+hh)
	switch enc {
	case encTight:
		control, _ := r.ReadByte()
		if control == 0x80 {
			body := make([]byte, 3)
			io.ReadFull(r, body)
			return rect, enc, append([]byte{control}, body...)
		}
		if control == 0x00 && w*hh*3 < 12 {
			body := make([]byte, w*hh*3)
			if _, err := io.ReadFull(r, body); err != nil {
				t.Fatal(err)
			}
			return rect, enc, append([]byte{control}, body...)
		}
		if control != 0x90 && control != 0x01 {
			t.Fatalf("unexpected tight control %x", control)
		}
		n, shift := 0, 0
		for i := 0; i < 3; i++ {
			b, _ := r.ReadByte()
			if i == 2 {
				n |= int(b) << shift
				break
			}
			n |= int(b&0x7f) << shift
			shift += 7
			if b&0x80 == 0 {
				break
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatal(err)
		}
		return rect, enc, append([]byte{control}, body...)
	case encRaw:
		body := make([]byte, w*hh*4)
		io.ReadFull(r, body)
		return rect, enc, body
	}
	return rect, enc, nil
}

func TestServeTightFullAndIncremental(t *testing.T) {
	screen := newFake(200, 130)
	server, client := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, server, screen, "test") }()

	r := bufio.NewReader(client)
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	version := make([]byte, 12)
	io.ReadFull(r, version)
	if string(version) != "RFB 003.008\n" {
		t.Fatalf("version %q", version)
	}
	client.Write([]byte("RFB 003.008\n"))
	sec := make([]byte, 2)
	io.ReadFull(r, sec)
	if sec[0] != 1 || sec[1] != 1 {
		t.Fatalf("security %v", sec)
	}
	client.Write([]byte{1})
	result := make([]byte, 4)
	io.ReadFull(r, result)
	client.Write([]byte{1})
	init := make([]byte, 24)
	io.ReadFull(r, init)
	if binary.BigEndian.Uint16(init) != 200 || binary.BigEndian.Uint16(init[2:]) != 130 {
		t.Fatalf("size %v", init[:4])
	}
	name := make([]byte, binary.BigEndian.Uint32(init[20:]))
	io.ReadFull(r, name)

	// noVNC-style pixel format (RGBA in memory) and encodings: Tight + quality 7 + DesktopSize.
	pf := pixelFormat{bpp: 32, depth: 24, trueColor: true, rmax: 255, gmax: 255, bmax: 255, rshift: 0, gshift: 8, bshift: 16}
	client.Write(append([]byte{0, 0, 0, 0}, pf.bytes()...))
	enc := []byte{2, 0, 0, 3}
	for _, e := range []int32{encTight, encQuality0 + 7, encDesktopSize} {
		enc = binary.BigEndian.AppendUint32(enc, uint32(e))
	}
	client.Write(enc)
	client.Write([]byte{3, 0, 0, 0, 0, 0, 0, 200, 0, 130})

	head := make([]byte, 4)
	io.ReadFull(r, head)
	if n := binary.BigEndian.Uint16(head[2:]); n != 1 {
		t.Fatalf("full update rects = %d", n)
	}
	rect, encoding, body := readRect(t, r)
	if rect != image.Rect(0, 0, 200, 130) || encoding != encTight || body[0] != 0x80 || body[1] != 0x80 || body[2] != 0x40 || body[3] != 0x20 {
		t.Fatalf("full update %v %d %x", rect, encoding, body[:4])
	}

	screen.paint(70, 10, 140, 20)
	client.Write([]byte{3, 1, 0, 0, 0, 0, 0, 200, 0, 130})
	io.ReadFull(r, head)
	n := int(binary.BigEndian.Uint16(head[2:]))
	if n != 1 {
		t.Fatalf("incremental rects = %d", n)
	}
	rect, _, body = readRect(t, r)
	if rect != image.Rect(64, 0, 192, 64) || body[0] != 0x90 || body[1] != 0xFF || body[2] != 0xD8 {
		t.Fatalf("incremental rect %v control %x", rect, body[:3])
	}

	client.Write([]byte{5, 1, 0, 12, 0, 34})
	client.Write([]byte{4, 1, 0, 0, 0, 0, 0, 'a'})
	time.Sleep(100 * time.Millisecond)
	screen.mu.Lock()
	pointer, keys := screen.pointer, screen.keys
	screen.mu.Unlock()
	if pointer != [3]int{12, 34, 1} || len(keys) != 1 || keys[0] != 'a' {
		t.Fatalf("input pointer=%v keys=%v", pointer, keys)
	}
	client.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop after client close")
	}
}

func TestCompactLength(t *testing.T) {
	for n, want := range map[int][]byte{5: {5}, 200: {0xC8, 0x01}, 20000: {0xA0, 0x9C, 0x01}} {
		got := compactLength(n)
		if string(got) != string(want) {
			t.Fatalf("compactLength(%d)=%x want %x", n, got, want)
		}
	}
}
