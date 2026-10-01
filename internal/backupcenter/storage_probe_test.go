package backupcenter

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestStorageWritableDoesNotCollideWithAnotherProbe(t *testing.T) {
	root := t.TempDir()
	// A parallel or previously interrupted check must not monopolize admission.
	if err := os.WriteFile(filepath.Join(root, ".v88-write-probe"), []byte("other probe"), 0600); err != nil {
		t.Fatal(err)
	}
	const workers = 32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !storageWritable(root) {
				t.Error("writable storage falsely blocked by concurrent probe")
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(filepath.Join(root, ".v88-write-probe"))
	if err != nil || string(data) != "other probe" {
		t.Fatal("modified another check's probe")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("owned probes were not cleaned")
	}
}
