package hoststorage

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const clockFixture = `export LC_ALL=C
__HOST__ web01
__TDC__ yes
__STATIC__ web01
__NTP__ yes
__SYNCED__ no
__TZ__ Asia/Shanghai
__TIME__ 2026-11-12T10:00:00+0800
__EPOCH__ 1794448800
__SERVICE__ chronyd yes
__SERVER__ ntp.aliyun.com
__SERVER__ ntp.aliyun.com
__SERVER__ 192.168.1.1
__OFFSET__ 0.000012 seconds fast of NTP time
__ZONE__ Asia/Shanghai
__ZONE__ UTC
`

func TestParseClock(t *testing.T) {
	clock := parseClock(clockFixture)
	if clock.Hostname != "web01" || clock.Timezone != "Asia/Shanghai" || !clock.NTP || clock.Synced || clock.Service != "chronyd" || !clock.Active || !clock.Timedatectl {
		t.Fatalf("%+v", clock)
	}
	if strings.Join(clock.Servers, ",") != "ntp.aliyun.com,192.168.1.1" || len(clock.Timezones) != 2 || clock.Epoch != 1794448800 || !strings.HasPrefix(clock.Offset, "0.000012") {
		t.Fatalf("%+v", clock)
	}
	// No timedatectl: the running service is what keeps time.
	bare := parseClock("__HOST__ old\n__SERVICE__ ntpd yes\n")
	if !bare.NTP || bare.Timedatectl || bare.Service != "ntpd" {
		t.Fatalf("%+v", bare)
	}
	if none := parseClock(""); none.Service != "none" || none.Servers == nil || none.Timezones == nil {
		t.Fatalf("%+v", none)
	}
}

func TestClockInputsAreChecked(t *testing.T) {
	for _, good := range []string{"web01", "db-2.example.com", "A1"} {
		if !ValidHostname(good) {
			t.Errorf("hostname %q refused", good)
		}
	}
	for _, bad := range []string{"", "-web", "web-", "web_01", "a b", "web;reboot", "$(id)", strings.Repeat("a", 64)} {
		if ValidHostname(bad) {
			t.Errorf("hostname %q accepted", bad)
		}
	}
	for _, good := range []string{"UTC", "Asia/Shanghai", "America/Argentina/Buenos_Aires", "Etc/GMT+8"} {
		if !ValidTimezone(good) {
			t.Errorf("zone %q refused", good)
		}
	}
	for _, bad := range []string{"", "../../etc/passwd", "Asia/../etc", "Asia/Shang hai", "Asia/$(id)", "/Asia"} {
		if ValidTimezone(bad) {
			t.Errorf("zone %q accepted", bad)
		}
	}
	for _, good := range []string{"ntp.aliyun.com", "192.168.1.1", "2001:db8::1"} {
		if !ValidTimeServer(good) {
			t.Errorf("server %q refused", good)
		}
	}
	for _, bad := range []string{"ntp server", "a;b", "$(id)", "x'y"} {
		if ValidTimeServer(bad) {
			t.Errorf("server %q accepted", bad)
		}
	}
	host := &fakeHost{}
	service := host.service()
	ctx := context.Background()
	if _, err := service.SetHostname(ctx, admin, "h1", "bad name"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hostname: %v", err)
	}
	if _, err := service.SetTimezone(ctx, admin, "h1", "../x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zone: %v", err)
	}
	if _, err := service.SetNTP(ctx, admin, "h1", NTPChange{Enabled: true, Servers: []string{"ok.example", "a;b"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("servers: %v", err)
	}
	if len(host.scripts) != 0 {
		t.Fatalf("a refused change reached the host: %d scripts", len(host.scripts))
	}
	windows := (&fakeHost{os: "Windows Server 2022"}).service()
	if _, err := windows.Clock(ctx, admin, "h1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("windows: %v", err)
	}
}

func TestClockChangesReportTheHost(t *testing.T) {
	ctx := context.Background()
	host := &fakeHost{answer: func(script string) (string, int, error) { return "__DONE__ other\n", 0, nil }}
	if _, err := host.service().SetHostname(ctx, admin, "h1", "web02"); !errors.Is(err, ErrFailed) {
		t.Fatalf("a hostname the host did not take: %v", err)
	}
	host = &fakeHost{answer: func(script string) (string, int, error) {
		return "__UNSUPPORTED__ 主机上没有时间同步服务\n", 0, nil
	}}
	if _, err := host.service().SetNTP(ctx, admin, "h1", NTPChange{Enabled: true}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no time service: %v", err)
	}
	host = &fakeHost{answer: func(script string) (string, int, error) {
		return "__FAILED__ 主机上没有时区 Mars/Base\n", 0, nil
	}}
	if _, err := host.service().SetTimezone(ctx, admin, "h1", "Mars/Base"); !errors.Is(err, ErrFailed) {
		t.Fatalf("unknown zone: %v", err)
	}
}

// Every script is valid POSIX shell and free of tabs (the interactive
// channel completes on a tab).
func TestClockScriptsParse(t *testing.T) {
	host := &fakeHost{answer: func(script string) (string, int, error) { return "__DONE__ web02\n", 0, nil }}
	service := host.service()
	ctx := context.Background()
	_, _ = service.Clock(ctx, admin, "h1")
	_, _ = service.SetHostname(ctx, admin, "h1", "web02")
	_, _ = service.SetTimezone(ctx, admin, "h1", "Asia/Shanghai")
	_, _ = service.SetNTP(ctx, admin, "h1", NTPChange{Enabled: true, Servers: []string{"ntp.aliyun.com", "192.168.1.1"}})
	_, _ = service.SetNTP(ctx, admin, "h1", NTPChange{Enabled: false})
	_, _ = service.SyncNow(ctx, admin, "h1")
	if len(host.scripts) != 6 {
		t.Fatalf("%d scripts", len(host.scripts))
	}
	sh, err := exec.LookPath("sh")
	for index, script := range host.scripts {
		if strings.Contains(script, "\t") {
			t.Errorf("script %d has a tab", index)
		}
		if err != nil {
			continue
		}
		path := filepath.Join(t.TempDir(), "s.sh")
		if writeErr := os.WriteFile(path, []byte(script), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
		if output, runErr := exec.Command(sh, "-n", path).CombinedOutput(); runErr != nil {
			t.Errorf("script %d: %v %s", index, runErr, output)
		}
	}
}

// The servers are written so chrony can read them (no comment after a
// directive), lines of older versions go, and a service that does not come
// back gets its configuration back.
func TestSetNTPWritesPlainServerLinesAndRollsBack(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	host := &fakeHost{answer: func(string) (string, int, error) { return "__DONE__ chrony\n", 0, nil }}
	_, _ = host.service().SetNTP(context.Background(), admin, "h1", NTPChange{Enabled: true, Servers: []string{"ntp.aliyun.com", "192.168.1.1"}})
	dir := filepath.ToSlash(t.TempDir())
	conf := dir + "/chrony.conf"
	const before = "pool 2.debian.pool.ntp.org iburst\nserver old.example iburst # server-panel\nmakestep 1 3"
	run := func(active string) (string, string) {
		script := "systemctl() { case \"$1\" in cat|enable) return 0;; restart|is-active) return " + active + ";; esac; echo failed; }\nsleep() { :; }\n" +
			strings.ReplaceAll(strings.ReplaceAll(host.scripts[0], "/etc/chrony/chrony.conf", conf), "/etc/chrony.conf", conf)
		out, _ := exec.Command(sh, "-c", script).CombinedOutput()
		text, _ := os.ReadFile(conf)
		return string(out), string(text)
	}
	_ = os.WriteFile(conf, []byte(before), 0o600)
	want := "# pool 2.debian.pool.ntp.org iburst\nmakestep 1 3\n# server-panel: next line\nserver ntp.aliyun.com iburst\n# server-panel: next line\nserver 192.168.1.1 iburst\n"
	for round := 0; round < 2; round++ {
		if out, text := run("0"); !strings.Contains(out, "__DONE__") || text != want {
			t.Fatalf("round %d: %s\n%s", round, out, text)
		}
	}
	_ = os.WriteFile(conf, []byte(before), 0o600)
	if out, text := run("1"); !strings.Contains(out, "__FAILED__") || text != before {
		t.Fatalf("not rolled back: %s\n%s", out, text)
	}
}
