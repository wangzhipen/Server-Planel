package backupcenter

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/testfixture/sftpwire"
)

func TestOffsiteSFTPWireRotationAndWorkerRestart(t *testing.T) {
	server := sftpwire.Start(t)
	o, _, root, _ := newOffsiteFixture(t)
	o.open = nil // use the real object-store constructor and SSH/SFTP client
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "wire", Kind: OffsiteSFTP, Host: server.Host, Port: server.Port, Username: "fixture", Path: "/backups", HostKey: server.Fingerprint, Encrypt: true, Enabled: true}, Password: "fixture", Passphrase: "old fixture passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	first := writeArtifact(t, o.Center, root, "first", []byte("first backup"), target.CreatedAt.Add(time.Second))
	o.Pass(ctx)
	target, err = o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: target, Passphrase: "new fixture passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	second := writeArtifact(t, o.Center, root, "second", []byte("second backup"), target.CreatedAt.Add(2*time.Second))
	o.Pass(ctx)
	copies, err := o.Copies(ctx, target.ID)
	if err != nil || len(copies) != 2 {
		t.Fatal(copies, err)
	}
	restarted := &Offsite{Center: o.Center, Store: o.Store, Sealer: o.Sealer}
	for _, artifact := range []Artifact{first, second} {
		if err = os.Remove(artifact.Path); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, copy := range copies {
			if copy.Ref == artifact.ID {
				found = true
				if copy.State != CopyUploaded {
					t.Fatal(copy)
				}
				if _, err = restarted.FetchArtifact(ctx, offsiteAdmin, copy.ID); err != nil {
					t.Fatal(err)
				}
				body, err := os.ReadFile(artifact.Path)
				if err != nil || !bytes.Equal(body, []byte(artifact.ID+" backup")) {
					t.Fatal("restored content differs", err)
				}
			}
		}
		if !found {
			t.Fatal("missing remote copy", artifact.ID)
		}
	}
}
