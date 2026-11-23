package fileops

import (
	"errors"
	"strings"
	"testing"
)

func TestCleanPath(t *testing.T) {
	if got, err := CleanPath("/var//log/../tmp/"); err != nil || got != "/var/tmp" {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"", "relative", "/a\nb", "/a\x00"} {
		if _, err := CleanPath(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestTrashCommands(t *testing.T) {
	command := TrashCommand("/srv/it's here", "0123456789abcdef")
	if !strings.Contains(command, `p='/srv/it'\''s here'`) || !strings.Contains(command, `/.server-panel-trash"`) || !strings.Contains(command, `t="$b/0123456789abcdef"`) {
		t.Fatalf("command:\n%s", command)
	}
	isDir, size, trash, err := ParseTrash("noise\nSPTRASH 1 4096 /data/.server-panel-trash/0123456789abcdef\n")
	if err != nil || !isDir || size != 4096 || trash != "/data/.server-panel-trash/0123456789abcdef" {
		t.Fatalf("%v %d %q %v", isDir, size, trash, err)
	}
	if _, _, _, err := ParseTrash("SPTRASH 0 1 /etc/passwd"); err == nil {
		t.Fatal("accepted a path outside the recycle bin")
	}
	if _, err := RestoreCommand("/etc", "/x"); !errors.Is(err, ErrInvalid) {
		t.Fatal("restore from outside the recycle bin")
	}
	if _, err := PurgeCommand("/.server-panel-trash/../etc"); !errors.Is(err, ErrInvalid) {
		t.Fatal("purge outside the recycle bin")
	}
	if command, err := PurgeCommand("/.server-panel-trash/0123456789abcdef"); err != nil || command != "rm -rf -- '/.server-panel-trash/0123456789abcdef'" {
		t.Fatalf("%q %v", command, err)
	}
}

func TestGrep(t *testing.T) {
	command, err := GrepCommand("/etc", "listen 80", true)
	if err != nil || !strings.Contains(command, "-F -i") || !strings.Contains(command, "realpath -e -- '/etc'") || !strings.Contains(command, "-e 'listen 80' -- \"$R\"") {
		t.Fatalf("%q %v", command, err)
	}
	if _, err := GrepCommand("/etc", "a\nb", false); err == nil {
		t.Fatal("multi-line search accepted")
	}
	hits := ParseGrep("/etc/nginx/nginx.conf:12:    listen 80;\n/odd:name/x.conf:3:a:b\nBinary file matches\n")
	if len(hits) != 2 || hits[0].Line != 12 || hits[0].Text != "listen 80;" || hits[1].Path != "/odd:name/x.conf" || hits[1].Text != "a:b" {
		t.Fatalf("%+v", hits)
	}
}

func TestPermissions(t *testing.T) {
	command, err := PermissionsCommand([]string{"/srv/a", "/srv/b c"}, "755", "www-data", "www-data", true)
	if err != nil || command != "chmod -R -- 755 '/srv/a' '/srv/b c' && chown -R -- 'www-data:www-data' '/srv/a' '/srv/b c'" {
		t.Fatalf("%q %v", command, err)
	}
	if command, err := PermissionsCommand([]string{"/x"}, "u+x,g-w", "", "", false); err != nil || command != "chmod -- u+x,g-w '/x'" {
		t.Fatalf("%q %v", command, err)
	}
	for _, bad := range [][3]string{{"999", "", ""}, {"", "root;rm", ""}, {"", "", ""}, {"7777x", "", ""}} {
		if _, err := PermissionsCommand([]string{"/x"}, bad[0], bad[1], bad[2], false); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

func TestArchive(t *testing.T) {
	command, err := ArchiveCommand(ArchiveRequest{Mode: "create", Dir: "/srv", Items: []string{"site", "a b"}, Name: "backup", Format: "tar.gz"})
	if err != nil || !strings.Contains(command, "cd -- '/srv'") || !strings.Contains(command, "tar -czf 'backup.tar.gz' -- 'site' 'a b'") {
		t.Fatalf("%q %v", command, err)
	}
	if _, err := ArchiveCommand(ArchiveRequest{Mode: "create", Dir: "/srv", Items: []string{"../etc"}, Name: "x", Format: "zip"}); err == nil {
		t.Fatal("item outside the folder accepted")
	}
	command, err = ArchiveCommand(ArchiveRequest{Mode: "extract", Archive: "/srv/site.zip", Target: "/srv/site"})
	if err != nil || !strings.Contains(command, "unzip -q -n '/srv/site.zip' -d '/srv/site'") || !strings.Contains(command, "already exists") {
		t.Fatalf("%q %v", command, err)
	}
	if _, err := ArchiveCommand(ArchiveRequest{Mode: "extract", Archive: "/srv/x.rar", Target: "/srv/x"}); err == nil {
		t.Fatal("unknown archive accepted")
	}
	if _, err := ArchiveCommand(ArchiveRequest{Mode: "extract", Archive: "/srv/x.zip", Target: "/"}); err == nil {
		t.Fatal("extract into / accepted")
	}
}
