package rfbserver

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

// Clipboard is optionally implemented by a Screen to sync text both ways.
type Clipboard interface {
	SetClipboard(text string)
	// Clipboard returns the current text and a sequence number that changes
	// whenever the host clipboard changes.
	Clipboard() (text string, seq uint32, ok bool)
}

// Extended clipboard (UTF-8, zlib) per the RFB community extension that
// noVNC implements; the legacy cut-text messages are Latin-1 only.
const (
	encExtendedClipboard int32 = -1063131698

	clipText    uint32 = 1 << 0
	clipCaps    uint32 = 1 << 24
	clipRequest uint32 = 1 << 25
	clipPeek    uint32 = 1 << 26
	clipNotify  uint32 = 1 << 27
	clipProvide uint32 = 1 << 28

	maxClipboard = 1 << 20
)

type clipSync struct {
	board    Clipboard
	mu       sync.Mutex
	extended bool
	lastSeq  uint32
	lastText string
}

func newClipSync(screen Screen) *clipSync {
	board, ok := screen.(Clipboard)
	if !ok {
		return nil
	}
	// Remember what is on the clipboard at connect so it is not pushed to
	// the browser unasked; only later copies are synced.
	text, seq, _ := board.Clipboard()
	return &clipSync{board: board, lastSeq: seq, lastText: text}
}

func serverCutText(payload []byte, extended bool) []byte {
	msg := []byte{3, 0, 0, 0, 0, 0, 0, 0}
	length := int32(len(payload))
	if extended {
		length = -length
	}
	binary.BigEndian.PutUint32(msg[4:], uint32(length))
	return append(msg, payload...)
}

func capsMessage() []byte {
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, clipCaps|clipRequest|clipPeek|clipNotify|clipProvide|clipText)
	binary.BigEndian.PutUint32(payload[4:], maxClipboard)
	return serverCutText(payload, true)
}

func requestMessage() []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, clipRequest|clipText)
	return serverCutText(payload, true)
}

func provideMessage(text string) ([]byte, error) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	body := append([]byte(text), 0)
	size := make([]byte, 4)
	binary.BigEndian.PutUint32(size, uint32(len(body)))
	if _, err := writer.Write(append(size, body...)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	payload := make([]byte, 4, 4+compressed.Len())
	binary.BigEndian.PutUint32(payload, clipProvide|clipText)
	return serverCutText(append(payload, compressed.Bytes()...), true), nil
}

func latin1(text string) []byte {
	out := make([]byte, 0, len(text))
	for _, r := range text {
		if r > 0xFF {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

// setFromClient applies text received from the browser and remembers it so
// the next host poll does not echo it back.
func (c *clipSync) setFromClient(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	c.mu.Lock()
	c.lastText = text
	c.mu.Unlock()
	c.board.SetClipboard(text)
}

// poll returns a message when the host clipboard changed since last time.
func (c *clipSync) poll() []byte {
	text, seq, ok := c.board.Clipboard()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !ok || seq == c.lastSeq {
		return nil
	}
	c.lastSeq = seq
	if text == c.lastText || len(text) > maxClipboard {
		return nil
	}
	c.lastText = text
	if c.extended {
		msg, err := provideMessage(text)
		if err != nil {
			return nil
		}
		return msg
	}
	return serverCutText(latin1(text), false)
}

func (c *clipSync) current() string {
	text, _, _ := c.board.Clipboard()
	return text
}

// handleExtended processes a negative-length ClientCutText payload and
// returns an optional reply.
func (c *clipSync) handleExtended(payload []byte) ([]byte, error) {
	if len(payload) < 4 {
		return nil, errors.New("short extended clipboard message")
	}
	flags := binary.BigEndian.Uint32(payload)
	switch {
	case flags&clipCaps != 0:
		// The client's capabilities (its supported actions, including
		// provide, plus a size per format); nothing to apply.
		return nil, nil
	case flags&clipProvide != 0:
		if flags&clipText == 0 {
			return nil, nil
		}
		reader, err := zlib.NewReader(bytes.NewReader(payload[4:]))
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		head := make([]byte, 4)
		if _, err := io.ReadFull(reader, head); err != nil {
			return nil, err
		}
		size := binary.BigEndian.Uint32(head)
		if size > maxClipboard {
			return nil, errors.New("clipboard payload too large")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(reader, body); err != nil {
			return nil, err
		}
		text := strings.TrimRight(string(body), "\x00")
		if utf8.ValidString(text) {
			c.setFromClient(text)
		}
		return nil, nil
	case flags&clipNotify != 0 && flags&clipText != 0:
		return requestMessage(), nil
	case flags&(clipRequest|clipPeek) != 0 && flags&clipText != 0:
		return provideMessage(c.current())
	}
	return nil, nil
}
