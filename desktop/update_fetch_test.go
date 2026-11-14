//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func updatePayload() []byte {
	return bytes.Repeat([]byte("server-panel-update-"), 5000) // 100 000 bytes
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// A download cut off half way carries on from where it stopped and still
// produces the digest of the whole file.
func TestFetchResumableCarriesOnAfterAnInterruption(t *testing.T) {
	payload := updatePayload()
	cut := true
	var ranges []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if cut {
			cut = false
			// Promise the whole file, send 40 000 bytes and drop the connection.
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:40000])
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "ServerPanel.exe", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	part := filepath.Join(t.TempDir(), "update.exe.part")
	client := &http.Client{Timeout: 10 * time.Second}
	if _, err := fetchResumable(client, server.URL, part, int64(len(payload))); err == nil {
		t.Fatal("the first, cut-off attempt should fail")
	}
	if stat, err := os.Stat(part); err != nil || stat.Size() == 0 {
		t.Fatalf("the partial file should be kept for resuming: %v", err)
	}
	digest, err := fetchResumable(client, server.URL, part, int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	if digest != digestOf(payload) {
		t.Fatal("the resumed download does not hash to the whole file")
	}
	if len(ranges) != 2 || ranges[1] != "bytes=40000-" {
		t.Fatalf("the second request should resume at 40000, sent %q", ranges)
	}
	if data, _ := os.ReadFile(part); !bytes.Equal(data, payload) {
		t.Fatal("the resumed file differs from the original")
	}
}

// A server that ignores Range sends the whole file again: start over
// instead of appending it to the partial one.
func TestFetchResumableStartsOverWhenRangeIsIgnored(t *testing.T) {
	payload := updatePayload()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	part := filepath.Join(t.TempDir(), "update.exe.part")
	if err := os.WriteFile(part, []byte("stale bytes from an older attempt"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest, err := fetchResumable(&http.Client{}, server.URL, part, int64(len(payload)))
	if err != nil || digest != digestOf(payload) {
		t.Fatalf("expected a fresh, whole download: %v", err)
	}
	if data, _ := os.ReadFile(part); !bytes.Equal(data, payload) {
		t.Fatal("the partial file was appended to instead of replaced")
	}
}

// A partial file at least as long as the update is not resumed from.
func TestFetchResumableDropsAnOversizedPart(t *testing.T) {
	payload := updatePayload()
	var sawRange bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRange = r.Header.Get("Range") != ""
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	part := filepath.Join(t.TempDir(), "update.exe.part")
	_ = os.WriteFile(part, append(payload, 'x'), 0o600)
	if _, err := fetchResumable(&http.Client{}, server.URL, part, int64(len(payload))); err != nil {
		t.Fatal(err)
	}
	if sawRange {
		t.Fatal("an oversized partial file must not be resumed")
	}
}

func TestFetchResumableReportsAServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	part := filepath.Join(t.TempDir(), "update.exe.part")
	if _, err := fetchResumable(&http.Client{}, server.URL, part, 100); err == nil {
		t.Fatal("a 503 must fail the download")
	}
}

func TestBelowMinimum(t *testing.T) {
	cases := []struct {
		version, minimum string
		want             bool
	}{
		{"2.0.379", "2.0.380", true},
		{"2.0.380", "2.0.380", false},
		{"2.0.386", "2.0.380", false},
		{"2.0.379", "", false},
		{"2.0.379", "not-a-version", false},
	}
	for _, c := range cases {
		if got := belowMinimum(c.version, c.minimum); got != c.want {
			t.Errorf("belowMinimum(%q, %q) = %v", c.version, c.minimum, got)
		}
	}
}

// The switch is two renames; when the second one fails the running
// program is put back under its own name.
func TestSwitchExecutablePutsTheOldOneBackOnFailure(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "ServerPanel.exe")
	_ = os.WriteFile(current, []byte("old"), 0o700)
	if err := switchExecutable(current, filepath.Join(dir, "missing.new")); err == nil {
		t.Fatal("switching to a missing file must fail")
	}
	if data, err := os.ReadFile(current); err != nil || string(data) != "old" {
		t.Fatalf("the old program should be back in place: %q %v", data, err)
	}
}

func TestStageAndSwitchExecutable(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "ServerPanel.exe")
	download := filepath.Join(dir, "update-2.0.400.exe")
	_ = os.WriteFile(current, []byte("old"), 0o700)
	_ = os.WriteFile(download, []byte("new"), 0o700)
	staged, err := stageExecutable(download, current)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(current); string(data) != "old" {
		t.Fatal("staging must not touch the running program")
	}
	if err := switchExecutable(current, staged); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(current); string(data) != "new" {
		t.Fatal("the new program should be in place")
	}
	if data, _ := os.ReadFile(current + ".old"); string(data) != "old" {
		t.Fatal("the old program should be kept as .old")
	}
}

func TestUpdateOriginPrefersAnHTTPSSource(t *testing.T) {
	saved := DefaultUpdateSource
	t.Cleanup(func() { DefaultUpdateSource = saved })
	DefaultUpdateSource = ""
	if origin, pin := updateOrigin("https://panel:8443", "pin", ""); origin != "https://panel:8443" || pin != "pin" {
		t.Fatalf("no source: %s %s", origin, pin)
	}
	DefaultUpdateSource = "https://updates.example.com/client/"
	if origin, pin := updateOrigin("https://panel:8443", "pin", ""); origin != "https://updates.example.com/client" || pin != "" {
		t.Fatalf("build default: %s %s", origin, pin)
	}
	if origin, _ := updateOrigin("https://panel:8443", "pin", "https://mirror.example.com"); origin != "https://mirror.example.com" {
		t.Fatalf("configured source: %s", origin)
	}
	DefaultUpdateSource = ""
	for _, bad := range []string{"http://plain.example.com", "ftp://x", "https://", "updates.example.com", "https://x.example.com/?u=1"} {
		if origin, _ := updateOrigin("https://panel:8443", "pin", bad); origin != "https://panel:8443" {
			t.Errorf("%q used: %s", bad, origin)
		}
	}
}
