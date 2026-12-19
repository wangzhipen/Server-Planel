// Package rfbserver is a small RFB 3.8 (VNC) server that streams a local
// screen to noVNC. The Agent serves it in-process over the authenticated
// desktop tunnel, so it never listens on a socket and needs no third-party
// VNC installation; the security type is therefore None — authentication and
// authorization happen at the Panel before the tunnel exists.
package rfbserver

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"runtime"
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

// FrameRateSource reports the physical display cadence. High-refresh screens
// may request up to 120 updates/s; repeating a 60Hz image is not 120 real FPS.
type FrameRateSource interface{ FrameRate() int }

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

// DisplayInfo describes one physical monitor on a multi-monitor host.
type DisplayInfo struct {
	Index   int
	X, Y    int
	Width   int
	Height  int
	Primary bool
}

// DisplaySelector is optionally implemented by a Screen that supports switching
// between individual monitors and the combined virtual desktop (-1).
type DisplaySelector interface {
	Displays() []DisplayInfo
	ActiveDisplay() int
	SelectDisplay(index int) int
}

const (
	encRaw         int32 = 0
	encTight       int32 = 7
	encDesktopSize int32 = -223
	encCursor      int32 = -239
	encQuality0    int32 = -32
	encQuality9    int32 = -23
	encContinuous  int32 = -313
	encFence       int32 = -312

	// keysymSwitchDisplay is the standard X11 XF86Display keysym. Clients can
	// send it to cycle active displays on multi-monitor Windows hosts without
	// requiring an out-of-band control channel.
	keysymSwitchDisplay uint32 = 0x1008FF59

	tile          = 64
	frameInterval = time.Second / 60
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
	mu                  sync.Mutex
	format              pixelFormat
	tight               bool
	desktopSize         bool
	cursor              bool
	quality             int
	pending             bool
	full                bool
	continuous          bool
	continuousSupported bool
	fence               bool
	sent                uint64
	acked               uint64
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
	readDone := make(chan struct{})
	go func() { defer close(readDone); readErr <- readClient(ctx, reader, st, screen, wake, outbox, clip) }()
	defer func() { cancel(); _ = conn.Close(); <-readDone }()
	lastClipboard := time.Now()
	nextCapture := time.Time{}

	previous := first
	sentSize := [2]int{first.Width, first.Height}
	activeInterval := frameInterval
	if source, ok := screen.(FrameRateSource); ok {
		// Cap GDI capture at 60 Hz (avoids burning CPU at 120/144 Hz on high-refresh monitors).
		activeInterval = time.Second / time.Duration(max(30, min(60, source.FrameRate())))
	}
	const idleInterval = time.Second / 15 // 15 Hz backoff when screen is static > 500ms
	interval := activeInterval
	lastChange := time.Now()
	ticker := time.NewTimer(interval)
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
			// Client input/request arrived: immediately return to active capture cadence.
			lastChange = time.Now()
			interval = activeInterval
		case <-ticker.C:
			ticker.Reset(interval)
			if clip != nil && time.Since(lastClipboard) >= time.Second {
				lastClipboard = time.Now()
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
		pending, full := st.pending || st.continuous, st.full
		format, tight, resize, quality, wantCursor := st.format, st.tight, st.desktopSize, st.quality, st.cursor
		blocked := st.continuous && st.fence && st.sent-st.acked >= 3
		fence := st.continuous && st.fence
		st.mu.Unlock()
		if !pending || blocked {
			continue
		}
		if delay := time.Until(nextCapture); delay > 0 {
			ticker.Reset(delay)
			continue
		}
		frameStarted := time.Now()
		nextCapture = frameStarted.Add(interval)
		ticker.Reset(interval)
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
			if time.Since(lastChange) > 500*time.Millisecond && interval < idleInterval {
				interval = idleInterval
				nextCapture = frameStarted.Add(interval)
				ticker.Reset(interval)
			}
			continue
		}
		lastChange = frameStarted
		if interval != activeInterval {
			interval = activeInterval
			nextCapture = frameStarted.Add(interval)
			ticker.Reset(interval)
		}
		st.mu.Lock()
		st.pending, st.full = false, false
		st.mu.Unlock()
		if err := writeUpdate(writer, current, header, pointer, rects, format, tight, quality); err != nil {
			return err
		}
		if fence {
			st.mu.Lock()
			st.sent++
			sequence := st.sent
			st.mu.Unlock()
			message := []byte{248, 0, 0, 0, 0x80, 0, 0, 1, 8}
			message = binary.BigEndian.AppendUint64(message, sequence)
			if _, err := writer.Write(message); err != nil {
				return err
			}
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

func readClient(ctx context.Context, reader *bufio.Reader, st *state, screen Screen, wake chan<- struct{}, outbox chan<- []byte, clip *clipSync) error {
	emit := func(message []byte) error {
		select {
		case outbox <- message:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	held := make(map[uint32]bool)
	x, y, buttons := 0, 0, uint8(0)
	defer func() {
		for key := range held {
			screen.Key(key, false)
		}
		if buttons != 0 {
			screen.Pointer(x, y, 0)
		}
	}()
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
			continuous, fence := false, false
			for i := 0; i < count; i++ {
				if _, err := io.ReadFull(reader, buffer[:4]); err != nil {
					return err
				}
				switch enc := int32(binary.BigEndian.Uint32(buffer[:4])); {
				case enc == encTight:
					tight = true
				case enc == encContinuous:
					continuous = true
				case enc == encFence:
					fence = true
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
						if err := emit(capsMessage()); err != nil {
							return err
						}
					}
				}
			}
			st.mu.Lock()
			advertise := continuous && !st.continuousSupported && fence
			st.continuousSupported, st.fence = continuous && fence, fence
			st.tight, st.desktopSize, st.cursor, st.quality = tight, resize, cursor, quality
			if source, ok := screen.(CursorSource); ok {
				source.SetCursorInFrame(!cursor)
			}
			st.mu.Unlock()
			if advertise {
				if err := emit([]byte{150}); err != nil {
					return err
				}
			}
		case 150: // EnableContinuousUpdates; no per-frame network round trip.
			if _, err := io.ReadFull(reader, buffer[:9]); err != nil {
				return err
			}
			st.mu.Lock()
			st.continuous = st.continuousSupported && buffer[0] != 0
			st.mu.Unlock()
			if buffer[0] == 0 {
				if err := emit([]byte{150}); err != nil {
					return err
				}
			}
			notify()
		case 248: // Fence acknowledgement: bound decoded-frame backlog.
			if _, err := io.ReadFull(reader, buffer[:8]); err != nil {
				return err
			}
			flags, size := binary.BigEndian.Uint32(buffer[3:7]), int(buffer[7])
			if size > 64 {
				return errors.New("invalid fence payload")
			}
			payload := make([]byte, size)
			if _, err := io.ReadFull(reader, payload); err != nil {
				return err
			}
			if flags&0x80000000 != 0 {
				message := []byte{248, 0, 0, 0}
				message = binary.BigEndian.AppendUint32(message, flags&3)
				message = append(message, byte(size))
				message = append(message, payload...)
				if err := emit(message); err != nil {
					return err
				}
			} else if size == 8 {
				sequence := binary.BigEndian.Uint64(payload)
				st.mu.Lock()
				if sequence > st.acked && sequence <= st.sent {
					st.acked = sequence
				}
				st.mu.Unlock()
				notify()
			}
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
			key, down := binary.BigEndian.Uint32(buffer[3:7]), buffer[0] != 0
			if key == keysymSwitchDisplay {
				if down {
					if selector, ok := screen.(DisplaySelector); ok {
						displays := selector.Displays()
						if len(displays) > 1 {
							next := selector.ActiveDisplay() + 1
							if next >= len(displays) {
								next = -1
							}
							selector.SelectDisplay(next)
							st.mu.Lock()
							st.full = true
							st.pending = true
							st.mu.Unlock()
							notify()
						}
					}
				}
				continue
			}
			if down {
				if !held[key] && len(held) >= 256 {
					return errors.New("too many held keys")
				}
				held[key] = true
			} else {
				delete(held, key)
			}
			screen.Key(key, down)
			notify()
		case 5: // PointerEvent
			if _, err := io.ReadFull(reader, buffer[:5]); err != nil {
				return err
			}
			x, y, buttons = int(binary.BigEndian.Uint16(buffer[1:3])), int(binary.BigEndian.Uint16(buffer[3:5])), buffer[0]
			screen.Pointer(x, y, buttons)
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
				if err := emit(reply); err != nil {
					return err
				}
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
	// Independent Tight JPEG rectangles can be encoded concurrently, while
	// the wire remains single-writer and strictly ordered. Keep global CPU
	// admission bounded across viewers instead of spawning a job per tile.
	var encoded [][]byte
	if tight && len(rects) > 0 {
		rects = splitEncodeRects(rects)
		var err error
		encoded, err = encodeRectangles(frame, rects, format, quality)
		if err != nil {
			return err
		}
	}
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
	for i, r := range rects {
		var err error
		if tight {
			_, err = w.Write(encoded[i])
		} else {
			err = writeRaw(w, frame, r, format)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var jpegSlots = make(chan struct{}, min(4, runtime.GOMAXPROCS(0)))
var rgbaScratch sync.Pool
var rgbScratch sync.Pool
var zlibWriters = sync.Pool{
	New: func() any {
		w, _ := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
		return w
	},
}

func splitEncodeRects(rects []image.Rectangle) []image.Rectangle {
	var result []image.Rectangle
	for _, r := range rects {
		for y := r.Min.Y; y < r.Max.Y; y += 256 {
			result = append(result, image.Rect(r.Min.X, y, r.Max.X, min(y+256, r.Max.Y)))
		}
	}
	return result
}

func encodeRectangles(frame *Frame, rects []image.Rectangle, format pixelFormat, quality int) ([][]byte, error) {
	results := make([][]byte, len(rects))
	errorsByIndex := make([]error, len(rects))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for n := 0; n < min(len(rects), cap(jpegSlots)); n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				jpegSlots <- struct{}{}
				var output bytes.Buffer
				writer := bufio.NewWriterSize(&output, 4096)
				err := writeTight(writer, frame, rects[i], format, quality)
				if err == nil {
					err = writer.Flush()
				}
				<-jpegSlots
				results[i], errorsByIndex[i] = output.Bytes(), err
			}
		}()
	}
	for i := range rects {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	for _, err := range errorsByIndex {
		if err != nil {
			return nil, err
		}
	}
	return results, nil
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

// writeTight sends a solid fill for uniform rectangles, lossless Tight Basic
// (reset-stream zlib) for Ultra quality or sharp low-color UI/text tiles, and
// JPEG for photographic/video regions.
func writeTight(w *bufio.Writer, frame *Frame, r image.Rectangle, format pixelFormat, quality int) error {
	if err := writeRectHeader(w, header(r, encTight)); err != nil {
		return err
	}
	if format.tpixel() {
		if color, solid := solidColor(frame, r); solid {
			_, err := w.Write([]byte{0x80, color[2], color[1], color[0]})
			return err
		}
		if useLosslessTight(frame, r, quality) {
			if err := writeTightLossless(w, frame, r); err == nil {
				return nil
			}
		}
	}
	var pixels []byte
	if cached := rgbaScratch.Get(); cached != nil {
		pixels = cached.([]byte)
	}
	required := r.Dx() * r.Dy() * 4
	if cap(pixels) < required {
		pixels = make([]byte, required)
	} else {
		pixels = pixels[:required]
	}
	// The bounded encoders retain only reusable small stripes, never whole
	// multi-monitor frames in a global pool.
	defer func() {
		if cap(pixels) <= 4<<20 {
			rgbaScratch.Put(pixels)
		}
	}()
	img := &image.RGBA{Pix: pixels, Stride: r.Dx() * 4, Rect: image.Rect(0, 0, r.Dx(), r.Dy())}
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

// useLosslessTight picks lossless Tight Basic encoding for Ultra (quality=9)
// and for small/medium low-color UI/text rectangles at Balanced/Best quality,
// avoiding 4:2:0 JPEG chroma bleed on crisp desktop fonts.
func useLosslessTight(frame *Frame, r image.Rectangle, quality int) bool {
	if quality >= 9 {
		return true
	}
	if quality < 6 {
		return false
	}
	if r.Dx()*r.Dy() > 64*512 {
		return false
	}
	return hasAtMostDistinctColors(frame, r, 64)
}

func hasAtMostDistinctColors(frame *Frame, r image.Rectangle, limit int) bool {
	var seen [65]uint32
	if limit > len(seen)-1 {
		limit = len(seen) - 1
	}
	count := 0
	var last uint32
	hasLast := false
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := frame.Pix[(y*frame.Width+r.Min.X)*4 : (y*frame.Width+r.Max.X)*4]
		for x := 0; x < len(row); x += 4 {
			c := uint32(row[x])<<16 | uint32(row[x+1])<<8 | uint32(row[x+2])
			if hasLast && c == last {
				continue
			}
			last = c
			hasLast = true
			found := false
			for i := 0; i < count; i++ {
				if seen[i] == c {
					found = true
					break
				}
			}
			if !found {
				if count >= limit {
					return false
				}
				seen[count] = c
				count++
			}
		}
	}
	return true
}

// writeTightLossless writes an RFB Tight Basic CopyFilter rectangle using 24-bit
// RGB tpixel data. Each zlib-compressed rectangle sets the stream-0 reset flag
// (0x01) so parallel worker goroutines stay completely stateless.
func writeTightLossless(w *bufio.Writer, frame *Frame, r image.Rectangle) error {
	required := r.Dx() * r.Dy() * 3
	var rgb []byte
	if cached := rgbScratch.Get(); cached != nil {
		rgb = cached.([]byte)
	}
	if cap(rgb) < required {
		rgb = make([]byte, required)
	} else {
		rgb = rgb[:required]
	}
	defer func() {
		if cap(rgb) <= 4<<20 {
			rgbScratch.Put(rgb)
		}
	}()
	pos := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := frame.Pix[(y*frame.Width+r.Min.X)*4 : (y*frame.Width+r.Max.X)*4]
		for x := 0; x < len(src); x += 4 {
			rgb[pos] = src[x+2]
			rgb[pos+1] = src[x+1]
			rgb[pos+2] = src[x]
			pos += 3
		}
	}
	if len(rgb) < 12 {
		if err := w.WriteByte(0x00); err != nil {
			return err
		}
		_, err := w.Write(rgb)
		return err
	}
	var compressed bytes.Buffer
	zw := zlibWriters.Get().(*zlib.Writer)
	zw.Reset(&compressed)
	_, writeErr := zw.Write(rgb)
	closeErr := zw.Close()
	zlibWriters.Put(zw)
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if _, err := w.Write(append([]byte{0x01}, compactLength(compressed.Len())...)); err != nil {
		return err
	}
	_, err := w.Write(compressed.Bytes())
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
