package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckPublicAcceptsMultiKeyListWithComments(t *testing.T) {
	pub1, priv1, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub2, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	key1Path := filepath.Join(dir, "k1.key")
	otherKeyPath := filepath.Join(dir, "other.key")
	pubListPath := filepath.Join(dir, "release_public_key.txt")

	_ = os.WriteFile(key1Path, []byte(base64.StdEncoding.EncodeToString(priv1)), 0o600)
	_ = os.WriteFile(otherKeyPath, []byte(base64.StdEncoding.EncodeToString(otherPriv)), 0o600)
	_ = os.WriteFile(pubListPath, []byte("# rotation keys\n\n"+base64.StdEncoding.EncodeToString(pub2)+"\n"+base64.StdEncoding.EncodeToString(pub1)+"\n"), 0o644)

	if err := run([]string{"-key", key1Path, "-check-public", pubListPath}); err != nil {
		t.Fatalf("expected trusted key to match multi-key list, got: %v", err)
	}
	if err := run([]string{"-key", otherKeyPath, "-check-public", pubListPath}); err == nil {
		t.Fatal("expected untrusted key to fail -check-public")
	}
}
