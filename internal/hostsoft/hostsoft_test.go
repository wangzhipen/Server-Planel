package hostsoft

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// localRunner runs scripts with the local sh, standing in for a host.
func localRunner(t *testing.T) Runner {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	return func(ctx context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		file := filepath.Join(t.TempDir(), "run.sh")
		_ = os.WriteFile(file, []byte(script), 0o600)
		out, err := exec.CommandContext(ctx, shell, file).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode(), nil
		}
		return string(out), 0, err
	}
}

type localFiles struct{}

func (localFiles) Read(_ context.Context, _ hosts.User, _ string, path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	return data, err == nil, err
}
func (localFiles) Write(_ context.Context, _ hosts.User, _ string, path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func TestAptUpgradeLines(t *testing.T) {
	run := localRunner(t)
	sample := "Inst libssl3 [3.0.2-0ubuntu1.10] (3.0.2-0ubuntu1.12 Ubuntu:22.04/jammy-security [amd64])\nInst newdep (1.4-2 Ubuntu:22.04/jammy-updates [amd64])\nConf libssl3 (3.0.2)\n"
	line := updatesScript[strings.Index(updatesScript, "awk '/^Inst /"):]
	line = line[:strings.Index(line, " | head")]
	script := "printf '%s' " + shellQuote(sample) + " | " + line + "\n"
	out, _, err := run(context.Background(), hosts.User{}, "", script, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseUpdates("PM apt\n" + out + "RB\n")
	if parsed.Manager != "apt" || !parsed.RebootRequired || len(parsed.Items) != 2 {
		t.Fatalf("%q -> %+v", out, parsed)
	}
	first, second := parsed.Items[0], parsed.Items[1]
	if first.Name != "libssl3" || first.Current != "3.0.2-0ubuntu1.10" || first.Candidate != "3.0.2-0ubuntu1.12" || !first.Security {
		t.Fatalf("security first: %+v", first)
	}
	if second.Name != "newdep" || second.Current != "-" || second.Candidate != "1.4-2" || second.Security {
		t.Fatalf("new package: %+v", second)
	}
}

func TestHistoryAndInputs(t *testing.T) {
	changes := parseHistory("1700000000\tnginx\t1.18\t1.24\nnoise\n1700000100\tcurl\t7.8\t7.9\n")
	if len(changes) != 2 || changes[0].Name != "curl" || changes[1].From != "1.18" {
		t.Fatalf("%+v", changes)
	}
	s := &Service{Run: func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		return "", 0, nil
	}}
	if _, err := s.Upgrade(context.Background(), hosts.User{}, "h", []string{"nginx; rm -rf /"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := s.Rollback(context.Background(), hosts.User{}, "h", "curl", "1 2"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad version: %v", err)
	}
}

func TestRuntimeParsing(t *testing.T) {
	output := "R|php|/usr/bin/php8.1|manual|PHP 8.1.2 (cli)\nO|php|/usr/bin/php7.4|PHP 7.4.3 (cli)\nO|php|/usr/bin/php8.1|PHP 8.1.2 (cli)\nS|node|/usr/bin/node|v18.19.0\n"
	runtimes := parseRuntimes(output)
	if len(runtimes) != 2 || !runtimes[0].Managed || !runtimes[0].Manual || len(runtimes[0].Options) != 2 || runtimes[1].Managed || runtimes[1].Version != "v18.19.0" {
		t.Fatalf("%+v", runtimes)
	}
}

func TestSaveConfigChecksAndRestores(t *testing.T) {
	dir := t.TempDir()
	file := filepath.ToSlash(filepath.Join(dir, "app.conf"))
	if err := os.WriteFile(file, []byte("ok = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := Configs
	defer func() { Configs = saved }()
	Configs = append(append([]ConfigSpec{}, saved...), ConfigSpec{ID: "test", Title: "Test", Candidates: []string{file}, Validate: `grep -q '^ok' "$F" && echo "syntax ok"`, Apply: `echo reloaded`})
	s := &Service{Run: localRunner(t), Files: localFiles{}}
	ctx := context.Background()

	result, err := s.SaveConfig(ctx, hosts.User{}, "h", "test", "ok = 2\n", true)
	if err != nil || !result.Saved || !result.Checked || !strings.Contains(result.Check, "syntax ok") || !result.Applied || result.Apply != "reloaded" {
		t.Fatalf("good save: %+v %v", result, err)
	}
	if data, _ := os.ReadFile(file); string(data) != "ok = 2\n" {
		t.Fatalf("content %q", data)
	}
	if _, err = s.SaveConfig(ctx, hosts.User{}, "h", "test", "broken\n", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad save: %v", err)
	}
	if data, _ := os.ReadFile(file); string(data) != "ok = 2\n" {
		t.Fatalf("not restored: %q", data)
	}
	read, err := s.ReadConfig(ctx, hosts.User{}, "h", "test", "")
	if err != nil || read.Content != "ok = 2\n" || len(read.Backups) == 0 {
		t.Fatalf("read %+v %v", read, err)
	}
	list, err := s.ListConfigs(ctx, hosts.User{}, "h")
	if err != nil || !list[len(list)-1].Exists || list[len(list)-1].Path != file {
		t.Fatalf("list %+v %v", list[len(list)-1], err)
	}
}
