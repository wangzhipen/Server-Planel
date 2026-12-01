package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

func TestTreeAndFile(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	os.WriteFile(key, []byte(base64.StdEncoding.EncodeToString(private)+"\n"), 0o600)
	tree := filepath.Join(dir, "tree")
	for name, body := range map[string]string{"b.txt": "b", "a/c d.txt": "c", ".build/x": "x", "offline/y": "y", "PACKAGE.sha256.sig": "old"} {
		os.MkdirAll(filepath.Dir(filepath.Join(tree, name)), 0o755)
		os.WriteFile(filepath.Join(tree, name), []byte(body), 0o644)
	}
	if err := run([]string{"-key", key, "-tree", tree}); err != nil {
		t.Fatal(err)
	}
	list, _ := os.ReadFile(filepath.Join(tree, "PACKAGE.sha256"))
	lines := strings.Split(strings.TrimSpace(string(list)), "\n")
	if len(lines) != 3 || lines[0] != "# Server Panel package" || lines[1] != "2e7d2c03a9507ae265ecf5b5356885a53393a2029d241394997265a1a25aefc6  a/c d.txt" || !strings.HasSuffix(lines[2], "  b.txt") {
		t.Fatalf("%q", lines)
	}
	signature, _ := os.ReadFile(filepath.Join(tree, "PACKAGE.sha256.sig"))
	if !ed25519.Verify(public, list, signature) {
		t.Fatal("signature")
	}
	// Unsigned: the old signature goes.
	if err := run([]string{"-tree", tree}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tree, "PACKAGE.sha256.sig")); !os.IsNotExist(err) {
		t.Fatal("a stale signature stayed")
	}
	if err := run([]string{"-key", key, "-file", filepath.Join(tree, "b.txt")}); err != nil {
		t.Fatal(err)
	}
	list, _ = os.ReadFile(filepath.Join(tree, "b.txt.sha256"))
	signature, _ = os.ReadFile(filepath.Join(tree, "b.txt.sha256.sig"))
	if !strings.HasSuffix(string(list), "  b.txt\n") || !ed25519.Verify(public, list, signature) {
		t.Fatalf("%s", list)
	}
	if run([]string{}) == nil || run([]string{"-key", filepath.Join(tree, "b.txt"), "-tree", tree}) == nil {
		t.Fatal("bad arguments accepted")
	}
}

// install.sh and the manual carry the key panels verify updates with.
func TestPublicKeyCopies(t *testing.T) {
	key, err := updates.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(key)
	want := []byte(base64.StdEncoding.EncodeToString(der))
	for _, name := range []string{"install.sh", "docs/install.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil || !bytes.Contains(data, want) {
			t.Errorf("%s does not carry the release key %s", name, want)
		}
	}
}
