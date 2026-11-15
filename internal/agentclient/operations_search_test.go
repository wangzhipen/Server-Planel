package agentclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

// Search results showed symbolic links as plain files (such as
// /etc/centos-release), while the folder listing marked them as links
// (found in acceptance, r390).
func TestOperationsFileSearchMarksSymlinksLikeTheListing(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "release-file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "release-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "release-file"), filepath.Join(root, "release-link")); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "release-dir"), filepath.Join(root, "release-dirlink")); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	for len(frames) > 0 {
		<-frames
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "search", Path: root, Target: "release"})}, send)
	var matches []protocol.FileEntry
	if err := json.Unmarshal((<-frames).Payload, &matches); err != nil {
		t.Fatal(err)
	}
	byName := map[string]protocol.FileEntry{}
	for _, match := range matches {
		byName[match.Name] = match
	}
	if link := byName["release-link"]; !link.Symlink || link.Target != filepath.Join(root, "release-file") || link.Directory {
		t.Fatalf("file link=%#v", link)
	}
	if link := byName["release-dirlink"]; !link.Symlink || !link.Directory {
		t.Fatalf("directory link=%#v", link)
	}
	if plain := byName["release-file"]; plain.Symlink {
		t.Fatalf("plain file marked as a link: %#v", plain)
	}
}
