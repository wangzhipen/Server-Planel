package rfbserver

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type clipScreen struct {
	*fakeScreen
	mu   sync.Mutex
	text string
	seq  uint32
	sets []string
}

func (c *clipScreen) SetClipboard(text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.text, c.seq = text, c.seq+1
	c.sets = append(c.sets, text)
}

func (c *clipScreen) Clipboard() (string, uint32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.text, c.seq, true
}

func (c *clipScreen) hostCopy(text string) {
	c.mu.Lock()
	c.text, c.seq = text, c.seq+1
	c.mu.Unlock()
}

func readCut(t *testing.T, r *bufio.Reader) (uint32, []byte) {
	t.Helper()
	head := make([]byte, 8)
	if _, err := io.ReadFull(r, head); err != nil {
		t.Fatal(err)
	}
	if head[0] != 3 {
		t.Fatalf("expected ServerCutText, got type %d", head[0])
	}
	length := int32(binary.BigEndian.Uint32(head[4:]))
	if length >= 0 {
		t.Fatalf("expected extended clipboard message, length %d", length)
	}
	payload := make([]byte, -length)
	io.ReadFull(r, payload)
	return binary.BigEndian.Uint32(payload), payload[4:]
}

func clientProvide(text string) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	body := append([]byte(text), 0)
	size := make([]byte, 4)
	binary.BigEndian.PutUint32(size, uint32(len(body)))
	w.Write(append(size, body...))
	w.Close()
	payload := binary.BigEndian.AppendUint32(nil, clipProvide|clipText)
	payload = append(payload, buf.Bytes()...)
	msg := []byte{6, 0, 0, 0}
	msg = binary.BigEndian.AppendUint32(msg, uint32(-int32(len(payload))))
	return append(msg, payload...)
}

func TestExtendedClipboardBothWays(t *testing.T) {
	screen := &clipScreen{fakeScreen: newFake(64, 64), text: "before connect", seq: 1}
	server, client := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, server, screen, "clip")
	r := bufio.NewReader(client)
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	io.ReadFull(r, make([]byte, 12))
	client.Write([]byte("RFB 003.008\n"))
	io.ReadFull(r, make([]byte, 2))
	client.Write([]byte{1})
	io.ReadFull(r, make([]byte, 4))
	client.Write([]byte{1})
	init := make([]byte, 24)
	io.ReadFull(r, init)
	io.ReadFull(r, make([]byte, binary.BigEndian.Uint32(init[20:])))

	enc := []byte{2, 0, 0, 2}
	enc = binary.BigEndian.AppendUint32(enc, uint32(encTight))
	extended := encExtendedClipboard
	enc = binary.BigEndian.AppendUint32(enc, uint32(extended))
	client.Write(enc)
	flags, _ := readCut(t, r)
	if flags&clipCaps == 0 || flags&clipProvide == 0 || flags&clipText == 0 {
		t.Fatalf("caps flags %x", flags)
	}

	// noVNC answers with its own capabilities: caps plus every action it
	// supports (provide included) and a 4-byte size per format, no zlib. A
	// corrupt provide follows; neither may end the session.
	capsPayload := binary.BigEndian.AppendUint32(nil, clipCaps|clipRequest|clipPeek|clipNotify|clipProvide|clipText)
	capsPayload = binary.BigEndian.AppendUint32(capsPayload, 10*1024*1024)
	bad := binary.BigEndian.AppendUint32(nil, clipProvide|clipText)
	bad = append(bad, 1, 2, 3, 4, 5)
	for _, payload := range [][]byte{capsPayload, bad} {
		head := binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0}, uint32(-int32(len(payload))))
		client.Write(append(head, payload...))
	}

	client.Write(clientProvide("你好，剪贴板 ✓"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		screen.mu.Lock()
		n := len(screen.sets)
		screen.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	screen.mu.Lock()
	sets := append([]string(nil), screen.sets...)
	screen.mu.Unlock()
	if len(sets) != 1 || sets[0] != "你好，剪贴板 ✓" {
		t.Fatalf("host clipboard set %q", sets)
	}

	// The browser's own text must not echo back; a later host copy must arrive.
	screen.hostCopy("复制自远程主机")
	flags, data := readCut(t, r)
	if flags != clipProvide|clipText {
		t.Fatalf("provide flags %x", flags)
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	if got := string(bytes.TrimRight(raw[4:], "\x00")); got != "复制自远程主机" {
		t.Fatalf("host→browser text %q", got)
	}

	notify := binary.BigEndian.AppendUint32(nil, clipNotify|clipText)
	msg := binary.BigEndian.AppendUint32([]byte{6, 0, 0, 0}, uint32(-int32(len(notify))))
	client.Write(append(msg, notify...))
	if flags, _ := readCut(t, r); flags != clipRequest|clipText {
		t.Fatalf("notify reply flags %x", flags)
	}
}
