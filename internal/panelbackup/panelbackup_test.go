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

// The rest of a bundle put after the chunks a computer already has is the
// same file an undisturbed download is.
func TestEncryptRestCompletesADownload(t *testing.T) {
	const sealed = 4 + chunkSize + 16
	for _, size := range []int{chunkSize + 7, 3 * chunkSize, 3*chunkSize - 1} {
		plain := make([]byte, size)
		_, _ = rand.Read(plain)
		var whole bytes.Buffer
		if err := Encrypt(&whole, bytes.NewReader(plain), "correct horse"); err != nil {
			t.Fatal(err)
		}
		for chunks := 1; chunks <= (size-1)/chunkSize; chunks++ {
			resume := Resume{Header: whole.Bytes()[:len(Magic)+24], Chunks: uint32(chunks)}
			if !resume.Valid(int64(size)) {
				t.Fatalf("size %d: %d chunks refused", size, chunks)
			}
			had := len(Magic) + 24 + chunks*sealed
			joined := bytes.NewBuffer(append([]byte{}, whole.Bytes()[:had]...))
			if err := EncryptRest(joined, bytes.NewReader(plain), "correct horse", resume); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(joined.Bytes(), whole.Bytes()) {
				t.Fatalf("size %d after %d chunks: another file", size, chunks)
			}
		}
	}
	header := append(append([]byte{}, Magic...), make([]byte, 24)...)
	for name, bad := range map[string]Resume{
		"nothing yet": {header, 0}, "past the end": {header, 2}, "far past": {header, 1 << 31}, "short header": {header[:20], 1}, "no magic": {make([]byte, 30), 1},
	} {
		if bad.Valid(2 * chunkSize) {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestStoreListsTheFilesBundleApart(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	name := "panel-files-20261201T032000Z.tar.gz"
	_ = os.WriteFile(filepath.Join(store.Dir, name), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(store.Dir, name+".json"), []byte(`{"sha256":"abc"}`), 0o600)
	main, _ := store.List()
	files, _ := store.Files()
	if len(main) != 0 || len(files) != 1 || files[0].SHA256 != "abc" {
		t.Fatalf("%+v %+v", main, files)
	}
	if _, err := store.Path(name); err != nil {
		t.Fatal(err)
	}
	if !store.Unchanged(name, "abc") || store.Unchanged(name, "abd") || store.Unchanged(name, "") || store.Unchanged("panel-files-20261202T032000Z.tar.gz", "") {
		t.Fatal("Unchanged")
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
