// Package termrec records web terminal sessions as asciicast v2 files: what
// the host printed, with timing, never what was typed (passwords stay out).
// The recorder sits on the browser connection, so Direct SSH and Agent
// terminals are recorded the same way; the settings page lists the
// recordings and the terminal page plays them back.
package termrec

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxRecordingBytes = 20 << 20
	retention         = 30 * 24 * time.Hour
	maxTotalBytes     = 2 << 30 // all recordings together; the panel disk is small
)

var ErrNotFound = errors.New("recording not found")

// Meta describes one recording (stored beside it as <id>.json).
type Meta struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	HostID    string    `json:"hostId"`
	HostName  string    `json:"hostName"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
	Bytes     int64     `json:"bytes"`
	Truncated bool      `json:"truncated,omitempty"`
	// Kind is "desktop" for a remote desktop session, empty for a terminal.
	Kind   string `json:"kind,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// KindDesktop marks a remote desktop recording.
const KindDesktop = "desktop"

// Store keeps recordings in a directory.
type Store struct {
	Dir string
	// Enabled reports whether new sessions are recorded.
	Enabled func() bool
	// DesktopEnabled reports whether remote desktop sessions are recorded;
	// off unless set, as they are large and show everything on screen.
	DesktopEnabled func() bool
	// Held says a legal hold keeps a recording (LA5): it is neither pruned
	// nor deleted by hand.
	Held func(Meta) bool
	mu   sync.Mutex
}

// ErrHeld refuses to delete a recording under a legal hold.
var ErrHeld = errors.New("a legal hold keeps this recording")

func (s *Store) enabled() bool {
	return s != nil && s.Dir != "" && (s.Enabled == nil || s.Enabled())
}

func validID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Start opens a recording, or returns nil when recording is off.
func (s *Store) Start(meta Meta) *Recorder {
	if !s.enabled() {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	meta.ID = hex.EncodeToString(raw)
	meta.StartedAt = time.Now().UTC()
	file, err := os.OpenFile(filepath.Join(s.Dir, meta.ID+".cast"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil
	}
	writer := bufio.NewWriterSize(file, 32*1024)
	recorder := &Recorder{store: s, meta: meta, file: file, writer: writer, started: time.Now(), cols: 120, rows: 32, client: frameParser{upgraded: true}}
	_ = s.writeMeta(meta)
	return recorder
}

func (s *Store) writeMeta(meta Meta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.Dir, meta.ID+".json"), raw, 0o600)
}

// List returns terminal recordings, newest first, optionally of one host.
func (s *Store) List(hostID string, limit int) []Meta {
	return s.list(hostID, "", limit)
}

// ListDesktop returns remote desktop recordings, newest first.
func (s *Store) ListDesktop(hostID string, limit int) []Meta {
	return s.list(hostID, KindDesktop, limit)
}

// list returns the recordings of one kind ("*" for all).
func (s *Store) list(hostID, kind string, limit int) []Meta {
	out := []Meta{}
	if s == nil || s.Dir == "" {
		return out
	}
	entries, _ := os.ReadDir(s.Dir)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || !validID(strings.TrimSuffix(name, ".json")) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.Dir, name))
		if err != nil {
			continue
		}
		var meta Meta
		if json.Unmarshal(raw, &meta) == nil && (hostID == "" || meta.HostID == hostID) && (kind == "*" || meta.Kind == kind) {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Get returns a recording's description and its asciicast path.
func (s *Store) Get(id string) (Meta, string, error) {
	if s == nil || !validID(id) {
		return Meta{}, "", ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if err != nil {
		return Meta{}, "", ErrNotFound
	}
	var meta Meta
	if json.Unmarshal(raw, &meta) != nil {
		return Meta{}, "", ErrNotFound
	}
	return meta, s.dataPath(meta), nil
}

func (s *Store) dataPath(meta Meta) string {
	if meta.Kind == KindDesktop {
		return filepath.Join(s.Dir, meta.ID+".guac.gz")
	}
	return filepath.Join(s.Dir, meta.ID+".cast")
}

// Delete removes a recording.
func (s *Store) Delete(id string) error {
	meta, path, err := s.Get(id)
	if err != nil {
		return err
	}
	if s.Held != nil && s.Held(meta) {
		return ErrHeld
	}
	_ = os.Remove(path)
	return os.Remove(filepath.Join(s.Dir, id+".json"))
}

// prune drops recordings older than the retention.
func (s *Store) prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-retention)
	recordings := s.list("", "*", 0)
	sort.Slice(recordings, func(i, j int) bool { return recordings[i].StartedAt.After(recordings[j].StartedAt) })
	total := int64(0)
	for _, meta := range recordings { // newest first: the oldest go over the limit
		total += meta.Bytes
		if meta.StartedAt.Before(cutoff) || total > maxTotalBytes {
			_ = s.Delete(meta.ID)
		}
	}
}

// Prune applies the limits now; closing a recording does the same.
func (s *Store) Prune() {
	if s != nil && s.Dir != "" {
		s.prune()
	}
}

// Recorder writes one session.
type Recorder struct {
	store   *Store
	meta    Meta
	file    *os.File
	writer  *bufio.Writer
	started time.Time
	mu      sync.Mutex
	closed  bool
	parser  frameParser
	// client reads the browser's messages for terminal size changes only;
	// keystrokes are never recorded.
	client     frameParser
	cols, rows int
	// The header (with the size) is written with the first output, so a
	// size the browser sends right after connecting is the starting size.
	headerDone bool
}

func (r *Recorder) header() {
	if r.headerDone {
		return
	}
	r.headerDone = true
	header, _ := json.Marshal(map[string]any{"version": 2, "width": r.cols, "height": r.rows, "timestamp": r.meta.StartedAt.Unix(), "title": r.meta.HostName, "env": map[string]string{"TERM": "xterm-256color"}})
	_, _ = r.writer.Write(append(header, '\n'))
}

// ClientBytes takes what the browser sent (WebSocket frames) and records
// terminal size changes in it.
func (r *Recorder) ClientBytes(p []byte) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	for _, message := range r.client.feed(p) {
		cols, rows, ok := TerminalResize(message)
		if !ok || cols == r.cols && rows == r.rows {
			continue
		}
		r.cols, r.rows = cols, rows
		if r.headerDone && !r.meta.Truncated {
			line, _ := json.Marshal([]any{float64(time.Since(r.started).Microseconds()) / 1e6, "r", fmt.Sprintf("%dx%d", cols, rows)})
			_, _ = r.writer.Write(append(line, '\n'))
		}
	}
}

// TerminalResize reads {"type":"resize","cols":…,"rows":…} from a browser
// message.
func TerminalResize(message []byte) (int, int, bool) {
	var frame struct {
		Type string `json:"type"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if json.Unmarshal(message, &frame) != nil || frame.Type != "resize" || frame.Cols < 2 || frame.Rows < 2 || frame.Cols > 1000 || frame.Rows > 500 {
		return 0, 0, false
	}
	return frame.Cols, frame.Rows, true
}

// ServerBytes takes what the server sent the browser (after the WebSocket
// upgrade) and records the terminal output in it.
func (r *Recorder) ServerBytes(p []byte) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	for _, message := range r.parser.feed(p) {
		if text, ok := TerminalOutput(message); ok && text != "" {
			r.output(text)
		}
	}
}

func (r *Recorder) output(text string) {
	if r.meta.Truncated {
		return
	}
	if r.meta.Bytes+int64(len(text)) > maxRecordingBytes {
		r.meta.Truncated = true
		return
	}
	r.header()
	line, _ := json.Marshal([]any{float64(time.Since(r.started).Microseconds()) / 1e6, "o", text})
	_, _ = r.writer.Write(append(line, '\n'))
	r.meta.Bytes += int64(len(text))
}

// Close finishes the recording.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	_ = r.writer.Flush()
	_ = r.file.Close()
	r.meta.EndedAt = time.Now().UTC()
	if r.meta.Bytes == 0 {
		_ = os.Remove(r.file.Name())
		_ = os.Remove(filepath.Join(r.store.Dir, r.meta.ID+".json"))
	} else {
		_ = r.store.writeMeta(r.meta)
	}
	r.store.prune()
}

// TerminalOutput extracts the printed text from a terminal WebSocket
// message: {"type":"output","data":…} (Direct SSH) or {"type":"data",
// "payload":…} (Agent), as the terminal page reads them.
func TerminalOutput(message []byte) (string, bool) {
	var frame struct {
		Type    string          `json:"type"`
		Data    string          `json:"data"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(message, &frame) != nil {
		return "", false
	}
	switch frame.Type {
	case "output":
		return frame.Data, true
	case "data":
		var text string
		if json.Unmarshal(frame.Payload, &text) == nil {
			return text, true
		}
		return "", false
	}
	return "", false
}

// frameParser turns the server-to-browser byte stream (an HTTP 101 response,
// then unmasked WebSocket frames) into complete text messages.
type frameParser struct {
	upgraded bool
	buffer   []byte
	message  []byte
	text     bool
}

func (p *frameParser) feed(data []byte) [][]byte {
	p.buffer = append(p.buffer, data...)
	if !p.upgraded {
		end := bytes.Index(p.buffer, []byte("\r\n\r\n"))
		if end < 0 {
			if len(p.buffer) > 16*1024 {
				p.buffer = nil
			}
			return nil
		}
		p.buffer = p.buffer[end+4:]
		p.upgraded = true
	}
	out := [][]byte{}
	for {
		if len(p.buffer) < 2 {
			return out
		}
		fin := p.buffer[0]&0x80 != 0
		opcode := p.buffer[0] & 0x0f
		masked := p.buffer[1]&0x80 != 0
		length := uint64(p.buffer[1] & 0x7f)
		offset := 2
		switch length {
		case 126:
			if len(p.buffer) < 4 {
				return out
			}
			length, offset = uint64(binary.BigEndian.Uint16(p.buffer[2:4])), 4
		case 127:
			if len(p.buffer) < 10 {
				return out
			}
			length, offset = binary.BigEndian.Uint64(p.buffer[2:10]), 10
		}
		if masked {
			offset += 4
		}
		if length > 64<<20 {
			// Not a stream we understand; stop recording it.
			p.buffer = nil
			return out
		}
		total := offset + int(length)
		if len(p.buffer) < total {
			return out
		}
		payload := p.buffer[offset:total]
		if masked {
			key := p.buffer[offset-4 : offset]
			for index := range payload {
				payload[index] ^= key[index%4]
			}
		}
		switch {
		case opcode == 0x1 || opcode == 0x2:
			p.text = opcode == 0x1
			p.message = append(p.message[:0], payload...)
		case opcode == 0x0:
			const maxFrameMsg = 2 << 20
			if len(p.message)+len(payload) <= maxFrameMsg {
				p.message = append(p.message, payload...)
			} else {
				p.message = p.message[:0]
				p.text = false
			}
		default:
			// Control frames (ping, pong, close) carry no output.
			p.buffer = p.buffer[total:]
			if len(p.buffer) == 0 {
				p.buffer = nil
			}
			continue
		}
		if fin && p.text {
			out = append(out, append([]byte(nil), p.message...))
			p.message = p.message[:0]
		}
		p.buffer = p.buffer[total:]
		if len(p.buffer) == 0 {
			p.buffer = nil
		}
	}
}

// String is for logs.
func (m Meta) String() string { return fmt.Sprintf("%s@%s %s", m.Username, m.HostName, m.ID) }
