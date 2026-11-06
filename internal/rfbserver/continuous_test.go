package rfbserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net"
	"testing"
	"time"
)

type changingScreen struct {
	*fakeScreen
	counter byte
}

func (s *changingScreen) Capture() (*Frame, error) {
	s.mu.Lock()
	s.counter++
	s.frame.Pix[0] = s.counter
	s.mu.Unlock()
	return s.fakeScreen.Capture()
}

func TestContinuousFramesStopAtThreeUntilRenderAcknowledgement(t *testing.T) {
	screen := &changingScreen{fakeScreen: newFake(64, 64)}
	server, client := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, server, screen, "continuous-test") }()
	defer func() {
		cancel()
		client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("session did not close")
		}
	}()
	client.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(client)
	data := make([]byte, 12)
	io.ReadFull(r, data)
	client.Write([]byte("RFB 003.008\n"))
	io.ReadFull(r, data[:2])
	client.Write([]byte{1})
	io.ReadFull(r, data[:4])
	client.Write([]byte{1})
	init := make([]byte, 24)
	if _, err := io.ReadFull(r, init); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, r, int64(binary.BigEndian.Uint32(init[20:]))); err != nil {
		t.Fatal(err)
	}
	controls := continuousControl(encTight, encContinuous, encFence)
	client.Write(controls[:len(controls)-10])
	if kind, err := r.ReadByte(); err != nil || kind != 150 {
		t.Fatalf("continuous advertisement %d %v", kind, err)
	}
	client.Write(controls[len(controls)-10:])
	readFrame := func(sequence uint64) {
		t.Helper()
		head := make([]byte, 4)
		if _, err := io.ReadFull(r, head); err != nil {
			t.Fatal(err)
		}
		if head[0] != 0 {
			t.Fatalf("update kind %d", head[0])
		}
		for n := binary.BigEndian.Uint16(head[2:]); n > 0; n-- {
			readRect(t, r)
		}
		fence := make([]byte, 17)
		if _, err := io.ReadFull(r, fence); err != nil {
			t.Fatal(err)
		}
		if fence[0] != 248 || binary.BigEndian.Uint64(fence[9:]) != sequence {
			t.Fatalf("fence %v", fence)
		}
	}
	for seq := uint64(1); seq <= 3; seq++ {
		readFrame(seq)
	}
	client.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	if _, err := r.ReadByte(); err == nil {
		t.Fatal("more than three unacknowledged frames queued")
	}
	client.SetReadDeadline(time.Now().Add(3 * time.Second))
	ack := []byte{248, 0, 0, 0, 0, 0, 0, 0, 8}
	ack = binary.BigEndian.AppendUint64(ack, 3)
	client.Write(ack)
	readFrame(4)
}

func continuousControl(encs ...int32) []byte {
	data := []byte{2, 0, 0, byte(len(encs))}
	for _, enc := range encs {
		data = binary.BigEndian.AppendUint32(data, uint32(enc))
	}
	return append(data, 150, 1, 0, 0, 0, 0, 0, 200, 0, 130)
}

func TestContinuousUpdatesRequireFenceAndBoundAcknowledgement(t *testing.T) {
	for _, fence := range []bool{false, true} {
		st := &state{sent: 7, acked: 4}
		encs := []int32{encTight, encContinuous}
		if fence {
			encs = append(encs, encFence)
		}
		input := continuousControl(encs...)
		input = append(input, 248, 0, 0, 0, 0, 0, 0, 0, 8)
		input = binary.BigEndian.AppendUint64(input, 1000) // forged future ACK
		input = append(input, 248, 0, 0, 0, 0, 0, 0, 0, 8)
		input = binary.BigEndian.AppendUint64(input, 6)
		out := make(chan []byte, 8)
		err := readClient(context.Background(), bufio.NewReader(bytes.NewReader(input)), st, newFake(200, 130), make(chan struct{}, 1), out, nil)
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if st.continuous != fence || st.acked != 6 {
			t.Fatalf("fence=%v state=%+v", fence, st)
		}
		if fence {
			if message := <-out; !bytes.Equal(message, []byte{150}) {
				t.Fatalf("advertisement=%v", message)
			}
		}
	}
}

func TestCancelledReaderCannotHangOnFullControlQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan []byte, 1)
	out <- []byte{1}
	done := make(chan error, 1)
	go func() {
		done <- readClient(ctx, bufio.NewReader(bytes.NewReader(continuousControl(encContinuous, encFence))), &state{}, newFake(200, 130), make(chan struct{}, 1), out, nil)
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader hung on full control queue")
	}
}

type releaseScreen struct {
	*fakeScreen
	released []uint32
}

func (s *releaseScreen) Key(key uint32, down bool) {
	if !down {
		s.released = append(s.released, key)
	}
}

func TestDisconnectReleasesHeldKeyboardAndMouse(t *testing.T) {
	s := &releaseScreen{fakeScreen: newFake(200, 130)}
	input := []byte{4, 1, 0, 0, 0, 0, 0xff, 0xe3, 5, 1, 0, 12, 0, 17}
	_ = readClient(context.Background(), bufio.NewReader(bytes.NewReader(input)), &state{}, s, make(chan struct{}, 1), make(chan []byte, 8), nil)
	if len(s.released) != 1 || s.released[0] != 0xffe3 || s.pointer != [3]int{12, 17, 0} {
		t.Fatalf("keys=%v pointer=%v", s.released, s.pointer)
	}
}

func TestParallelTightRectanglesAreOrderedAndIndependentlyDecodable(t *testing.T) {
	s := newFake(320, 601)
	s.paint(0, 0, 320, 601)
	frame, _ := s.Capture()
	var buffer bytes.Buffer
	w := bufio.NewWriter(&buffer)
	if err := writeUpdate(w, frame, nil, nil, []image.Rectangle{image.Rect(0, 0, 320, 601)}, serverFormat, true, 6); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(&buffer)
	head := make([]byte, 4)
	io.ReadFull(r, head)
	if count := binary.BigEndian.Uint16(head[2:]); count != 3 {
		t.Fatalf("rectangles=%d", count)
	}
	y := 0
	for i := 0; i < 3; i++ {
		rect, encoding, payload := readRect(t, r)
		if rect.Min.Y != y || rect.Min.X != 0 || rect.Dx() != 320 || encoding != encTight || payload[0] != 0x90 {
			t.Fatalf("stripe %d: %v enc=%d", i, rect, encoding)
		}
		decoded, err := jpeg.Decode(bytes.NewReader(payload[1:]))
		if err != nil {
			t.Fatal(err)
		}
		if decoded.Bounds().Dx() != rect.Dx() || decoded.Bounds().Dy() != rect.Dy() {
			t.Fatal("JPEG dimension mismatch")
		}
		y = rect.Max.Y
	}
	if y != 601 || r.Buffered() != 0 {
		t.Fatalf("coverage=%d remaining=%d", y, r.Buffered())
	}
}
