package desktopaccounts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/market"
)

func TestDesktopProbeAndInstall(t *testing.T) {
	desktop := parseDesktop("user|a|1|1\ndesktop|xterm|1\ninstall|running|Installing xfce4-session\n")
	if desktop == nil || desktop.FullDesktop || !desktop.XRDP || !desktop.InstallAvail || desktop.Install != "running" {
		t.Fatalf("%+v", desktop)
	}
	if full := parseDesktop("desktop|xfce4-session|1\ninstall||\n"); full == nil || !full.FullDesktop || full.InstallAvail {
		t.Fatalf("%+v", full)
	}
	s, scripts := linuxService(t, func(string) string { return "__STARTED__\n" })
	if err := s.InstallDesktop(context.Background(), "h"); err != nil {
		t.Fatal(err)
	}
	script := (*scripts)[0]
	job := market.DesktopInstallScript(installAfter)
	if !strings.Contains(script, "base64 -d") || !strings.Contains(script, "sp-market-"+market.DesktopJob) || !strings.Contains(job, "@xfce-desktop") || !strings.Contains(job, "enable_epel") || !strings.Contains(job, "write_session") || !strings.Contains(job, "autorun=") {
		t.Fatalf("install script:\n%s", script)
	}
	if shell, err := exec.LookPath("sh"); err == nil {
		for name, body := range map[string]string{"install": script, "job": job, "probe": desktopProbe, "session": sessionFunction + `write_session u /tmp`} {
			file := filepath.Join(t.TempDir(), name+".sh")
			_ = os.WriteFile(file, []byte(body), 0o600)
			if out, err := exec.Command(shell, "-n", file).CombinedOutput(); err != nil {
				t.Errorf("%s does not parse: %v %s", name, err, out)
			}
		}
	}
}

// After the install the remote desktop page still said "no graphical
// session": the Agent reports the desktop only when it connects. The job
// restarts it without waiting, once xrdp is up and only on success.
func TestDesktopInstallReconnectsTheAgent(t *testing.T) {
	job := market.DesktopInstallScript(installAfter)
	restart := strings.Index(job, "systemctl --no-block try-restart server-panel-agent.service")
	xrdp := strings.Index(job, "systemctl restart xrdp ||")
	done := strings.LastIndex(job, "__DONE__")
	if restart < 0 || xrdp < 0 || restart < xrdp || restart > done {
		t.Fatalf("restart at %d, xrdp at %d, done at %d", restart, xrdp, done)
	}
	if strings.Contains(agentReconnect, " &\n") || strings.Contains(agentReconnect, ") &") || strings.Contains(agentReconnect, "sleep") {
		t.Fatalf("a background restart is killed with the job's unit: %q", agentReconnect)
	}
}
