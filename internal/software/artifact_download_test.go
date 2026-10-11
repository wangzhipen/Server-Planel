package software

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestArtifactTransportFailuresAreActionableWithoutSignedURLDisclosure(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{&net.DNSError{Err: "secret-token", Name: "private.example"}, "DNS resolution failed"},
		{io.EOF, "upstream closed connection before response"},
		{errors.New("net/http: timeout awaiting response headers"), "response-header timeout"},
		{ErrArtifactSourceForbidden, "redirect source rejected by trusted-source policy"},
		{context.Canceled, "request cancelled"},
	} {
		err := &url.Error{Op: "Get", URL: "https://private.example?token=secret", Err: tc.cause}
		if got := artifactConnectionFailure(err); got != tc.want || strings.Contains(got, "secret") || strings.Contains(got, "private") {
			t.Fatalf("classification=%q want=%q", got, tc.want)
		}
	}
}

// Exercises the production downloader against an interrupted real HTTP body.
// A pinned digest alone does not make appending an unrelated response safe.
func TestArtifactDownloadRecoversInterruptedTransfer(t *testing.T) {
	data := strings.Repeat("official-artifact", 1024)
	sum := sha256.Sum256([]byte(data))
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"release-a"`)
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(200)
			_, _ = w.Write([]byte(data[:4096]))
			w.(http.Flusher).Flush()
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		if r.Header.Get("Range") != "bytes=4096-" || r.Header.Get("If-Range") != `"release-a"` {
			t.Errorf("unsafe resume headers: %v", r.Header)
			http.Error(w, "bad resume", 400)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 4096-%d/%d", len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-4096))
		w.WriteHeader(206)
		_, _ = w.Write([]byte(data[4096:]))
	}))
	defer server.Close()
	m, err := NewArtifactManager(t.TempDir(), 1<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(m.Root, "resume.artifact.part")
	record := ArtifactRecord{SoftwareID: "fixture", Version: "1", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
	if err = m.downloadOne(context.Background(), server.URL, part, record); err != nil {
		t.Fatalf("interrupted download should resume and verify, got %v", err)
	}
	got, err := os.ReadFile(strings.TrimSuffix(part, ".part"))
	if err != nil || string(got) != data {
		t.Fatalf("wrong promoted artifact: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("attempts=%d", calls.Load())
	}
}

func TestArtifactResumeRejectsChangedIdentity(t *testing.T) {
	for _, behavior := range []string{"ignored-range", "changed-etag", "wrong-offset"} {
		t.Run(behavior, func(t *testing.T) {
			data := "new verified complete release"
			sum := sha256.Sum256([]byte(data))
			record := ArtifactRecord{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
			m, err := NewArtifactManager(t.TempDir(), 1<<20, 0)
			if err != nil {
				t.Fatal(err)
			}
			m.downloadPolicy = &artifactDownloadPolicy{time.Second, time.Second, time.Millisecond, 3}
			part := filepath.Join(m.Root, "identity.artifact.part")
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				w.Header().Set("ETag", `"new"`)
				if call == 1 && behavior != "ignored-range" {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 4-%d/%d", len(data)-1, len(data)))
					if behavior == "wrong-offset" {
						w.Header().Set("ETag", `"old"`)
						w.Header().Set("Content-Range", fmt.Sprintf("bytes 3-%d/%d", len(data)-1, len(data)))
					}
					w.WriteHeader(206)
					_, _ = w.Write([]byte(data[4:]))
					return
				}
				if call > 1 && r.Header.Get("Range") != "" {
					t.Error("invalid partial must restart instead of append")
				}
				_, _ = w.Write([]byte(data))
			}))
			defer server.Close()
			if err = os.WriteFile(part, []byte("OLD!"), 0600); err != nil {
				t.Fatal(err)
			}
			meta, _ := json.Marshal(artifactPartial{server.URL, record.SHA256, `"old"`, int64(len(data))})
			if err = os.WriteFile(part+".json", meta, 0600); err != nil {
				t.Fatal(err)
			}
			if err = m.downloadOne(context.Background(), server.URL, part, record); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(strings.TrimSuffix(part, ".part"))
			if err != nil || string(got) != data {
				t.Fatalf("corrupt artifact: %q %v", got, err)
			}
		})
	}
}

func TestArtifactDownloadFailureBoundaries(t *testing.T) {
	for _, scenario := range []string{"idle", "cancel", "checksum", "forbidden", "capacity"} {
		t.Run(scenario, func(t *testing.T) {
			m, err := NewArtifactManager(t.TempDir(), 1<<20, 0)
			if err != nil {
				t.Fatal(err)
			}
			m.downloadPolicy = &artifactDownloadPolicy{time.Second, 30 * time.Millisecond, time.Millisecond, 2}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if scenario == "forbidden" {
					w.WriteHeader(403)
					return
				}
				if scenario == "capacity" {
					w.Header().Set("Content-Length", "2097152")
					w.WriteHeader(200)
					return
				}
				if scenario == "idle" || scenario == "cancel" {
					w.Header().Set("Content-Length", "10")
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				_, _ = w.Write([]byte("wrong digest"))
			}))
			defer server.Close()
			ctx := context.Background()
			if scenario == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 10*time.Millisecond)
				defer cancel()
			}
			part := filepath.Join(m.Root, "failure.artifact.part")
			err = m.downloadOne(ctx, server.URL, part, ArtifactRecord{SHA256: strings.Repeat("0", 64)})
			if err == nil {
				t.Fatal("failure promoted as success")
			}
			if _, statErr := os.Stat(strings.TrimSuffix(part, ".part")); !os.IsNotExist(statErr) {
				t.Fatal("failed artifact promoted")
			}
			if scenario == "cancel" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if scenario == "idle" && (calls.Load() != 2 || !strings.Contains(err.Error(), "no download progress")) {
				t.Fatalf("wrong stall behavior: calls=%d err=%v", calls.Load(), err)
			}
			if scenario != "idle" && calls.Load() != 1 {
				t.Fatalf("non-retryable failure retried %d times", calls.Load())
			}
		})
	}
}

func TestArtifactCleanupKeepsActivePartialsAndUnownedFiles(t *testing.T) {
	m, err := NewArtifactManager(t.TempDir(), 1<<20, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	record := ArtifactRecord{SoftwareID: "fixture", Version: "1", SHA256: strings.Repeat("0", 64)}
	key := m.Acquire(record)
	defer m.Release(key)
	for _, name := range []string{key + ".artifact", key + ".artifact.part", key + ".artifact.part.json", "notes.txt"} {
		p := filepath.Join(m.Root, name)
		if err = os.WriteFile(p, []byte("protected"), 0600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		if err = os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.Cleanup(time.Now()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(m.Root)
	if err != nil || len(entries) != 4 {
		t.Fatalf("maintenance removed active/unowned files: %v %v", entries, err)
	}
}

func TestArtifactRetryAfterIsBounded(t *testing.T) {
	now := time.Now().UTC()
	for _, test := range []struct {
		value    string
		expected time.Duration
	}{
		{"2", 2 * time.Second}, {"999999", 30 * time.Second}, {"-1", 0}, {"invalid", 0},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0},
	} {
		if got := artifactRetryAfter(test.value, now); got != test.expected {
			t.Fatalf("%q: got %v want %v", test.value, got, test.expected)
		}
	}
}
