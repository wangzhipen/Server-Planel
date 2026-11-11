package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

func TestReleaseFeedSignsAndPrunes(t *testing.T) {
	dir := t.TempDir()
	public, private, _ := ed25519.GenerateKey(nil)
	keyFile := filepath.Join(dir, "key")
	_ = os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(private)), 0o600)
	out := filepath.Join(dir, "feed")
	pkg := func(version, body string) string {
		path := filepath.Join(dir, version+".tar.gz")
		_ = os.WriteFile(path, []byte(body), 0o644)
		return path
	}
	now := func() time.Time { return time.Unix(0, 0) }
	if err := run([]string{"-key", keyFile, "-package", pkg("v1.0.0-a-r1", "one"), "-version", "v1.0.0-a-r1", "-channel", "stable", "-out", out}, now); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-key", keyFile, "-package", pkg("v1.0.0-b-r2", "two"), "-version", "v1.0.0-b-r2", "-channel", "test", "-out", out}, now); err != nil {
		t.Fatal(err)
	}
	read := func(channel string) updates.Feed {
		data, err := os.ReadFile(filepath.Join(out, channel+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var feed updates.Feed
		_ = json.Unmarshal(data, &feed)
		return feed
	}
	if feed := read("stable"); feed.Verify(public) != nil || feed.Size != 3 {
		t.Fatalf("stable feed does not verify: %+v", feed)
	}
	if _, err := updates.VerifyPackage(public, filepath.Join(out, "test.json"), filepath.Join(out, "packages", "v1.0.0-b-r2.tar.gz"), "v1.0.0-a-r1"); err != nil {
		t.Fatalf("published package does not verify: %v", err)
	}
	// stable moves on: r1's package is no longer named and goes.
	if err := run([]string{"-key", keyFile, "-package", pkg("v1.0.0-c-r3", "three"), "-version", "v1.0.0-c-r3", "-channel", "stable", "-out", out}, now); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(out, "packages"))
	if len(entries) != 2 {
		t.Fatalf("packages kept: %v", entries)
	}

	if err := run([]string{"-key", keyFile, "-package", pkg("x", "x"), "-version", "v1", "-channel", "nightly", "-out", out}, now); err == nil {
		t.Fatal("unknown channel accepted")
	}
	_ = os.WriteFile(keyFile, []byte("not a key"), 0o600)
	if err := run([]string{"-key", keyFile, "-package", pkg("v1.0.0-d-r4", "four"), "-version", "v1.0.0-d-r4", "-out", out}, now); err == nil {
		t.Fatal("unusable key accepted")
	}
	if err := run([]string{"-key", keyFile + ".missing", "-package", pkg("v1.0.0-d-r4", "four"), "-version", "v1.0.0-d-r4", "-out", out}, now); err == nil {
		t.Fatal("missing key accepted")
	}
}
