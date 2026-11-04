package vmlab

import (
	"context"
	"io"
	"os"
	"time"
)

type imageVerification struct {
	info     os.FileInfo
	expected string
	valid    bool
}

func sameImage(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime() && a.Mode() == b.Mode()
}
func (s *ImageStore) recordVerified(path, expected string) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	if s.verified == nil {
		s.verified = map[string]imageVerification{}
	}
	s.verified[path] = imageVerification{info, expected, true}
}

// The list never opens image contents. A cold or changed identity is checked
// asynchronously once, with one disk reader and a two-minute budget.
func (s *ImageStore) cachedOrSchedule(path, expected string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	if old, ok := s.verified[path]; ok && old.expected == expected && sameImage(old.info, info) {
		return old.valid
	}
	if s.checking == nil {
		s.checking = map[string]bool{}
		if s.verified == nil {
			s.verified = map[string]imageVerification{}
		}
		s.verifySlots = make(chan struct{}, 1)
	}
	if s.checking[path] {
		return false
	}
	s.checking[path] = true
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		select {
		case s.verifySlots <- struct{}{}:
		case <-ctx.Done():
			s.verifyMu.Lock()
			delete(s.checking, path)
			s.verifyMu.Unlock()
			return
		}
		valid, err := verifyImageFileContext(ctx, path, expected)
		after, statErr := os.Lstat(path)
		<-s.verifySlots
		s.verifyMu.Lock()
		defer s.verifyMu.Unlock()
		delete(s.checking, path)
		if statErr == nil && sameImage(info, after) {
			s.verified[path] = imageVerification{info, expected, err == nil && valid}
		}
	}()
	return false
}

type imageContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *imageContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
