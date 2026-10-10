package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
)

func downloadTestGateway(h *FileDownloadHandler, denied bool) *server.Gateway {
	g := server.NewGateway(server.Config{Authenticate: func(context.Context, *http.Request) (server.Principal, error) {
		return server.Principal{ID: "member", Role: "member"}, nil
	}, Authorize: func(context.Context, server.Principal, *http.Request) error {
		if denied {
			return errors.New("host access denied")
		}
		return nil
	}})
	g.API().GET("/hosts/:hostId/files/download", h.Serve)
	return g
}

func TestNativeFileDownloadStreamsIncreasingSizesAndCleansStaging(t *testing.T) {
	for _, size := range []int64{16 << 20, 32 << 20, 128 << 20} {
		t.Run(string(rune('A'+size/(16<<20))), func(t *testing.T) {
			root := t.TempDir()
			if !downloadSpaceAvailable(root) {
				t.Skip("staging safety budget unavailable")
			}
			h := NewFileDownloadHandler(func(ctx context.Context, actor hosts.User, host, remote, destination string) (int64, string, error) {
				if actor.ID != "member" || host != "allowed" || remote != "/fixture/a.txt" {
					t.Fatal("target or actor lost")
				}
				file, err := os.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, 0600)
				if err != nil {
					return 0, "", err
				}
				defer file.Close()
				digest := sha256.New()
				written, err := io.CopyBuffer(io.MultiWriter(file, digest), io.LimitReader(repeatedByteReader{}, size), make([]byte, 64<<10))
				return written, hex.EncodeToString(digest.Sum(nil)), err
			})
			h.TempDir = root
			s := httptest.NewServer(downloadTestGateway(h, false))
			defer s.Close()
			response, err := http.Get(s.URL + "/api/v8/hosts/allowed/files/download?path=/fixture/a.txt")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != 200 || response.ContentLength != size || !strings.HasPrefix(response.Header.Get("Content-Disposition"), "attachment;") {
				t.Fatalf("status=%d headers=%v", response.StatusCode, response.Header)
			}
			digest := sha256.New()
			received, err := io.CopyBuffer(digest, response.Body, make([]byte, 64<<10))
			if err != nil || received != size || hex.EncodeToString(digest.Sum(nil)) != response.Header.Get("X-Content-SHA256") {
				t.Fatalf("received=%d error=%v", received, err)
			}
			response.Body.Close()
			// Wait for the server request to finish its deferred cleanup.
			for i := 0; i < 100; i++ {
				entries, _ := os.ReadDir(root)
				if len(entries) == 0 {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("staging file leaked")
		})
	}
}

type repeatedByteReader struct{}

func (repeatedByteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestNativeFileDownloadRejectsHostAccessAndPreparationFailure(t *testing.T) {
	called := false
	h := NewFileDownloadHandler(func(context.Context, hosts.User, string, string, string) (int64, string, error) {
		called = true
		return 0, "", errors.New("remote unavailable")
	})
	h.TempDir = t.TempDir()
	request := httptest.NewRequest("GET", "/api/v8/hosts/denied/files/download?path=/etc/secret", nil)
	writer := httptest.NewRecorder()
	downloadTestGateway(h, true).ServeHTTP(writer, request)
	if writer.Code != http.StatusForbidden || called {
		t.Fatal("unauthorized request reached executor")
	}
	writer = httptest.NewRecorder()
	downloadTestGateway(h, false).ServeHTTP(writer, request)
	if writer.Code != http.StatusBadGateway || writer.Header().Get("Content-Disposition") != "" {
		t.Fatalf("failed preparation offered an attachment: %d", writer.Code)
	}
	entries, _ := os.ReadDir(h.TempDir)
	if len(entries) != 0 {
		t.Fatal("failed staging retained")
	}
}

func TestNativeFileDownloadCapacityAndCanceledPreparation(t *testing.T) {
	h := NewFileDownloadHandler(func(context.Context, hosts.User, string, string, string) (int64, string, error) {
		t.Fatal("busy request reached executor")
		return 0, "", nil
	})
	h.TempDir = t.TempDir()
	h.slots <- struct{}{}
	h.slots <- struct{}{}
	writer := httptest.NewRecorder()
	downloadTestGateway(h, false).ServeHTTP(writer, httptest.NewRequest("GET", "/api/v8/hosts/allowed/files/download?path=/fixture/a.txt", nil))
	if writer.Code != http.StatusTooManyRequests {
		t.Fatalf("busy status=%d", writer.Code)
	}
	started := make(chan struct{})
	done := make(chan struct{})
	h = NewFileDownloadHandler(func(ctx context.Context, _ hosts.User, _, _, destination string) (int64, string, error) {
		if err := os.WriteFile(destination, []byte("partial"), 0600); err != nil {
			return 0, "", err
		}
		close(started)
		<-ctx.Done()
		return 0, "", ctx.Err()
	})
	h.TempDir = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/api/v8/hosts/allowed/files/download?path=/fixture/a.txt", nil).WithContext(ctx)
	go func() { defer close(done); downloadTestGateway(h, false).ServeHTTP(httptest.NewRecorder(), request) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("preparation did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not release request")
	}
	entries, _ := os.ReadDir(h.TempDir)
	if len(entries) != 0 || len(h.slots) != 0 {
		t.Fatal("cancellation leaked staging or slot")
	}
}

func TestDownloadDeadlineRenewsOnProgressButHasHardLifetime(t *testing.T) {
	start := time.Unix(1000, 0)
	now := start
	var deadlines []time.Time
	r := &downloadDeadlineReader{ReadSeeker: strings.NewReader("abcd"), now: func() time.Time { return now }, until: start.Add(2 * time.Hour), set: func(d time.Time) error { deadlines = append(deadlines, d); return nil }}
	buf := make([]byte, 1)
	if n, err := r.Read(buf); n != 1 || err != nil {
		t.Fatalf("first read %d %v", n, err)
	}
	now = start.Add(4 * time.Minute)
	if n, err := r.Read(buf); n != 1 || err != nil {
		t.Fatalf("progress read %d %v", n, err)
	}
	if !deadlines[1].Equal(now.Add(5 * time.Minute)) {
		t.Fatal("active download did not renew idle deadline")
	}
	now = r.until.Add(-time.Minute)
	if _, err := r.Read(buf); err != nil {
		t.Fatal(err)
	}
	if !deadlines[2].Equal(r.until) {
		t.Fatal("idle extension exceeded hard lifetime")
	}
	now = r.until
	if n, err := r.Read(buf); n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired download %d %v", n, err)
	}
	if len(deadlines) != 3 {
		t.Fatal("expired request touched transport or source")
	}
}

func TestDownloadDeadlineFailureDoesNotConsumeSourceAndSeekWorks(t *testing.T) {
	now := time.Now()
	source := strings.NewReader("abcd")
	refusal := errors.New("transport unavailable")
	r := &downloadDeadlineReader{ReadSeeker: source, now: func() time.Time { return now }, until: now.Add(time.Hour), set: func(time.Time) error { return refusal }}
	if n, err := r.Read(make([]byte, 1)); n != 0 || !errors.Is(err, refusal) {
		t.Fatal("transport failure consumed source")
	}
	position, _ := source.Seek(0, io.SeekCurrent)
	if position != 0 {
		t.Fatal("source advanced on failed deadline")
	}
	r.set = func(time.Time) error { return nil }
	r.Seek(2, io.SeekStart)
	b := make([]byte, 1)
	if n, err := r.Read(b); n != 1 || err != nil || b[0] != 'c' {
		t.Fatal("range positioning changed")
	}
}
