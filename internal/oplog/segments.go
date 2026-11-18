package oplog

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// storedLine is one line in a segment file.
type storedLine struct {
	Seq     int64  `json:"s"`
	At      string `json:"t"`
	Level   string `json:"l,omitempty"`
	Message string `json:"m"`
}

type openSegment struct {
	row  Segment
	file *os.File
}

func hourKey(at time.Time) string { return at.UTC().Format("2006010215") }

// appendLocked writes lines of one source into its open segment, opening or
// rolling segments as needed.
func (s *Store) appendLocked(ctx context.Context, hostID, source string, lines []storedLine, now time.Time) error {
	key := hostID + "|" + source
	current := s.open[key]
	if current != nil && (current.row.Hour != hourKey(now) || current.row.Bytes >= maxSegmentBytes) {
		s.closeLocked(ctx, key)
		current = nil
	}
	if current == nil {
		id := uuid.NewString()
		relative := path.Join(safeName(hostID), safeName(source), hourKey(now)+"-"+id[:8]+".jsonl")
		if err := os.MkdirAll(filepath.Dir(s.abs(relative)), 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(s.abs(relative), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		current = &openSegment{row: Segment{ID: id, HostID: hostID, Source: source, File: relative, Hour: hourKey(now)}, file: file}
		if err = s.insertSegmentLocked(ctx, current.row); err != nil {
			file.Close()
			return err
		}
		s.open[key] = current
	}
	buffer := make([]byte, 0, 256*len(lines))
	for _, line := range lines {
		raw, err := json.Marshal(line)
		if err != nil {
			continue
		}
		buffer = append(append(buffer, raw...), '\n')
		at := parseStamp(line.At)
		if current.row.FromAt.IsZero() || at.Before(current.row.FromAt) {
			current.row.FromAt = at
		}
		if at.After(current.row.ToAt) {
			current.row.ToAt = at
		}
		current.row.Lines++
		switch line.Level {
		case LevelError:
			current.row.Errors++
		case LevelWarning:
			current.row.Warnings++
		}
	}
	if _, err := current.file.Write(buffer); err != nil {
		return err
	}
	current.row.Bytes += int64(len(buffer))
	current.row.DiskBytes = current.row.Bytes
	return s.updateSegmentLocked(ctx, current.row)
}

// closeLocked compresses an open segment and writes its word filter. A
// failure leaves the plain file in place (it is still readable).
func (s *Store) closeLocked(ctx context.Context, key string) {
	current := s.open[key]
	if current == nil {
		return
	}
	delete(s.open, key)
	_ = current.file.Close()
	row := current.row
	if err := s.compress(&row); err != nil {
		log.Printf("operational logs: closing %s: %v", row.File, err)
	}
	row.Closed = true
	if err := s.updateSegmentLocked(ctx, row); err != nil {
		log.Printf("operational logs: closing %s: %v", row.File, err)
	}
}

func (s *Store) compress(row *Segment) error {
	plain := s.abs(row.File)
	input, err := os.Open(plain)
	if err != nil {
		return err
	}
	packedPath := strings.TrimSuffix(row.File, ".jsonl") + ".jsonl.gz"
	output, err := os.OpenFile(s.abs(packedPath)+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		input.Close()
		return err
	}
	filter := newBloom(row.Bytes)
	writer := gzip.NewWriter(output)
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		raw := scanner.Bytes()
		var line storedLine
		if json.Unmarshal(raw, &line) == nil {
			for _, gram := range grams(line.Message) {
				filter.add(gram)
			}
		}
		if _, err = writer.Write(append(raw, '\n')); err != nil {
			break
		}
	}
	if err == nil {
		err = scanner.Err()
	}
	if closeErr := writer.Close(); err == nil {
		err = closeErr
	}
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	// Closed before the plain file is removed (Windows refuses otherwise).
	_ = input.Close()
	if err != nil {
		_ = os.Remove(s.abs(packedPath) + ".tmp")
		return err
	}
	if err = os.WriteFile(s.abs(bloomPath(packedPath)), filter.marshal(), 0o600); err != nil {
		_ = os.Remove(s.abs(packedPath) + ".tmp")
		return err
	}
	if err = os.Rename(s.abs(packedPath)+".tmp", s.abs(packedPath)); err != nil {
		return err
	}
	_ = os.Remove(plain)
	row.File = packedPath
	row.DiskBytes = fileSize(s.abs(packedPath)) + fileSize(s.abs(bloomPath(packedPath)))
	return nil
}

func bloomPath(segmentFile string) string {
	return strings.TrimSuffix(segmentFile, ".jsonl.gz") + ".bloom"
}

func fileSize(name string) int64 {
	info, err := os.Stat(name)
	if err != nil {
		return 0
	}
	return info.Size()
}

// readFilter returns a closed segment's word filter, or nil (read it all).
func (s *Store) readFilter(row Segment) *bloom {
	if !strings.HasSuffix(row.File, ".jsonl.gz") {
		return nil
	}
	raw, err := os.ReadFile(s.abs(bloomPath(row.File)))
	if err != nil {
		return nil
	}
	return unmarshalBloom(raw)
}

// eachLine calls visit for every line of a segment in file order, with its
// index, until visit returns false.
func (s *Store) eachLine(row Segment, visit func(index int, line storedLine, raw int) bool) error {
	file, err := os.Open(s.abs(row.File))
	if errors.Is(err, os.ErrNotExist) && !strings.HasSuffix(row.File, ".gz") {
		// Closed while we looked it up.
		file, err = os.Open(s.abs(strings.TrimSuffix(row.File, ".jsonl") + ".jsonl.gz"))
		row.File += ".gz"
	}
	if err != nil {
		return err
	}
	defer file.Close()
	var reader io.Reader = file
	if strings.HasSuffix(row.File, ".gz") {
		unpacked, err := gzip.NewReader(file)
		if err != nil {
			return err
		}
		defer unpacked.Close()
		reader = unpacked
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	index := 0
	for scanner.Scan() {
		var line storedLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			index++
			continue
		}
		if !visit(index, line, len(scanner.Bytes())+1) {
			return nil
		}
		index++
	}
	return scanner.Err()
}

// removeSegmentLocked deletes a segment's files and index row.
func (s *Store) removeSegmentLocked(ctx context.Context, row Segment) error {
	if current := s.open[row.HostID+"|"+row.Source]; current != nil && current.row.ID == row.ID {
		_ = current.file.Close()
		delete(s.open, row.HostID+"|"+row.Source)
	}
	for _, name := range []string{row.File, strings.TrimSuffix(row.File, ".jsonl") + ".jsonl.gz", bloomPath(strings.TrimSuffix(row.File, ".gz") + ".gz")} {
		if err := os.Remove(s.abs(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM log_segments WHERE id = ?`, row.ID)
	return err
}
