package auditexport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// spool buffers operational log lines for one destination on disk while it
// cannot take them: files of up to fileBytes, at most capBytes in all; when
// full, the oldest file goes and its lines are counted as dropped.
type spool struct {
	dir       string
	capBytes  int64
	fileBytes int64

	mu      sync.Mutex
	current *os.File
	size    int64
	dropped int64
}

const (
	// SpoolCapBytes is the buffer limit of one destination (design: 200 MB).
	SpoolCapBytes  = 200 << 20
	spoolFileBytes = 4 << 20
	offsetFile     = "offset"
)

func newSpool(dir string) *spool {
	return &spool{dir: dir, capBytes: SpoolCapBytes, fileBytes: spoolFileBytes}
}

func (s *spool) files() ([]string, int64) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, 0
	}
	out := []string{}
	total := int64(0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		out = append(out, entry.Name())
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
	}
	sort.Strings(out)
	return out, total
}

// Append adds events (JSON lines) to the buffer.
func (s *spool) Append(events []Event) error {
	if len(events) == 0 {
		return nil
	}
	var buffer bytes.Buffer
	for _, event := range events {
		raw, err := json.Marshal(event)
		if err != nil {
			continue
		}
		buffer.Write(raw)
		buffer.WriteByte('\n')
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if s.current == nil || s.size >= s.fileBytes {
		if s.current != nil {
			_ = s.current.Close()
		}
		name := filepath.Join(s.dir, strconv.FormatInt(time.Now().UnixNano(), 10)+".jsonl")
		file, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		s.current, s.size = file, 0
	}
	written, err := s.current.Write(buffer.Bytes())
	s.size += int64(written)
	if err != nil {
		return err
	}
	s.trimLocked()
	return nil
}

// trimLocked removes the oldest files while the buffer is over its cap.
func (s *spool) trimLocked() {
	files, total := s.files()
	for len(files) > 1 && total > s.capBytes {
		name := filepath.Join(s.dir, files[0])
		if info, err := os.Stat(name); err == nil {
			total -= info.Size()
			s.dropped += countLines(name)
		}
		_ = os.Remove(name)
		_ = os.Remove(filepath.Join(s.dir, offsetFile))
		files = files[1:]
	}
}

func countLines(name string) int64 {
	raw, err := os.ReadFile(name)
	if err != nil {
		return 0
	}
	return int64(bytes.Count(raw, []byte{'\n'}))
}

func (s *spool) offset(file string) int64 {
	raw, err := os.ReadFile(filepath.Join(s.dir, offsetFile))
	if err != nil {
		return 0
	}
	name, value, ok := strings.Cut(strings.TrimSpace(string(raw)), " ")
	if !ok || name != file {
		return 0
	}
	n, _ := strconv.ParseInt(value, 10, 64)
	return n
}

// Peek returns up to limit buffered events from the oldest, and a commit
// function that drops them once they were sent.
func (s *spool) Peek(limit int) ([]Event, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, _ := s.files()
	if len(files) == 0 {
		return nil, func() {}
	}
	name := files[0]
	path := filepath.Join(s.dir, name)
	file, err := os.Open(path)
	if err != nil {
		return nil, func() {}
	}
	defer file.Close()
	start := s.offset(name)
	if _, err = file.Seek(start, 0); err != nil {
		return nil, func() {}
	}
	reader := bufio.NewReader(file)
	out := []Event{}
	consumed := start
	for len(out) < limit {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 || line[len(line)-1] != '\n' {
			break // end, or a line still being written
		}
		consumed += int64(len(line))
		var event Event
		if json.Unmarshal(line, &event) == nil {
			out = append(out, event)
		}
		if err != nil {
			break
		}
	}
	isCurrent := s.current != nil && filepath.Base(s.current.Name()) == name
	finished := !isCurrent && len(out) < limit
	return out, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if finished {
			_ = os.Remove(path)
			_ = os.Remove(filepath.Join(s.dir, offsetFile))
			return
		}
		if isCurrent && s.current != nil && filepath.Base(s.current.Name()) == name && consumed >= s.size {
			// Everything written so far was sent: start a fresh file.
			_ = s.current.Close()
			s.current = nil
			_ = os.Remove(path)
			_ = os.Remove(filepath.Join(s.dir, offsetFile))
			return
		}
		_ = os.WriteFile(filepath.Join(s.dir, offsetFile), []byte(name+" "+strconv.FormatInt(consumed, 10)), 0o600)
	}
}

// Size is how much is buffered, and how many lines were dropped.
func (s *spool) Size() (int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, total := s.files()
	if len(files) > 0 {
		total -= s.offset(files[0])
	}
	return total, s.dropped
}

// Clear drops everything (the destination was turned off).
func (s *spool) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil {
		_ = s.current.Close()
		s.current = nil
	}
	err := os.RemoveAll(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
