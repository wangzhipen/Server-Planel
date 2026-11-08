package termrec

import (
	"compress/gzip"
	"io"
	"os"
	"testing"
)

func TestDesktopRecordingIsOffUnlessEnabledAndKeptApartFromTerminals(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	if store.StartDesktop(Meta{HostID: "h1"}) != nil || store.DesktopRecording() {
		t.Fatal("desktop recording must be off by default")
	}
	store.DesktopEnabled = func() bool { return true }
	recorder := store.StartDesktop(Meta{HostID: "h1", HostName: "win", Width: 1280, Height: 720})
	if recorder == nil {
		t.Fatal("not started")
	}
	recorder.Write("4.sync,13.1700000000000;")
	recorder.Write("4.size,1.0,4.1280,3.720;")
	recorder.Close()
	recorder.Close()
	list := store.ListDesktop("", 0)
	if len(list) != 1 || list[0].Kind != KindDesktop || list[0].Width != 1280 || list[0].Bytes == 0 || list[0].EndedAt.IsZero() {
		t.Fatalf("list=%+v", list)
	}
	if terminals := store.List("", 0); len(terminals) != 0 {
		t.Fatalf("a desktop recording listed as a terminal one: %+v", terminals)
	}
	_, path, err := store.Get(list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	file, _ := os.Open(path)
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(reader)
	file.Close()
	if string(body) != "4.sync,13.1700000000000;4.size,1.0,4.1280,3.720;" {
		t.Fatalf("body=%q", body)
	}
	if err := store.Delete(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("data left behind")
	}
	// A session that never drew anything leaves no recording.
	store.StartDesktop(Meta{HostID: "h1"}).Close()
	if len(store.ListDesktop("", 0)) != 0 {
		t.Fatal("empty recording kept")
	}
}

func TestDesktopRecordingStopsAtTheSizeLimit(t *testing.T) {
	store := &Store{Dir: t.TempDir(), DesktopEnabled: func() bool { return true }}
	recorder := store.StartDesktop(Meta{HostID: "h1"})
	recorder.raw = maxDesktopBytes - 3
	recorder.Write("4.sync;")
	recorder.Close()
	// Nothing was written, so it is dropped; the flag is what matters here.
	if !recorder.meta.Truncated {
		t.Fatal("not truncated")
	}
}
