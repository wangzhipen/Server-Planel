package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

func TestReleaseVerify(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	previous := releaseKey
	releaseKey = func() (ed25519.PublicKey, error) { return public, nil }
	t.Cleanup(func() { releaseKey = previous })

	dir := t.TempDir()
	body := []byte("package")
	sum := sha256.Sum256(body)
	feed := updates.Feed{Version: "v1.2.0-abc-r301", Channel: "stable", Package: "v1.2.0-abc-r301.tar.gz", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	feed.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, feed.SignedMessage()))
	feedPath, packagePath := filepath.Join(dir, "feed.json"), filepath.Join(dir, "p.tar.gz")
	data, _ := json.Marshal(feed)
	_ = os.WriteFile(feedPath, data, 0o600)
	_ = os.WriteFile(packagePath, body, 0o600)

	var out bytes.Buffer
	if err := run([]string{"release-verify", "--current", "v1.2.0-old-r300", feedPath, packagePath}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != feed.Version {
		t.Fatalf("printed %q", out.String())
	}
	if err := run([]string{"release-verify", "--current", "v1.2.0-new-r302", feedPath, packagePath}, nil, &out); err == nil {
		t.Fatal("downgrade accepted")
	}
	_ = os.WriteFile(packagePath, []byte("packagX"), 0o600)
	if err := run([]string{"release-verify", feedPath, packagePath}, nil, &out); err == nil {
		t.Fatal("changed package accepted")
	}
	_ = os.WriteFile(packagePath, body, 0o600)
	feed.Size = 99
	data, _ = json.Marshal(feed)
	_ = os.WriteFile(feedPath, data, 0o600)
	if err := run([]string{"release-verify", feedPath, packagePath}, nil, &out); err == nil {
		t.Fatal("feed with a changed size accepted")
	}
	if err := run([]string{"release-verify", feedPath}, nil, &out); err == nil {
		t.Fatal("missing argument accepted")
	}
}
