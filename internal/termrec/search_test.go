package termrec

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLineBuilder(t *testing.T) {
	var b lineBuilder
	got := b.feed("\x1b[01;32mroot@web\x1b[00m:~# sys")
	got = append(got, b.feed("temctl rest\x1b[")...)
	got = append(got, b.feed("Kart nginxx\b\r\n")...)
	got = append(got, b.feed("\x1b]0;title\x07progress 10%\rprogress 100%\r\nok\n")...)
	want := []string{"root@web:~# systemctl restart nginx", "progress 100%", "ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSearch(t *testing.T) {
	dir := t.TempDir()
	store := &Store{Dir: dir}
	recorder := store.Start(Meta{UserID: "u", Username: "admin", HostID: "h1", HostName: "web01"})
	if recorder == nil {
		t.Fatal("recorder not started")
	}
	recorder.output("root@web01:~# ")
	recorder.output("rm -rf /tmp/cache\r\n")
	recorder.output("root@web01:~# docker ps\r\nCONTAINER ID\r\n")
	recorder.Close()
	other := store.Start(Meta{HostID: "h2", HostName: "db01"})
	other.output("postgres=# DROP TABLE old;\r\n")
	other.Close()

	matches := store.Search("", "RM -RF", 10)
	if len(matches) != 1 || matches[0].Recording.HostName != "web01" || matches[0].Line != "root@web01:~# rm -rf /tmp/cache" {
		t.Fatalf("matches=%+v", matches)
	}
	if got := store.Search("h1", "drop table", 10); len(got) != 0 {
		t.Fatalf("host filter ignored: %+v", got)
	}
	if got := store.Search("", "drop table", 10); len(got) != 1 || got[0].Recording.HostID != "h2" {
		t.Fatalf("matches=%+v", got)
	}
	if got := store.Search("", "  ", 10); len(got) != 0 {
		t.Fatalf("blank query matched: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, matches[0].Recording.ID+".cast")); err != nil {
		t.Fatal(err)
	}
}
