package agentclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

type stagedHarness struct {
	t      *testing.T
	op     *Operations
	frames chan protocol.TunnelFrame
	root   string
	id     string
}

func newStagedHarness(t *testing.T) *stagedHarness {
	root := t.TempDir()
	h := &stagedHarness{t: t, op: NewOperations(fileaccess.Policy{AllowedRoots: []string{root}}), frames: make(chan protocol.TunnelFrame, 64), root: root, id: "file-1"}
	h.open()
	return h
}

func (h *stagedHarness) send(frame protocol.TunnelFrame) error { h.frames <- frame; return nil }

func (h *stagedHarness) open() {
	h.op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: h.id, Purpose: "file"}, h.send)
	<-h.frames
}

func (h *stagedHarness) drop() {
	h.op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: h.id}, h.send)
	h.id += "x"
	h.open()
}

func (h *stagedHarness) do(request protocol.FileRequest) map[string]any {
	h.t.Helper()
	h.op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: h.id, Payload: payload(request)}, h.send)
	frame := <-h.frames
	result := map[string]any{}
	if frame.Type == "error" {
		result["error"] = frame.Error
		return result
	}
	if err := json.Unmarshal(frame.Payload, &result); err != nil {
		h.t.Fatalf("reply %s: %v", frame.Payload, err)
	}
	return result
}

func (h *stagedHarness) chunk(offset int64, sequence uint64, data string) {
	h.t.Helper()
	if result := h.do(protocol.FileRequest{Action: "upload.chunk", Offset: offset, Sequence: sequence, Data: mustJSON([]byte(data))}); result["success"] != true {
		h.t.Fatalf("chunk at %d: %v", offset, result)
	}
}

// B4-02: a dropped upload leaves no file under the real name and a retry
// continues where it stopped.
func TestStagedUploadResumesAfterDrop(t *testing.T) {
	h := newStagedHarness(t)
	target := filepath.Join(h.root, "report.bin")
	begin := h.do(protocol.FileRequest{Action: "upload.begin", Path: "report.bin", Size: 9, Staged: true, Resume: true})
	if begin["staged"] != true || begin["offset"].(float64) != 0 {
		t.Fatalf("begin: %v", begin)
	}
	h.chunk(0, 0, "abc")
	h.chunk(3, 1, "def")
	h.drop()
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("a cut-off file is under the real name: %v", err)
	}
	again := h.do(protocol.FileRequest{Action: "upload.begin", Path: "report.bin", Size: 9, Staged: true, Resume: true})
	if again["offset"].(float64) != 6 {
		t.Fatalf("resume offset: %v", again)
	}
	h.chunk(6, 0, "ghi")
	done := h.do(protocol.FileRequest{Action: "upload.finalize", Size: 9})
	if done["success"] != true || done["path"] != target {
		t.Fatalf("finalize: %v", done)
	}
	if data, _ := os.ReadFile(target); string(data) != "abcdefghi" {
		t.Fatalf("content %q", data)
	}
	if _, err := os.Stat(stagedPath(target)); !os.IsNotExist(err) {
		t.Fatal("hidden file left behind")
	}
}

// B4-01: overwrite replaces the file only when asked to.
func TestStagedUploadOverwrite(t *testing.T) {
	h := newStagedHarness(t)
	target := filepath.Join(h.root, "site.conf")
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if refused := h.do(protocol.FileRequest{Action: "upload.begin", Path: "site.conf", Size: 3, Staged: true}); refused["error"] != "upload target already exists" {
		t.Fatalf("no overwrite: %v", refused)
	}
	if begin := h.do(protocol.FileRequest{Action: "upload.begin", Path: "site.conf", Size: 3, Staged: true, Overwrite: true}); begin["success"] != true {
		t.Fatalf("begin: %v", begin)
	}
	h.chunk(0, 0, "new")
	done := h.do(protocol.FileRequest{Action: "upload.finalize", Size: 3})
	if done["success"] != true || done["replaced"] != true {
		t.Fatalf("finalize: %v", done)
	}
	data, _ := os.ReadFile(target)
	info, _ := os.Stat(target)
	if string(data) != "new" {
		t.Fatalf("content %q", data)
	}
	if info.Mode().Perm() != 0o640 && !strings.EqualFold(os.Getenv("OS"), "Windows_NT") {
		t.Fatalf("mode %v, want the replaced file's 0640", info.Mode().Perm())
	}
}

// A file that appeared while the upload ran is not replaced without consent.
func TestStagedUploadKeepsFileThatAppeared(t *testing.T) {
	h := newStagedHarness(t)
	target := filepath.Join(h.root, "late.txt")
	h.do(protocol.FileRequest{Action: "upload.begin", Path: "late.txt", Size: 2, Staged: true})
	h.chunk(0, 0, "up")
	if err := os.WriteFile(target, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if done := h.do(protocol.FileRequest{Action: "upload.finalize", Size: 2}); done["error"] != "upload target already exists" {
		t.Fatalf("finalize: %v", done)
	}
	if data, _ := os.ReadFile(target); string(data) != "theirs" {
		t.Fatalf("replaced without consent: %q", data)
	}
}

func TestStagedUploadCancelRemovesHiddenFile(t *testing.T) {
	h := newStagedHarness(t)
	target := filepath.Join(h.root, "gone.bin")
	h.do(protocol.FileRequest{Action: "upload.begin", Path: "gone.bin", Size: 4, Staged: true})
	h.chunk(0, 0, "ab")
	if result := h.do(protocol.FileRequest{Action: "upload.cancel"}); result["success"] != true {
		t.Fatalf("cancel: %v", result)
	}
	for _, path := range []string{target, stagedPath(target)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", path)
		}
	}
}

func TestStaleStagedUploadsAreRemoved(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, ".a.bin"+stagedSuffix)
	fresh := filepath.Join(dir, ".b.bin"+stagedSuffix)
	for _, path := range []string{old, fresh} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-stagedUploadAge - time.Hour)
	_ = os.Chtimes(old, past, past)
	removeStaleUploads(dir, time.Now())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("stale hidden upload kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh hidden upload removed")
	}
}

func TestStagedPathStaysWithinNameLimit(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("n", 250))
	if name := filepath.Base(stagedPath(long)); len(name) > 255 || !strings.HasSuffix(name, stagedSuffix) {
		t.Fatalf("hidden name %q", name)
	}
}

// Download segments let the reader pace a large file.
func TestDownloadStopsAtSegmentLimit(t *testing.T) {
	h := newStagedHarness(t)
	data := strings.Repeat("0123456789", 30000) // 300,000 bytes
	if err := os.WriteFile(filepath.Join(h.root, "big.bin"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func(offset int64) (int64, string) {
		h.op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: h.id, Payload: payload(protocol.FileRequest{Action: "download", Path: "big.bin", Offset: offset, Length: maxDownloadChunk, Limit: 200000})}, h.send)
		var got int64
		for {
			frame := <-h.frames
			var chunk struct {
				Action string `json:"action"`
				Offset int64  `json:"offset"`
				Data   []byte `json:"data"`
			}
			if err := json.Unmarshal(frame.Payload, &chunk); err != nil {
				t.Fatalf("frame %s: %v", frame.Payload, err)
			}
			if chunk.Action != "download.chunk" {
				return got, chunk.Action
			}
			got += int64(len(chunk.Data))
		}
	}
	first, end := read(0)
	// One 256 KiB chunk passes the 200,000-byte limit, so the segment ends there.
	if end != "download.segment" || first != maxDownloadChunk {
		t.Fatalf("first part %d bytes, ended with %s", first, end)
	}
	rest, end := read(first)
	if end != "download.finalize" || first+rest != int64(len(data)) {
		t.Fatalf("second part %d bytes, ended with %s", rest, end)
	}
}
