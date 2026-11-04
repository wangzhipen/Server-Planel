package vmlab

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/testfixture/processmetrics"
)

func TestImageListPerformanceGate(t *testing.T) {
	if os.Getenv("PANEL_PERFORMANCE_GATE") != "1" {
		t.Skip("isolated performance gate only")
	}
	store := NewImageStore(DataLayout{Root: t.TempDir()}, nil)
	dir := filepath.Join(store.Layout.Root, "downloads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, UbuntuMinimalImageID+".qcow2.part")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const size = 256 << 20
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("QFI\xfb"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	image := store.approved[UbuntuMinimalImageID]
	image.SHA256 = hex.EncodeToString(h.Sum(nil))
	store.approved[image.ID] = image
	before, err := processmetrics.Read()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	verified, err := verifyImageFile(path, image.SHA256)
	hashMs := time.Since(start).Milliseconds()
	if err != nil || !verified {
		t.Fatal(verified, err)
	}
	afterHash, err := processmetrics.Read()
	if err != nil {
		t.Fatal(err)
	}
	store.recordVerified(path, image.SHA256)
	beforeList, err := processmetrics.Read()
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	for n := 0; n < 10; n++ {
		trusted := false
		for _, item := range store.List() {
			if item.ID == image.ID {
				trusted = item.Verified
			}
		}
		if !trusted {
			t.Fatal("verified identity was not reused")
		}
		sample, err := processmetrics.Read()
		if err != nil {
			t.Fatal(err)
		}
		if sample.ReadBytes-beforeList.ReadBytes > 1<<20 {
			t.Fatal("image list read image body instead of metadata")
		}
	}
	listMs := time.Since(start).Milliseconds()
	afterList, err := processmetrics.Read()
	if err != nil {
		t.Fatal(err)
	}
	metrics := map[string]any{"source": "real-file-io", "imageBytes": size, "fullHashMs": hashMs, "fullHashCPUTimeNs": afterHash.CPUTimeNS - before.CPUTimeNS, "fullHashReadBytes": afterHash.ReadBytes - before.ReadBytes, "listCalls": 10, "listMs": listMs, "listCPUTimeNs": afterList.CPUTimeNS - beforeList.CPUTimeNS, "listReadBytes": afterList.ReadBytes - beforeList.ReadBytes, "rssBytes": afterList.RSS}
	encoded, _ := json.Marshal(metrics)
	t.Log(string(encoded))
	if afterHash.ReadBytes-before.ReadBytes < size {
		t.Fatal("full-body baseline did not observe image I/O")
	}
	if listMs > 2000 || afterList.RSS > 512<<20 || afterList.CPUTimeNS-beforeList.CPUTimeNS > uint64(time.Second) {
		t.Fatalf("image list exceeded isolated resource budget: %s", encoded)
	}
}
