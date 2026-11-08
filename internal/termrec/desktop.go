package termrec

import (
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Remote desktop recordings keep what guacd sent the browser, unchanged:
// that stream is the Guacamole session recording format, which the
// browser's Guacamole player replays with its own timing. Nothing the
// viewer typed is in it. It is stored gzip-compressed.

const maxDesktopBytes = 400 << 20 // uncompressed stream of one session

func (s *Store) desktopEnabled() bool {
	return s != nil && s.Dir != "" && s.DesktopEnabled != nil && s.DesktopEnabled()
}

// DesktopRecording reports whether a new desktop session would be recorded.
func (s *Store) DesktopRecording() bool { return s.desktopEnabled() }

// DesktopRecorder writes one remote desktop session.
type DesktopRecorder struct {
	store  *Store
	meta   Meta
	file   *os.File
	gz     *gzip.Writer
	raw    int64
	mu     sync.Mutex
	closed bool
}

// StartDesktop opens a desktop recording, or returns nil when it is off.
func (s *Store) StartDesktop(meta Meta) *DesktopRecorder {
	if !s.desktopEnabled() {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	meta.ID = hex.EncodeToString(raw)
	meta.Kind = KindDesktop
	meta.StartedAt = time.Now().UTC()
	file, err := os.OpenFile(filepath.Join(s.Dir, meta.ID+".guac.gz"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil
	}
	gz, _ := gzip.NewWriterLevel(file, gzip.BestSpeed)
	recorder := &DesktopRecorder{store: s, meta: meta, file: file, gz: gz}
	_ = s.writeMeta(meta)
	return recorder
}

// Write records instructions guacd sent; past the size limit the rest of
// the session is left out and the recording is marked truncated.
func (r *DesktopRecorder) Write(chunk string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.meta.Truncated {
		return
	}
	if r.raw+int64(len(chunk)) > maxDesktopBytes {
		r.meta.Truncated = true
		return
	}
	if _, err := r.gz.Write([]byte(chunk)); err != nil {
		r.meta.Truncated = true
		return
	}
	r.raw += int64(len(chunk))
}

// Close finishes the recording; one with no picture is dropped.
func (r *DesktopRecorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	_ = r.gz.Close()
	_ = r.file.Close()
	r.meta.EndedAt = time.Now().UTC()
	path := filepath.Join(r.store.Dir, r.meta.ID+".guac.gz")
	if r.raw == 0 {
		_ = os.Remove(path)
		_ = os.Remove(filepath.Join(r.store.Dir, r.meta.ID+".json"))
		return
	}
	// Bytes is the size on disk, which is what the total limit is about.
	if info, err := os.Stat(path); err == nil {
		r.meta.Bytes = info.Size()
	}
	_ = r.store.writeMeta(r.meta)
	r.store.prune()
}
