package deployment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// fakeAgent answers one connection as the real Agent does, then drops it after
// cutAfter chunks if that is set.
type fakeAgent struct {
	content  []byte
	modified func() string
	cuts     []int
	opened   int
	offsets  []int64
}

func (f *fakeAgent) open(segment func(downloadLink) error) error {
	cut := -1
	if f.opened < len(f.cuts) {
		cut = f.cuts[f.opened]
	}
	f.opened++
	frames := make(chan protocol.TunnelFrame, 256)
	push := func(value any) {
		raw, _ := json.Marshal(value)
		frames <- protocol.TunnelFrame{Type: "data", SessionID: "s", Payload: raw}
	}
	link := downloadLink{sessionID: "s", send: func(frame protocol.TunnelFrame) error {
		var request protocol.FileRequest
		_ = json.Unmarshal(frame.Payload, &request)
		if request.Action == "stat" {
			push(protocol.FileEntry{Path: request.Path, Size: int64(len(f.content)), ModifiedAt: f.modified()})
			return nil
		}
		f.offsets = append(f.offsets, request.Offset)
		digest, offset := sha256.New(), request.Offset
		for sequence := uint64(0); offset < int64(len(f.content)); sequence++ {
			if int(sequence) == cut {
				close(frames)
				return nil
			}
			end := min(offset+4, int64(len(f.content)))
			digest.Write(f.content[offset:end])
			data, _ := json.Marshal(f.content[offset:end])
			push(map[string]any{"action": "download.chunk", "sequence": sequence, "offset": offset, "data": json.RawMessage(data)})
			offset = end
		}
		push(map[string]any{"action": "download.finalize", "sequence": (offset - request.Offset + 3) / 4, "size": offset - request.Offset, "checksum": hex.EncodeToString(digest.Sum(nil))})
		return nil
	}, receive: func(ctx context.Context) (protocol.TunnelFrame, error) {
		select {
		case frame, ok := <-frames:
			if !ok {
				return protocol.TunnelFrame{}, agenttunnel.ErrSession
			}
			return frame, nil
		case <-ctx.Done():
			return protocol.TunnelFrame{}, ctx.Err()
		}
	}}
	return segment(link)
}

func newDownload(t *testing.T) *agentDownload {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "staged"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return &agentDownload{remotePath: "/a", file: file, requireDigest: true, hash: sha256.New()}
}

func fastResume(t *testing.T, budget time.Duration) {
	t.Helper()
	wait, previous := downloadResumeWait, downloadResumeBudget
	downloadResumeWait, downloadResumeBudget = time.Millisecond, budget
	t.Cleanup(func() { downloadResumeWait, downloadResumeBudget = wait, previous })
}

func TestDownloadResumesWhereAConnectionDroppedAndVerifiesTheWhole(t *testing.T) {
	fastResume(t, time.Minute)
	agent := &fakeAgent{content: []byte("0123456789abcdefghijklmnopqrstuvwxyz"), modified: func() string { return "t1" }, cuts: []int{2, 3}}
	transfer := newDownload(t)
	if err := transfer.run(context.Background(), agent.open); err != nil {
		t.Fatal(err)
	}
	if agent.opened != 3 || len(agent.offsets) != 3 || agent.offsets[0] != 0 || agent.offsets[1] != 8 || agent.offsets[2] != 20 {
		t.Fatalf("opened %d, offsets %v", agent.opened, agent.offsets)
	}
	got, err := os.ReadFile(transfer.file.Name())
	if err != nil || string(got) != string(agent.content) {
		t.Fatalf("got %q, %v", got, err)
	}
	want := sha256.Sum256(agent.content)
	if hex.EncodeToString(transfer.hash.Sum(nil)) != hex.EncodeToString(want[:]) {
		t.Fatal("whole-file checksum wrong")
	}
}

func TestDownloadRefusesToJoinTwoVersionsOfAFile(t *testing.T) {
	fastResume(t, time.Minute)
	version := "t1"
	agent := &fakeAgent{content: []byte("0123456789abcdef"), modified: func() string { return version }, cuts: []int{1}}
	transfer := newDownload(t)
	err := transfer.run(context.Background(), func(segment func(downloadLink) error) error {
		openErr := agent.open(segment)
		version = "t2"
		return openErr
	})
	var stopped downloadStopped
	if !errors.As(err, &stopped) {
		t.Fatalf("err %v", err)
	}
}

func TestDownloadGivesUpWhenTheHostStaysAway(t *testing.T) {
	fastResume(t, 20*time.Millisecond)
	agent := &fakeAgent{content: []byte("0123456789abcdef"), modified: func() string { return "t1" }, cuts: []int{1}}
	transfer := newDownload(t)
	away := errors.New("agent offline")
	err := transfer.run(context.Background(), func(segment func(downloadLink) error) error {
		if agent.opened > 0 {
			return away
		}
		return agent.open(segment)
	})
	if !errors.Is(err, away) {
		t.Fatalf("err %v", err)
	}
}

func TestDownloadDoesNotRetryDeniedOrABrokenFirstAttempt(t *testing.T) {
	fastResume(t, time.Minute)
	for _, failure := range []error{hosts.ErrDenied, errors.New("host is offline")} {
		calls := 0
		err := newDownload(t).run(context.Background(), func(func(downloadLink) error) error {
			calls++
			return failure
		})
		if !errors.Is(err, failure) || calls != 1 {
			t.Fatalf("%v: err %v after %d calls", failure, err, calls)
		}
	}
}
