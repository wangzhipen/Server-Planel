package fileaccess

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirSizeCountsRegularFilesOnly(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"one": 10, "a/two": 20, "a/b/three": 30} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	counter := NewDirSizeCounter(now)
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		var info fs.FileInfo
		if entry != nil {
			info, _ = entry.Info()
		}
		counter.Add(info, err, now)
		return nil
	})
	got := counter.Result()
	if got.Size != 60 || got.Files != 3 || got.Partial {
		t.Fatalf("got %+v, want 60 bytes in 3 files", got)
	}
}

func TestVirtualTreeCoversKernelFileSystemsOnly(t *testing.T) {
	for name, want := range map[string]bool{"/proc": true, "/proc/1": true, "/sys/fs": true, "/dev": true, "/": false, "/procedures": false, "/var/dev": false, "C:/proc": false} {
		if got := VirtualTree(name); got != want {
			t.Fatalf("VirtualTree(%q)=%v, want %v", name, got, want)
		}
	}
}

func TestDirSizeStopsAtDeadlineAndMarksErrors(t *testing.T) {
	now := time.Now()
	counter := NewDirSizeCounter(now)
	if !counter.Add(nil, errors.New("denied"), now) {
		t.Fatal("an unreadable entry alone should not stop the count")
	}
	if counter.Add(nil, nil, now.Add(DirSizeTime+time.Second)) {
		t.Fatal("the count should stop after its time")
	}
	if !counter.Result().Partial {
		t.Fatal("a stopped or failed count is partial")
	}
}
