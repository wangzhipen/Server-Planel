package oplog

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Sealing, holds and archives of segments (log audit design LA5).

func (s *Store) held(row Segment) bool { return s.Held != nil && s.Held(row) }

// SegmentDigest is a closed segment with the SHA-256 of its file.
type SegmentDigest struct {
	ID     string    `json:"id"`
	HostID string    `json:"hostId"`
	Source string    `json:"source"`
	File   string    `json:"file"`
	FromAt time.Time `json:"from"`
	ToAt   time.Time `json:"to"`
	Lines  int64     `json:"lines"`
	Bytes  int64     `json:"bytes"`
	SHA256 string    `json:"sha256"`
}

func fileDigest(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// closedBetween lists closed segments opened in [from, to).
func (s *Store) closedBetween(ctx context.Context, from, to time.Time) ([]Segment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+segmentColumns+` FROM log_segments WHERE closed = 1 AND from_at >= ? AND from_at < ? ORDER BY from_at, id`, stamp(from), stamp(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Segment{}
	for rows.Next() {
		item, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Digests hashes the closed segments opened in [from, to) for a daily seal.
// Segments still open are counted in open and left for the next seal.
func (s *Store) Digests(ctx context.Context, from, to time.Time) ([]SegmentDigest, int, error) {
	rows, err := s.closedBetween(ctx, from, to)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SegmentDigest, 0, len(rows))
	for _, row := range rows {
		sum, err := fileDigest(s.abs(row.File))
		if err != nil {
			continue // removed meanwhile
		}
		out = append(out, SegmentDigest{ID: row.ID, HostID: row.HostID, Source: row.Source, File: row.File, FromAt: row.FromAt, ToAt: row.ToAt, Lines: row.Lines, Bytes: row.Bytes, SHA256: sum})
	}
	var open int
	s.mu.Lock()
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM log_segments WHERE closed = 0 AND from_at >= ? AND from_at < ?`, stamp(from), stamp(to)).Scan(&open)
	s.mu.Unlock()
	return out, open, err
}

// Digest hashes one segment's file now; exists is false when it is gone.
func (s *Store) Digest(ctx context.Context, id string) (string, bool, error) {
	s.mu.Lock()
	if err := s.ensureLocked(ctx); err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	row, err := s.segmentLocked(ctx, id)
	s.mu.Unlock()
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	sum, err := fileDigest(s.abs(row.File))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	return sum, err == nil, err
}

// Expiring lists closed segments that retention removes within the given
// time (to archive them first).
func (s *Store) Expiring(ctx context.Context, within time.Duration) ([]Segment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	settings, err := s.settingsLocked(ctx)
	if err != nil {
		return nil, err
	}
	cutoff := s.now().AddDate(0, 0, -settings.RetentionDays).Add(within)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+segmentColumns+` FROM log_segments WHERE closed = 1 AND to_at < ? ORDER BY to_at, id`, stamp(cutoff))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Segment{}
	for rows.Next() {
		item, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// OpenSegment opens a closed segment's compressed file.
func (s *Store) OpenSegment(ctx context.Context, id string) (io.ReadCloser, Segment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, Segment{}, err
	}
	row, err := s.segmentLocked(ctx, id)
	if err != nil {
		return nil, row, err
	}
	if !row.Closed || !strings.HasSuffix(row.File, ".jsonl.gz") {
		return nil, row, ErrInvalid
	}
	file, err := os.Open(s.abs(row.File))
	return file, row, err
}

// HasSegment says whether a segment is in the index.
func (s *Store) HasSegment(ctx context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return false, err
	}
	_, err := s.segmentLocked(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ImportSegment puts an archived segment (its compressed file) back so it
// can be searched again. The caller checked its hash; Keep decides how long
// it stays.
func (s *Store) ImportSegment(ctx context.Context, row Segment, packed []byte) error {
	if row.ID == "" || row.HostID == "" || row.Source == "" {
		return ErrInvalid
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return ErrInvalid
	}
	filter := newBloom(row.Bytes)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var line storedLine
		if json.Unmarshal(scanner.Bytes(), &line) == nil {
			for _, gram := range grams(line.Message) {
				filter.add(gram)
			}
		}
	}
	if err = scanner.Err(); err != nil {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return err
	}
	if _, err := s.segmentLocked(ctx, row.ID); err == nil {
		return nil // already there
	}
	relative := path.Join(safeName(row.HostID), safeName(row.Source), row.Hour+"-"+safeName(row.ID)+"-imported.jsonl.gz")
	if err := os.MkdirAll(filepath.Dir(s.abs(relative)), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.abs(relative), packed, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(s.abs(bloomPath(relative)), filter.marshal(), 0o600); err != nil {
		_ = os.Remove(s.abs(relative))
		return err
	}
	row.File, row.Closed = relative, true
	row.DiskBytes = int64(len(packed)) + fileSize(s.abs(bloomPath(relative)))
	if err := s.insertSegmentLocked(ctx, row); err != nil {
		_ = os.Remove(s.abs(relative))
		_ = os.Remove(s.abs(bloomPath(relative)))
		return err
	}
	return nil
}
