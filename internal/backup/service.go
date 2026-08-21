package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUnavailable = errors.New("backup center is unavailable")
	ErrInvalid     = errors.New("backup request is invalid")
	ErrNotFound    = errors.New("backup does not exist")
	ErrChecksum    = errors.New("backup checksum mismatch")
)

type Store interface {
	Create(context.Context, Record) error
	Get(context.Context, string) (Record, error)
	List(context.Context, int) ([]Record, error)
}

type Service struct {
	Store     Store
	Directory string
	Sources   map[Kind]string
	Now       func() time.Time
}

func NewService(store Store, directory string, sources map[Kind]string) *Service {
	return &Service{Store: store, Directory: directory, Sources: sources, Now: time.Now}
}

func (s *Service) Create(ctx context.Context, kind Kind) (Record, error) {
	if s == nil || s.Store == nil || strings.TrimSpace(s.Directory) == "" {
		return Record{}, ErrUnavailable
	}
	source := s.Sources[kind]
	if source == "" || !validKind(kind) {
		return Record{}, ErrInvalid
	}
	input, err := os.Open(source)
	if err != nil {
		return Record{}, err
	}
	defer input.Close()
	if err := os.MkdirAll(s.Directory, 0o750); err != nil {
		return Record{}, err
	}
	now := s.Now().UTC()
	id := uuid.NewString()
	name := fmt.Sprintf("%s-%s-%s.bak", kind, now.Format("20060102T150405Z"), id)
	destination := filepath.Join(s.Directory, name)
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Record{}, err
	}
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(output, hash), input)
	closeErr := output.Close()
	if copyErr != nil {
		return Record{}, copyErr
	}
	if closeErr != nil {
		return Record{}, closeErr
	}
	record := Record{ID: id, Kind: string(kind), Name: name, Path: destination, SHA256: fmt.Sprintf("%x", hash.Sum(nil)), Size: size, CreatedAt: now}
	if err := s.Store.Create(ctx, record); err != nil {
		return Record{}, err
	}
	return record, nil
}

func (s *Service) List(ctx context.Context, limit int) ([]Record, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	return s.Store.List(ctx, limit)
}

// Restore atomically replaces the configured source for the backup kind. The
// destination is server-owned and never supplied by a browser request.
func (s *Service) Restore(ctx context.Context, id string) (Record, error) {
	if s == nil || s.Store == nil {
		return Record{}, ErrUnavailable
	}
	record, err := s.Store.Get(ctx, id)
	if err != nil {
		return Record{}, ErrNotFound
	}
	source := s.Sources[Kind(record.Kind)]
	if source == "" {
		return Record{}, ErrInvalid
	}
	input, err := os.Open(record.Path)
	if err != nil {
		return Record{}, err
	}
	defer input.Close()
	temp := source + ".restore-" + uuid.NewString()
	defer os.Remove(temp)
	output, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Record{}, err
	}
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(output, hash), input); err != nil {
		_ = output.Close()
		return Record{}, err
	}
	if err = output.Close(); err != nil {
		return Record{}, err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != strings.ToLower(strings.TrimSpace(record.SHA256)) {
		return Record{}, ErrChecksum
	}
	if err = os.Rename(temp, source); err != nil {
		return Record{}, err
	}
	return record, nil
}

func validKind(kind Kind) bool {
	return kind == Database || kind == Configuration || kind == AgentConfig
}
