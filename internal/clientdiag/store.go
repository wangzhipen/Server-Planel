// Package clientdiag keeps diagnostics the Windows client uploads to its own
// panel (plan C10): the client's logs and connection checks, already
// redacted on the user's computer, for an administrator to read when helping.
// Files are kept 14 days, at most 20 MB each and 500 MB in all.
package clientdiag

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxFile   = 20 << 20
	MaxTotal  = 500 << 20
	Retention = 14 * 24 * time.Hour
)

var (
	ErrTooLarge  = errors.New("diagnostics are larger than 20 MB")
	ErrNotZip    = errors.New("diagnostics must be the zip file the client makes")
	ErrNotFound  = errors.New("diagnostics not found")
	ErrFull      = errors.New("the panel keeps at most 500 MB of client diagnostics; delete some first")
	ErrNoStorage = errors.New("client diagnostics are not available on this panel")
	validID      = regexp.MustCompile(`^[a-f0-9]{24}$`)
	allowedNames = regexp.MustCompile(`^(summary\.txt|[A-Za-z0-9._-]+\.log(\.\d+)?)$`)
)

// Entry describes one upload.
type Entry struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	Note      string    `json:"note,omitempty"`
	Version   string    `json:"version,omitempty"`
	Size      int64     `json:"size"`
	Files     []string  `json:"files"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Store keeps uploads as <id>.zip with <id>.json beside it.
type Store struct {
	Dir string
	Now func() time.Time
	mu  sync.Mutex
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Save checks and keeps one upload.
func (s *Store) Save(userID, username, note, version string, body io.Reader) (Entry, error) {
	if s == nil || s.Dir == "" {
		return Entry{}, ErrNoStorage
	}
	data, err := io.ReadAll(io.LimitReader(body, MaxFile+1))
	if err != nil {
		return Entry{}, err
	}
	if len(data) > MaxFile {
		return Entry{}, ErrTooLarge
	}
	files, err := zipNames(data)
	if err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Entry{}, err
	}
	_, total := s.listLocked()
	if total+int64(len(data)) > MaxTotal {
		return Entry{}, ErrFull
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return Entry{}, err
	}
	now := s.now()
	entry := Entry{ID: hex.EncodeToString(raw), UserID: userID, Username: username, Note: clip(note, 300), Version: clip(version, 40), Size: int64(len(data)), Files: files, CreatedAt: now, ExpiresAt: now.Add(Retention)}
	if err := os.WriteFile(s.path(entry.ID, ".zip"), data, 0o600); err != nil {
		return Entry{}, err
	}
	meta, _ := json.Marshal(entry)
	if err := os.WriteFile(s.path(entry.ID, ".json"), meta, 0o600); err != nil {
		_ = os.Remove(s.path(entry.ID, ".zip"))
		return Entry{}, err
	}
	return entry, nil
}

// zipNames reads the archive's file names: only the client's own files are taken.
func zipNames(data []byte) ([]string, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrNotZip
	}
	names := []string{}
	var unpacked uint64
	for _, file := range archive.File {
		if !allowedNames.MatchString(file.Name) {
			return nil, ErrNotZip
		}
		unpacked += file.UncompressedSize64
		names = append(names, file.Name)
	}
	if len(names) == 0 || unpacked > 10*MaxFile {
		return nil, ErrNotZip
	}
	return names, nil
}

// List is every upload still kept, newest first; expired ones are removed.
func (s *Store) List() ([]Entry, error) {
	if s == nil || s.Dir == "" {
		return nil, ErrNoStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, _ := s.listLocked()
	return entries, nil
}

func (s *Store) listLocked() ([]Entry, int64) {
	files, _ := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	entries := []Entry{}
	var total int64
	now := s.now()
	for _, file := range files {
		raw, err := os.ReadFile(file)
		var entry Entry
		if err != nil || json.Unmarshal(raw, &entry) != nil || !validID.MatchString(entry.ID) {
			continue
		}
		if now.After(entry.ExpiresAt) {
			s.removeLocked(entry.ID)
			continue
		}
		entries = append(entries, entry)
		total += entry.Size
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].CreatedAt.After(entries[b].CreatedAt) })
	return entries, total
}

// Open returns an upload's file for download.
func (s *Store) Open(id string) (Entry, *os.File, error) {
	if s == nil || s.Dir == "" {
		return Entry{}, nil, ErrNoStorage
	}
	if !validID.MatchString(id) {
		return Entry{}, nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path(id, ".json"))
	var entry Entry
	if err != nil || json.Unmarshal(raw, &entry) != nil || s.now().After(entry.ExpiresAt) {
		return Entry{}, nil, ErrNotFound
	}
	file, err := os.Open(s.path(id, ".zip"))
	if err != nil {
		return Entry{}, nil, ErrNotFound
	}
	return entry, file, nil
}

// Delete removes an upload.
func (s *Store) Delete(id string) (Entry, error) {
	if s == nil || s.Dir == "" {
		return Entry{}, ErrNoStorage
	}
	if !validID.MatchString(id) {
		return Entry{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path(id, ".json"))
	var entry Entry
	if err != nil || json.Unmarshal(raw, &entry) != nil {
		return Entry{}, ErrNotFound
	}
	s.removeLocked(id)
	return entry, nil
}

func (s *Store) removeLocked(id string) {
	_ = os.Remove(s.path(id, ".zip"))
	_ = os.Remove(s.path(id, ".json"))
}

func (s *Store) path(id, extension string) string {
	return filepath.Join(s.Dir, id+extension)
}

func clip(value string, limit int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
	if len(value) > limit {
		return value[:limit]
	}
	return value
}
