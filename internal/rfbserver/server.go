// Package rfbserver is a small RFB 3.8 (VNC) server that streams a local
// screen to noVNC. The Agent serves it in-process over the authenticated
// desktop tunnel, so it never listens on a socket and needs no third-party
// VNC installation; the security type is therefore None — authentication and
// authorization happen at the Panel before the tunnel exists.
package rfbserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"sync"
	"time"
)

// Frame is a top-down BGRA (blue, green, red, unused) snapshot of the screen.
type Frame struct {
	Width, Height int
	Pix           []byte
}

// Screen is the platform seam: capture plus input injection.
type Screen interface {
	Capture() (*Frame, error)
	Pointer(x, y int, buttons uint8)
	Key(keysym uint32, down bool)
	Close()
}

// Cursor is a pointer image: top-down BGRA pixels and a row-padded bit mask
// (most significant bit first, 1 = visible) as the RFB Cursor encoding sends.
type Cursor struct {
	Width, Height, HotX, HotY int
	Pix                       []byte
	Mask                      []byte
}

// CursorSource is optionally implemented by a Screen that can hand the
// pointer image to the client, which then draws it locally: the pointer
// keeps its real shape and moves without waiting for a frame.
type CursorSource interface {
	// SetCursorInFrame turns drawing the pointer into captured frames on or off.
	SetCursorInFrame(on bool)
	// Cursor returns the current pointer image when it changed since the
	// last call.
	Cursor() (*Cursor, bool)
}

const (
	encRaw         int32 = 0
	encTight       int32 = 7
	encDesktopSize int32 = -223
	encCursor      int32 = -239
	encQuality0    int32 = -32
	encQuality9    int32 = -23

	tile          = 64
	// 25 frames a second at most; a frame is captured only while the client
	// has an update request outstanding.
	frameInterval = 40 * time.Millisecond
)

type pixelFormat struct {
	bpp, depth             uint8
	bigEndian, trueColor   bool
	rmax, gmax, bmax       uint16
	rshift, gshift, bshift uint8
}

// serverFormat matches the BGRA capture layout so Raw needs no conversion
// until the client asks for something else.
var serverFormat = pixelFormat{bpp: 32, depth: 24, trueColor: true, rmax: 255, gmax: 255, bmax: 255, rshift: 16, gshift: 8, bshift: 0}

func (p pixelFormat) bytes() []byte {
	b := make([]byte, 16)
	b[0], b[1] = p.bpp, p.depth
	if p.bigEndian {
		b[2] = 1
	}
	if p.trueColor {
		b[3] = 1
	}
	binary.BigEndian.PutUint16(b[4:], p.rmax)
	binary.BigEndian.PutUint16(b[6:], p.gmax)
	binary.BigEndian.PutUint16(b[8:], p.bmax)
	b[10], b[11], b[12] = p.rshift, p.gshift, p.bshift
	return b
}

func parsePixelFormat(b []byte) pixelFormat {
	return pixelFormat{bpp: b[0], depth: b[1], bigEndian: b[2] != 0, trueColor: b[3] != 0, rmax: binary.BigEndian.Uint16(b[4:]), gmax: binary.BigEndian.Uint16(b[6:]), bmax: binary.BigEndian.Uint16(b[8:]), rshift: b[10], gshift: b[11], bshift: b[12]}
}

// tpixel reports whether Tight may send 3-byte RGB pixels for this format.
func (p pixelFormat) tpixel() bool {
	return p.trueColor && p.bpp == 32 && p.depth == 24 && p.rmax == 255 && p.gmax == 255 && p.bmax == 255
}

type state struct {
	mu          sync.Mutex
	format      pixelFormat
	tight       bool
	desktopSize bool
	cursor      bool
	quality     int
	pending     bool
	full        bool
}

// Serve runs one RFB session over conn until the client disconnects or ctx ends.
func Serve(ctx context.Context, conn net.Conn, screen Screen, name string) error {
	defer screen.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { <-ctx.Done(); _ = conn.Close() }()

	reader := bufio.NewReaderSize(conn, 32<<10)
	writer := bufio.NewWriterSize(conn, 256<<10)
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err := handshake(reader, writer); err != nil {
		return err
	}
	first, err := screen.Capture()
	if err != nil {
		return fmt.Errorf("capture screen: %w", err)
	}
	init := make([]byte, 4, 64)
	binary.BigEndian.PutUint16(init[0:], uint16(first.Width))
	binary.BigEndian.PutUint16(init[2:], uint16(first.Height))
	init = append(init, serverFormat.bytes()...)
	init = binary.BigEndian.AppendUint32(init, uint32(len(name)))
	init = append(init, name...)
	if _, err := writer.Write(init); err != nil {
		return err
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})

	st := &state{format: serverFormat, quality: 6}
	wake := make(chan struct{}, 1)
	readErr := make(chan error, 1)
	// Messages produced by the reader (clipboard replies) are written by this
	// goroutine only, so frame updates and cut-text never interleave.
	outbox := make(chan []byte, 8)
	clip := newClipSync(screen)
	go func() { readErr <- readClient(reader, st, screen, wake, outbox, clip) }()
	ticks := 0

	previous := first
	sentSize := [2]int{first.Width, first.Height}
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-readErr:
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		case msg := <-outbox:
			if _, err := writer.Write(msg); err != nil {
				return err
			}
			if err := writer.Flush(); err != nil {
				return err
			}
			continue
		case <-wake:
		case <-ticker.C:
			ticks++
			if clip != nil && ticks%25 == 0 {
				if msg := clip.poll(); msg != nil {
					if _, err := writer.Write(msg); err != nil {
						return err
					}
					if err := writer.Flush(); err != nil {
						return err
					}
				}
			}
		}
		st.mu.Lock()
		pending, full := st.pending, st.full
		format, tight, resize, quality, wantCursor := st.format, st.tight, st.desktopSize, st.quality, st.cursor
		st.mu.Unlock()
		if !pending {
			continue
		}
		current, err := screen.Capture()
		if err != nil {
			// A locked or switching desktop can fail transiently; keep the
			// client waiting rather than tearing the session down.
			continue
		}
		var rects []image.Rectangle
		var header []rectHeader
		if current.Width != sentSize[0] || current.Height != sentSize[1] {
			if !resize {
				return errors.New("screen resolution changed and the client cannot resize")
			}
			header = append(header, rectHeader{w: current.Width, h: current.Height, enc: encDesktopSize})
			sentSize = [2]int{current.Width, current.Height}
			full = true
		}
		if full || previous == nil || previous.Width != current.Width || previous.Height != current.Height {
			rects = []image.Rectangle{image.Rect(0, 0, current.Width, current.Height)}
		} else {
			rects = dirtyRects(previous, current)
		}
		var pointer *Cursor
		if source, ok := screen.(CursorSource); ok && wantCursor {
			if shape, changed := source.Cursor(); changed {
				pointer = shape
			}
		}
		if len(rects) == 0 && len(header) == 0 && pointer == nil {
			// Unchanged, but this capture is the baseline now: the screen
			// reuses the older of its two buffers for the next one.
			previous = current
			continue
		}
		st.mu.Lock()
		st.pending, st.full = false, false
		st.mu.Unlock()
		if err := writeUpdate(writer, current, header, pointer, rects, format, tight, quality); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
		previous = current
	}
}

type rectHeader struct {
	x, y, w, h int
	enc        int32
}

func handshake(reader *bufio.Reader, writer *bufio.Writer) error {
	if _, err := writer.WriteString("RFB 003.008\n"); err != nil {
		return err
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	version := make([]byte, 12)
	if _, err := io.ReadFull(reader, version); err != nil {
		return err
	}
	if !bytes.HasPrefix(version, []byte("RFB 003.")) {
		return errors.New("unsupported RFB client")
	}
	minor := string(version[8:11])
	if minor == "003" {
		// RFB 3.3: the server picks the security type (None) outright.
		_, err := writer.Write([]byte{0, 0, 0, 1})
		if err != nil {
			return err
		}
	} else {
		if _, err := writer.Write([]byte{1, 1}); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
		choice, err := reader.ReadByte()
		if err != nil {
			return err
		}
		if choice != 1 {
			return errors.New("client rejected security type None")
		}
		if minor >= "008" {
			if _, err := writer.Write([]byte{0, 0, 0, 0}); err != nil {
				return err
			}
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	_, err := reader.ReadByte() // ClientInit shared flag
	return err
}

func readClient(reader *bufio.Reader, st *state, screen Screen, wake chan<- struct{}, outbox chan<- []byte, clip *clipSync) error {
	notify := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	buffer := make([]byte, 20)
	for {
		kind, err := reader.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case 0: // SetPixelFormat
			if _, err := io.ReadFull(reader, buffer[:19]); err != nil {
				return err
			}
			format := parsePixelFormat(buffer[3:19])
			if !format.trueColor || (format.bpp != 8 && format.bpp != 16 && format.bpp != 32) {
				return errors.New("only true-colour pixel formats are supported")
			}
			st.mu.Lock()
			st.format, st.full = format, true
			st.mu.Unlock()
		case 2: // SetEncodings
			if _, err := io.ReadFull(reader, buffer[:3]); err != nil {
				return err
			}
			count := int(binary.BigEndian.Uint16(buffer[1:3]))
			tight, resize, cursor, quality := false, false, false, 6
			for i := 0; i < count; i++ {
				if _, err := io.ReadFull(reader, buffer[:4]); err != nil {
					return err
				}
				switch enc := int32(binary.BigEndian.Uint32(buffer[:4])); {
				case enc == encTight:
					tight = true
				case enc == encDesktopSize:
					resize = true
				case enc == encCursor:
					cursor = true
				case enc >= encQuality0 && enc <= encQuality9:
					quality = int(enc - encQuality0)
				case enc == encExtendedClipboard && clip != nil:
					clip.mu.Lock()
					first := !clip.extended
					clip.extended = true
					clip.mu.Unlock()
					if first {
						outbox <- capsMessage()
					}
				}
			}
			st.mu.Lock()
			st.tight, st.desktopSize, st.cursor, st.quality = tight, resize, cursor, quality
			if source, ok := screen.(CursorSource); ok {
				source.SetCursorInFrame(!cursor)
			}
			st.mu.Unlock()
		case 3: // FramebufferUpdateRequest
			if _, err := io.ReadFull(reader, buffer[:9]); err != nil {
				return err
			}
			st.mu.Lock()
			st.pending = true
			if buffer[0] == 0 {
				st.full = true
			}
			st.mu.Unlock()
			notify()
		case 4: // KeyEvent
			if _, err := io.ReadFull(reader, buffer[:7]); err != nil {
				return err
			}
			screen.Key(binary.BigEndian.Uint32(buffer[3:7]), buffer[0] != 0)
		case 5: // PointerEvent
			if _, err := io.ReadFull(reader, buffer[:5]); err != nil {
				return err
			}
			screen.Pointer(int(binary.BigEndian.Uint16(buffer[1:3])), int(binary.BigEndian.Uint16(buffer[3:5])), buffer[0])
			notify()
		case 6: // ClientCutText
			if _, err := io.ReadFull(reader, buffer[:7]); err != nil {
				return err
			}
			length := int64(int32(binary.BigEndian.Uint32(buffer[3:7])))
			extended := length < 0
			if extended {
				length = -length
			}
			if length > maxClipboard+1024 {
				return errors.New("clipboard payload too large")
			}
			payload := make([]byte, length)
			if _, err := io.ReadFull(reader, payload); err != nil {
				return err
			}
			if clip == nil {
				continue
			}
			if !extended {
				runes := make([]rune, len(payload))
				for i, b := range payload {
					runes[i] = rune(b)
				}
				clip.setFromClient(string(runes))
				continue
			}
			// The message has been read in full, so a clipboard payload the
			// server cannot use is skipped; it must never end the session.
			reply, err := clip.handleExtended(payload)
			if err == nil && reply != nil {
				outbox <- reply
			}
		default:
			return fmt.Errorf("unsupported RFB client message %d", kind)
		}
	}
}

// dirtyRects compares tile rows and merges horizontally adjacent changed
// tiles into strips, which keeps the number of JPEG rectangles small.
func dirtyRects(previous, current *Frame) []image.Rectangle {
	stride := current.Width * 4
	var rects []image.Rectangle
	for ty := 0; ty < current.Height; ty += tile {
		bottom := min(ty+tile, current.Height)
		start := -1
		for tx := 0; tx <= current.Width; tx += tile {
			changed := false
			if tx < current.Width {
				right := min(tx+tile, current.Width)
				for y := ty; y < bottom && !changed; y++ {
					offset := y*stride + tx*4
					end := y*stride + right*4
					changed = !bytes.Equal(previous.Pix[offset:end], current.Pix[offset:end])
				}
			}
			if changed && start < 0 {
				start = tx
			}
			if !changed && start >= 0 {
				rects = append(rects, image.Rect(start, ty, min(tx, current.Width), bottom))
				start = -1
			}
		}
	}
	return rects
}

func writeUpdate(w *bufio.Writer, frame *Frame, headers []rectHeader, pointer *Cursor, rects []image.Rectangle, format pixelFormat, tight bool, quality int) error {
	count := len(headers) + len(rects)
	if pointer != nil {
		count++
	}
	head := []byte{0, 0, 0, 0}
	binary.BigEndian.PutUint16(head[2:], uint16(count))
	if _, err := w.Write(head); err != nil {
		return err
	}
	for _, h := range headers {
		if err := writeRectHeader(w, h); err != nil {
			return err
		}
	}
	if pointer != nil {
		if err := writeCursor(w, pointer, format); err != nil {
			return err
		}
	}
	for _, r := range rects {
		var err error
		if tight {
			err = writeTight(w, frame, r, format, quality)
		} else {
			err = writeRaw(w, frame, r, format)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// writeCursor sends the pointer image (RFB Cursor pseudo-encoding): pixels
// in the client's format, then the visibility bit mask.
func writeCursor(w *bufio.Writer, c *Cursor, format pixelFormat) error {
	if err := writeRectHeader(w, rectHeader{x: c.HotX, y: c.HotY, w: c.Width, h: c.Height, enc: encCursor}); err != nil {
		return err
	}
	bpp := int(format.bpp) / 8
	pixels := make([]byte, c.Width*c.Height*bpp)
	for i := 0; i < c.Width*c.Height; i++ {
		b, g, red := uint32(c.Pix[i*4]), uint32(c.Pix[i*4+1]), uint32(c.Pix[i*4+2])
		value := (red*uint32(format.rmax)/255)<<format.rshift | (g*uint32(format.gmax)/255)<<format.gshift | (b*uint32(format.bmax)/255)<<format.bshift
		putPixel(pixels[i*bpp:], value, bpp, format.bigEndian)
	}
	if _, err := w.Write(pixels); err != nil {
		return err
	}
	_, err := w.Write(c.Mask)
	return err
}

func writeRectHeader(w io.Writer, h rectHeader) error {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b[0:], uint16(h.x))
	binary.BigEndian.PutUint16(b[2:], uint16(h.y))
	binary.BigEndian.PutUint16(b[4:], uint16(h.w))
	binary.BigEndian.PutUint16(b[6:], uint16(h.h))
	binary.BigEndian.PutUint32(b[8:], uint32(h.enc))
	_, err := w.Write(b)
	return err
}

func header(r image.Rectangle, enc int32) rectHeader {
	return rectHeader{x: r.Min.X, y: r.Min.Y, w: r.Dx(), h: r.Dy(), enc: enc}
}

func writeRaw(w *bufio.Writer, frame *Frame, r image.Rectangle, format pixelFormat) error {
	if err := writeRectHeader(w, header(r, encRaw)); err != nil {
		return err
	}
	bpp := int(format.bpp) / 8
	row := make([]byte, r.Dx()*bpp)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := frame.Pix[(y*frame.Width+r.Min.X)*4:]
		for x := 0; x < r.Dx(); x++ {
			b, g, red := uint32(src[x*4]), uint32(src[x*4+1]), uint32(src[x*4+2])
			value := (red*uint32(format.rmax)/255)<<format.rshift | (g*uint32(format.gmax)/255)<<format.gshift | (b*uint32(format.bmax)/255)<<format.bshift
			putPixel(row[x*bpp:], value, bpp, format.bigEndian)
		}
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}

func putPixel(dst []byte, value uint32, size int, bigEndian bool) {
	switch size {
	case 1:
		dst[0] = byte(value)
	case 2:
		if bigEndian {
			binary.BigEndian.PutUint16(dst, uint16(value))
		} else {
			binary.LittleEndian.PutUint16(dst, uint16(value))
		}
	default:
		if bigEndian {
			binary.BigEndian.PutUint32(dst, value)
		} else {
			binary.LittleEndian.PutUint32(dst, value)
		}
	}
}

// writeTight sends a solid fill when the area is one colour, otherwise JPEG.
func writeTight(w *bufio.Writer, frame *Frame, r image.Rectangle, format pixelFormat, quality int) error {
	if err := writeRectHeader(w, header(r, encTight)); err != nil {
		return err
	}
	if format.tpixel() {
		if color, solid := solidColor(frame, r); solid {
			_, err := w.Write([]byte{0x80, color[2], color[1], color[0]})
			return err
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		src := frame.Pix[((r.Min.Y+y)*frame.Width+r.Min.X)*4:]
		dst := img.Pix[y*img.Stride:]
		for x := 0; x < r.Dx(); x++ {
			dst[x*4], dst[x*4+1], dst[x*4+2], dst[x*4+3] = src[x*4+2], src[x*4+1], src[x*4], 255
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 35 + quality*6}); err != nil {
		return err
	}
	if _, err := w.Write(append([]byte{0x90}, compactLength(encoded.Len())...)); err != nil {
		return err
	}
	_, err := w.Write(encoded.Bytes())
	return err
}

func solidColor(frame *Frame, r image.Rectangle) ([3]byte, bool) {
	first := frame.Pix[(r.Min.Y*frame.Width+r.Min.X)*4:]
	color := [3]byte{first[0], first[1], first[2]}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := frame.Pix[(y*frame.Width+r.Min.X)*4 : (y*frame.Width+r.Max.X)*4]
		for x := 0; x < len(row); x += 4 {
			if row[x] != color[0] || row[x+1] != color[1] || row[x+2] != color[2] {
				return color, false
			}
		}
	}
	return color, true
}

func compactLength(n int) []byte {
	out := []byte{byte(n & 0x7f)}
	if n > 0x7f {
		out[0] |= 0x80
		out = append(out, byte((n>>7)&0x7f))
		if n > 0x3fff {
			out[1] |= 0x80
			out = append(out, byte((n>>14)&0xff))
		}
	}
	return out
}
