package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type JournalStore struct {
	Path string
	mu   sync.Mutex
}

func (s *JournalStore) Load() ([]JournalEntry, error) {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadUnlocked()
}

func (s *JournalStore) loadUnlocked() ([]JournalEntry, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []JournalEntry
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *JournalStore) Save(entries []JournalEntry) error {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveUnlocked(entries)
}

func (s *JournalStore) saveUnlocked(entries []JournalEntry) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".journal-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(data)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, s.Path)
}

func (s *JournalStore) Append(entry JournalEntry) error {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	entries = append(entries, sanitizeJournal(entry))
	return s.saveUnlocked(entries)
}

func sanitizeJournal(entry JournalEntry) JournalEntry {
	entry.ErrorMessage = Redact(entry.ErrorMessage)
	return entry
}

type InventoryStore struct {
	Path string
	mu   sync.Mutex
}

func (s *InventoryStore) Load() ([]InventoryRecord, error) {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var records []InventoryRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, err
	}
	return records, nil
}

func (s *InventoryStore) Save(records []InventoryRecord) error {
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".inventory-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_ = tmp.Chmod(0o600)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, s.Path)
}

func (s *InventoryStore) Upsert(record InventoryRecord) error {
	record.RecordedAt = time.Now().UTC()
	if s == nil || strings.TrimSpace(s.Path) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, readErr := os.ReadFile(s.Path)
	var records []InventoryRecord
	err := readErr
	if errors.Is(readErr, os.ErrNotExist) {
		err = nil
	} else if err == nil && len(strings.TrimSpace(string(data))) > 0 {
		err = json.Unmarshal(data, &records)
	}
	if err != nil {
		return err
	}
	found := false
	for i := range records {
		if records[i].Component == record.Component {
			records[i] = record
			found = true
			break
		}
	}
	if !found {
		records = append(records, record)
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".inventory-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_ = tmp.Chmod(0o600)
	if _, err = tmp.Write(encoded); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, s.Path)
}

type ReleaseArtifact struct {
	Path   string
	SHA256 string
	Size   int64
}

func VerifyFileSHA256(path string, expected string, maxBytes int64) (ReleaseArtifact, error) {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if !isSHA256(expected) {
		return ReleaseArtifact{}, wrap(ErrReleaseChecksumFailed, "sha256 格式无效", nil)
	}
	file, err := os.Open(path)
	if err != nil {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "无法打开 release artifact", err)
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return ReleaseArtifact{}, err
	}
	if maxBytes > 0 && stat.Size() > maxBytes {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release artifact 超出大小限制", nil)
	}
	var reader io.Reader = file
	if maxBytes > 0 {
		reader = io.LimitReader(file, maxBytes+1)
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, reader); err != nil {
		return ReleaseArtifact{}, err
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != expected {
		return ReleaseArtifact{}, wrap(ErrReleaseChecksumFailed, "release artifact sha256 不匹配", fmt.Errorf("expected %s got %s", expected, actual))
	}
	return ReleaseArtifact{Path: path, SHA256: actual, Size: stat.Size()}, nil
}

var secretMarkers = []string{"password", "secret", "token", "api_key", "apikey", "private_key", "credential"}

func Redact(value string) string {
	result := value
	for _, marker := range secretMarkers {
		lower := strings.ToLower(result)
		index := strings.Index(lower, marker)
		if index < 0 {
			continue
		}
		start := index + len(marker)
		for start < len(result) && (result[start] == ' ' || result[start] == '=' || result[start] == ':' || result[start] == '"') {
			start++
		}
		end := start
		for end < len(result) && result[end] != ' ' && result[end] != '\n' && result[end] != ',' && result[end] != '"' {
			end++
		}
		if end > start {
			result = result[:start] + "[REDACTED]" + result[end:]
		}
	}
	return result
}
