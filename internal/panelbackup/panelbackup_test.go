package panelbackup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptRoundTrip(t *testing.T) {
	for _, size := range []int{0, 10, chunkSize, chunkSize + 7, 3*chunkSize - 1} {
		plain := make([]byte, size)
		_, _ = rand.Read(plain)
		var sealed bytes.Buffer
		if err := Encrypt(&sealed, bytes.NewReader(plain), "correct horse"); err != nil {
			t.Fatal(err)
		}
		if !IsEncrypted(sealed.Bytes()) {
			t.Fatal("missing magic")
		}
		var opened bytes.Buffer
		if err := Decrypt(&opened, bytes.NewReader(sealed.Bytes()), "correct horse"); err != nil || !bytes.Equal(opened.Bytes(), plain) {
			t.Fatalf("size %d: %v", size, err)
		}
		if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(sealed.Bytes()), "wrong horse!"); !errors.Is(err, ErrPassphrase) {
			t.Fatalf("wrong passphrase: %v", err)
		}
		if size > chunkSize {
			cut := sealed.Bytes()[:len(Magic)+24+4+chunkSize+16]
			if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(cut), "correct horse"); !errors.Is(err, ErrPassphrase) {
				t.Fatalf("truncated file accepted: %v", err)
			}
		}
	}
	if err := Encrypt(&bytes.Buffer{}, bytes.NewReader(nil), "short"); !errors.Is(err, ErrWeak) {
		t.Fatalf("weak passphrase: %v", err)
	}
}

func TestStoreListsBundlesAndRefusesOtherNames(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: dir}
	name := "panel-backup-20261017T032000Z.tar.gz"
	_ = os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"version":"r133","reason":"scheduled"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "other.tar.gz"), []byte("x"), 0o600)
	list, err := store.List()
	if err != nil || len(list) != 1 || list[0].Version != "r133" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := store.Path("../etc/passwd"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := store.Path(name); err != nil {
		t.Fatal(err)
	}
	if err := store.Request(); err != nil || !store.Pending() {
		t.Fatalf("request: %v", err)
	}
}
