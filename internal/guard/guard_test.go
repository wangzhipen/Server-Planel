package guard

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func TestKeepRetention(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	stamps := []string{}
	for hours := 0; hours < 10*24; hours++ {
		stamps = append(stamps, now.Add(-time.Duration(hours)*time.Hour).Format(StampLayout))
	}
	stamps = append(stamps, "garbage")
	keep := Keep(stamps, now)
	hourly, daily := 0, 0
	for stamp := range keep {
		at, ok := ParseStamp(stamp)
		if !ok {
			t.Fatalf("kept %q", stamp)
		}
		if now.Sub(at) <= 24*time.Hour {
			hourly++
		} else {
			daily++
		}
		if now.Sub(at) > 7*24*time.Hour {
			t.Fatalf("kept %s past a week", stamp)
		}
	}
	if hourly != 25 || daily < 6 || daily > 7 {
		t.Fatalf("hourly %d daily %d", hourly, daily)
	}
	old := now.Add(-30 * 24 * time.Hour).Format(StampLayout)
	if keep := Keep([]string{old}, now); !keep[old] {
		t.Fatal("the newest snapshot is always kept")
	}
}

func TestIsBulk(t *testing.T) {
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	base := Count{Files: 1000, Bytes: 500 << 20, At: at}
	cases := []struct {
		next Count
		want bool
	}{
		{Count{Files: 901, Bytes: 500 << 20, At: at.Add(5 * time.Minute)}, false},
		{Count{Files: 900, Bytes: 500 << 20, At: at.Add(5 * time.Minute)}, true},
		{Count{Files: 999, Bytes: 399 << 20, At: at.Add(5 * time.Minute)}, true},
		{Count{Files: 0, Bytes: 0, At: at.Add(time.Hour)}, false},
	}
	for i, item := range cases {
		if got := IsBulk(base, item.next); got != item.want {
			t.Fatalf("case %d: %v", i, got)
		}
	}
	if IsBulk(Count{}, Count{At: at}) {
		t.Fatal("no previous count")
	}
}

func TestValidPathAndDefaults(t *testing.T) {
	for _, dir := range []string{"/opt/server-panel/data/www", "/srv/site", "/etc"} {
		if !ValidPath(dir) {
			t.Fatalf("%s should be valid", dir)
		}
	}
	for _, dir := range []string{"", "/", "relative", "/srv/../etc", "/srv/a/", "/proc/1", "/var/lib/server-panel", "/var/lib/server-panel/guard", "/var", "/var/lib", "/srv/$x", "/srv/a'b", "/var/lib/mysql"} {
		if ValidPath(dir) {
			t.Fatalf("%q should be refused", dir)
		}
	}
	got := defaults([]string{"/opt/server-panel/data/www", "/opt/server-panel/data/www/blog", "/usr/share/nginx/html", "/srv/site", "/srv/site", "$document_root"}, true)
	paths := []string{}
	for _, dir := range got {
		paths = append(paths, dir.Path)
	}
	if strings.Join(paths, ",") != "/opt/server-panel/data/www,/srv/site,/etc" || !got[2].TextOnly || got[0].TextOnly {
		t.Fatalf("defaults %+v", got)
	}
}

func TestScriptsHaveNoTabsAndParse(t *testing.T) {
	scripts := []string{discoverScript("/opt/server-panel/data"), snapshotScript("/srv/a", "20261119T1200Z", true), pruneScript("/srv/a", []string{"20261119T1200Z", "bad;rm"}), countScript([]string{"/srv/a", "/etc"}), goneScript("/srv/a", "20261119T1200Z", true), auditdScript([]string{"/srv/a"}), auditdScript(nil)}
	for _, script := range scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("literal tab in %s", script)
		}
	}
	if strings.Contains(scripts[2], "bad") {
		t.Fatal("an invalid stamp reached the prune script")
	}
	output := "@@DIR /srv/a\n@@DELTOTAL 7\n@@DEL a.txt\n     12 @@ACT alice root rm /usr/bin/rm\n      1 @@ACT unset root php-fpm /usr/sbin/php-fpm\n"
	if got := lines(output, "DEL"); len(got) != 1 || got[0] != "a.txt" {
		t.Fatalf("DEL lines %v", got)
	}
	actors := parseActors(output)
	if len(actors) != 2 || actors[0].Auid != "alice" || actors[0].Count != 12 || actors[1].Comm != "php-fpm" {
		t.Fatalf("actors %+v", actors)
	}
}

// fakeHost answers the guard's scripts from an in-memory directory size.
type fakeHost struct {
	mu       sync.Mutex
	files    int64
	bytes    int64
	commands []string
}

func (f *fakeHost) exec(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, command)
	out := ""
	switch {
	case strings.Contains(command, "@@RSYNC"):
		out = "@@DIR /srv/site\n@@ETC /etc\n@@RSYNC yes\n@@AUDITD no\n"
	case strings.HasPrefix(command, "c() {"):
		out = "@@COUNT 0 50 1000\n@@COUNT 1 " + itoa(f.files) + " " + itoa(f.bytes) + "\n"
	case strings.Contains(command, "@@SNAP"):
		stamp := command[strings.Index(command, "st='")+4:]
		stamp = stamp[:strings.Index(stamp, "'")]
		out = "@@SNAP " + stamp + " " + itoa(f.files) + " " + itoa(f.bytes) + "\n@@HAVE " + stamp + "\n"
	case strings.Contains(command, "@@DELTOTAL"):
		out = "@@DEL index.php\n@@DELTOTAL 400\n"
	}
	return hostexec.Result{Output: out}, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestServiceFindsBulkDelete(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	host := &fakeHost{files: 500, bytes: 10 << 20}
	var found []BulkDelete
	service := &Service{
		Store: &Store{DB: db},
		Exec:  host.exec,
		Hosts: func(context.Context) []hosts.Host {
			return []hosts.Host{{ID: "h1", OS: "ubuntu", Enabled: true}, {ID: "w1", OS: "windows", Enabled: true}}
		},
		Found: func(_ context.Context, item BulkDelete) { found = append(found, item) },
		Now:   func() time.Time { return now },
	}
	service.Tick(ctx)
	settings, err := service.Settings(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Host.Discovered || len(settings.Dirs) != 2 || len(settings.Snapshots) != 2 {
		t.Fatalf("settings %+v", settings)
	}
	for _, command := range host.commands {
		if strings.Contains(command, "w1") {
			t.Fatal("a Windows host was touched")
		}
	}
	now = now.Add(5 * time.Minute)
	host.files = 100
	service.Tick(ctx)
	if len(found) != 1 || found[0].Path != "/srv/site" || found[0].Files != 400 || found[0].Snapshot != "20261119T1200Z" || len(found[0].Sample) != 1 {
		t.Fatalf("found %+v", found)
	}
	now = now.Add(5 * time.Minute)
	service.Tick(ctx)
	if len(found) != 1 {
		t.Fatal("the same delete was reported twice")
	}
	if _, err := service.AddDir(ctx, "h1", "/srv/site/sub", false); err == nil {
		t.Fatal("an overlapping directory was added")
	}
}

// TestSnapshotScriptOnShell runs the snapshot, gone and count scripts with
// the cp fallback when a POSIX shell with GNU tools is at hand.
func TestSnapshotScriptOnShell(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil || os.Getenv("GUARD_SHELL_TEST") == "" {
		t.Skip("set GUARD_SHELL_TEST=1 with a POSIX shell to run")
	}
	root := filepath.ToSlash(t.TempDir())
	dir := root + "/site"
	if err := os.MkdirAll(dir+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "sub/b.txt"} {
		if err := os.WriteFile(dir+"/"+name, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(script string) string {
		script = strings.ReplaceAll(script, StoreRoot, root+"/store")
		script = strings.ReplaceAll(script, "command -v rsync", "command -v no-rsync-here")
		out, err := exec.Command(shell, "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	out := run(snapshotScript(dir, "20261119T1200Z", false))
	if len(lines(out, "SNAP")) != 1 || !strings.HasPrefix(lines(out, "SNAP")[0], "20261119T1200Z 2 ") {
		t.Fatalf("first snapshot: %s", out)
	}
	if err := os.Remove(dir + "/a.txt"); err != nil {
		t.Fatal(err)
	}
	out = run(goneScript(dir, "20261119T1200Z", false))
	if got := lines(out, "DEL"); len(got) != 1 || got[0] != "a.txt" {
		t.Fatalf("gone: %s", out)
	}
	out = run(snapshotScript(dir, "20261119T1300Z", false))
	if len(lines(out, "SNAP")) != 1 || !strings.HasPrefix(lines(out, "SNAP")[0], "20261119T1300Z 1 ") || len(lines(out, "HAVE")) != 2 {
		t.Fatalf("second snapshot: %s", out)
	}
	out = run(countScript([]string{dir, root + "/missing"}))
	if got := lines(out, "COUNT"); len(got) != 2 || !strings.HasPrefix(got[0], "0 1 ") || got[1] != "1 0 0" {
		t.Fatalf("count: %s", out)
	}
}
