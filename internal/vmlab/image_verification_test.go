package vmlab

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestImageListUsesIdentityAndInvalidatesChangedContents(t *testing.T) {
	s := NewImageStore(DataLayout{Root: t.TempDir()}, nil)
	dir := filepath.Join(s.Layout.Root, "downloads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, UbuntuMinimalImageID+".qcow2.part")
	body := []byte("QFI\xfbtrusted image")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	image := s.approved[UbuntuMinimalImageID]
	image.SHA256 = hex.EncodeToString(sum[:])
	s.approved[image.ID] = image
	s.recordVerified(path, image.SHA256)
	for n := 0; n < 100; n++ {
		found := false
		for _, item := range s.List() {
			if item.ID == image.ID {
				found = item.Verified
			}
		}
		if !found {
			t.Fatal("cached verified identity lost")
		}
	}
	if len(s.checking) != 0 {
		t.Fatal("cached list scheduled body verification")
	}
	if err := os.WriteFile(path, []byte("QFI\xfbtampered data"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, time.Now().Add(time.Second), time.Now().Add(time.Second))
	for _, item := range s.List() {
		if item.ID == image.ID && item.Verified {
			t.Fatal("changed image remained trusted")
		}
	}
	if _, err := verifyImageFile(path, image.SHA256); !errors.Is(err, ErrImageChecksum) {
		t.Fatal("critical verification allowed changed image", err)
	}
}
