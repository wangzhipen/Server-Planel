//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalRootsStayInside(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "a.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	setGrantedRoots([]LocalRoot{{ID: "r1", Path: root}})
	defer setGrantedRoots(nil)
	for _, bad := range []string{"..", "../x", `sub\..\..`, `C:\Windows`, `\Windows`, "/etc"} {
		if _, _, err := resolveLocal("r1", bad); err == nil {
			t.Fatalf("%q was let out", bad)
		}
	}
	if _, _, err := resolveLocal("nope", ""); err == nil {
		t.Fatal("an unknown folder was accepted")
	}
	entries, err := listLocal("r1", "sub")
	if err != nil || len(entries) != 1 || entries[0].Path != "sub/a.txt" || entries[0].Size != 2 {
		t.Fatalf("entries %+v %v", entries, err)
	}
	top, err := listLocal("r1", "")
	if err != nil || len(top) != 1 || !top[0].Dir {
		t.Fatalf("top %+v %v", top, err)
	}
	dest, err := saveDestination("r1", "sub", "a.txt")
	if err != nil || filepath.Base(dest) != "a (2).txt" {
		t.Fatalf("dest %q %v", dest, err)
	}
	if _, err := saveDestination("r1", "missing", "a.txt"); err == nil {
		t.Fatal("saved into a missing folder")
	}
}

func TestDownloadResumesAfterABreak(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), 64<<10) // 1 MiB
	sum := sha256.Sum256(content)
	checksum := hex.EncodeToString(sum[:])
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("ETag", `"`+checksum+`"`)
		writer.Header().Set("X-Content-SHA256", checksum)
		if requests.Add(1) == 1 {
			// Send part of the file, then drop the connection.
			writer.Header().Set("Content-Length", "1048576")
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(content[:300<<10])
			writer.(http.Flusher).Flush()
			connection, _, _ := writer.(http.Hijacker).Hijack()
			connection.Close()
			return
		}
		http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(content))
	}))
	defer server.Close()
	resumePause = 10 * time.Millisecond
	dest := filepath.Join(t.TempDir(), "file.bin")
	request, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	if err := fetchToFile(context.Background(), server.Client(), request, dest, 5*time.Second, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(saved, content) {
		t.Fatalf("saved %d bytes, %v", len(saved), err)
	}
	if requests.Load() != 2 {
		t.Fatalf("%d requests", requests.Load())
	}
}

func TestRateLimiterHoldsBack(t *testing.T) {
	limiter := &rateLimiter{}
	limiter.set(100 << 10)
	started := time.Now()
	for i := 0; i < 4; i++ {
		if err := limiter.wait(context.Background(), 50<<10); err != nil {
			t.Fatal(err)
		}
	}
	// 200 KiB at 100 KiB/s with nothing saved up takes about two seconds.
	if elapsed := time.Since(started); elapsed < 1500*time.Millisecond {
		t.Fatalf("took %v", elapsed)
	}
	limiter.set(0)
	if err := limiter.wait(context.Background(), 1<<30); err != nil {
		t.Fatal(err)
	}
}
