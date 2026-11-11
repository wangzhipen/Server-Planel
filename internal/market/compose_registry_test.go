package market

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestComposePullPrefersReachableRegistry(t *testing.T) {
	bin, err := exec.LookPath("bash")
	if runtime.GOOS == "windows" {
		bin = filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
		_, err = os.Stat(bin)
	}
	if err != nil {
		t.Fatal("Bash is required for the real install-script regression", err)
	}
	for _, tc := range []struct{ name, mode, saved, failPrimary, failHub, slowPrimary, want string }{
		{"reachable-first", "normal", "", "0", "0", "0", "dockerproxy.net/"},
		{"daemon-fallback", "fail", "", "0", "0", "0", "-"},
		{"pull-failure-fallback", "normal", "", "1", "0", "0", "dockerproxy.net/\n-"},
		{"previous-good-source", "good", "dockerproxy.net/", "0", "0", "0", "dockerproxy.net/"},
		{"unreachable-hints-not-discarded", "fail", "", "0", "1", "0", "-\ndocker.m.daocloud.io/\ndockerproxy.net/"},
		{"stalled-pull-fallback", "normal", "", "0", "0", "1", "dockerproxy.net/\n-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			posix := filepath.ToSlash(dir)
			if runtime.GOOS == "windows" {
				posix = "/" + strings.ToLower(posix[:1]) + posix[2:]
			}
			for _, name := range []string{"bin", "project"} {
				if err = os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write("project/.env", "SP_HUB=\nSP_GHCR=ghcr.io/\n")
			write("config", "SP_HUB=\nSP_GHCR=ghcr.io/\n")
			write("bin/curl", "#!/bin/sh\ncase \"$CURL_MODE\" in fail) printf 000; exit 28;; good) printf 401; exit 0;; esac\ncase \"$*\" in *dockerproxy.net*) printf 401;; *) printf 000; exit 28;; esac\n")
			write("bin/fake-compose", `#!/bin/sh
case "$*" in *pull*) . ./.env; printf '%s\n' "${SP_HUB:--}" >> "$CALL_LOG"; case "$SP_HUB" in *daocloud*) exit 1;; dockerproxy.net/) [ "$FAIL_PRIMARY" = 1 ] && exit 1; if [ "$SLOW_PRIMARY" = 1 ]; then printf '%s\n' "$$" > ../slow.pid; exec sleep 30; fi;; '') [ "$FAIL_HUB" = 1 ] && exit 1;; esac;; esac
exit 0
`)
			script, err := InstallScript("wordpress", "6", "job-registry-test")
			if err != nil {
				t.Fatal(err)
			}
			start := strings.Index(script, "stage downloading\n")
			if start < 0 {
				t.Fatal("missing actual pull stage")
			}
			end := strings.Index(script[start:], "stage starting\n")
			if end < 0 {
				t.Fatal("missing actual pull stage")
			}
			prefix := "WORK='" + posix + "'; PREFIX=\"$WORK/project\"; ENVF=\"$WORK/config\"; DC=\"$WORK/bin/fake-compose\"; PROJ=fixture; SP_HUB=\"\"; SP_GHCR=ghcr.io/; CALL_LOG=\"$WORK/calls\"; export CALL_LOG; PATH=\"$WORK/bin:$PATH\"; export PATH\n" +
				"stage(){ :; }; info(){ :; }; warn(){ :; }; fail(){ exit 1; }; sleep(){ command sleep 0.1; }\n" + composeHelpers + "\n"
			prefix += "SP_HUB='" + tc.saved + "'\n"
			write("pull.sh", prefix+script[start:start+end]+"\nif [ -f \"$WORK/slow.pid\" ] && kill -0 \"$(cat \"$WORK/slow.pid\")\" 2>/dev/null; then echo 'stalled pull child survived fallback'; exit 99; fi\n")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, bin, filepath.Join(dir, "pull.sh"))
			command.Dir = dir
			command.Env = append(os.Environ(), "CURL_MODE="+tc.mode, "FAIL_PRIMARY="+tc.failPrimary, "FAIL_HUB="+tc.failHub, "SLOW_PRIMARY="+tc.slowPrimary)
			if out, err := command.CombinedOutput(); err != nil {
				t.Fatalf("real pull-stage script: %v %s", err, out)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(calls)) != tc.want {
				t.Fatalf("registry order / fallback changed; calls=%q want=%q", calls, tc.want)
			}
		})
	}
}
