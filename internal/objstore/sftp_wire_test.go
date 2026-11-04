package objstore

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/testfixture/sftpwire"
)

func TestSFTPRealTransportMetadataAndCancellation(t *testing.T) {
	server := sftpwire.Start(t)
	target := SFTP{Host: server.Host, Port: server.Port, Username: "fixture", Password: "fixture", HostKey: server.Fingerprint, Path: "/backups"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := target.Check(ctx); err != nil {
		t.Fatal(err)
	}
	w, err := target.Create(ctx, "nested/backup")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("saved bytes")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if n, err := target.ObjectSize(ctx, "nested/backup"); err != nil || n != 11 {
		t.Fatal(n, err)
	}
	r, err := target.Open(ctx, "nested/backup")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil || string(data) != "saved bytes" {
		t.Fatal(string(data), err)
	}
	if err = target.Remove(ctx, "nested/backup"); err != nil {
		t.Fatal(err)
	}
	if _, err = target.ObjectSize(ctx, "nested/backup"); err == nil {
		t.Fatal("deleted remote object still exists")
	}
	w, err = target.Create(ctx, "interrupted")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	server.DropConnections()
	if err = w.Close(); err == nil {
		t.Fatal("interrupted upload reported success")
	}
	if _, err = target.ObjectSize(ctx, "interrupted"); err == nil {
		t.Fatal("partial upload published")
	}
}
