package web

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
)

// installHarness serves the real /agent/linux/ handler over the panel's own
// self-signed certificate from a fake release, so the generated install
// command runs end to end: download with curl or wget, SHA-256 checks of
// install.sh, the certificate and the Agent, the clock check, and the hand
// over to the installer (a stub that records the token and environment).
type installHarness struct {
	t      *testing.T
	server *Server
	url    string
	dir    string
}

func newInstallHarness(t *testing.T) *installHarness {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no POSIX shell")
	}
	root := t.TempDir()
	t.Setenv("PANEL_RELEASE_DIR", root)
	write := func(name, body string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("server-panel-agent", "#!/bin/sh\necho test-agent\n")
	write("server-panel-docker-broker", "#!/bin/sh\n")
	write("deploy/agent/install-v8-linux.sh", "cat > \"$SP_OUT.token\"\nenv > \"$SP_OUT.env\"\n")
	write("deploy/systemd/server-panel-software-broker.service", "[Unit]\n")
	write("server-panel-agent.exe", "MZ test agent")
	installer, err := os.ReadFile("../../deploy/agent/install-windows.ps1")
	if err != nil {
		t.Fatal(err)
	}
	write("deploy/agent/install-windows.ps1", string(installer))
	manager, err := paneltls.New(t.TempDir(), 8443)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{}
	server.services.PanelTLS = manager
	mux := http.NewServeMux()
	mux.HandleFunc("/agent/linux/", server.linuxAgentArtifact)
	mux.HandleFunc("/agent/windows/bootstrap.ps1", server.windowsBootstrapScript)
	mux.HandleFunc("/agent/windows/server-panel-agent.exe", server.windowsAgentArtifact)
	httpServer := httptest.NewUnstartedServer(mux)
	httpServer.TLS = &tls.Config{GetCertificate: manager.GetCertificate}
	httpServer.StartTLS()
	t.Cleanup(httpServer.Close)
	port := httpServer.Listener.Addr().(interface{ String() string }).String()
	port = port[strings.LastIndex(port, ":")+1:]
	return &installHarness{t: t, server: server, url: "localhost:" + port, dir: t.TempDir()}
}

func (h *installHarness) request() *http.Request {
	request := httptest.NewRequest(http.MethodGet, "https://"+h.url+"/api/v8/hosts/h1/agent/enrollment-token", nil)
	request.Host = h.url
	request.TLS = &tls.ConnectionState{}
	return request
}

func (h *installHarness) command() string {
	request := httptest.NewRequest(http.MethodGet, "https://"+h.url+"/api/v8/hosts/h1/agent/enrollment-token", nil)
	request.Host = h.url
	request.TLS = &tls.ConnectionState{}
	command := h.server.linuxInstallCommand(request, "tok-123", "host-1", "agent-1")
	if command == "" {
		h.t.Fatal("no install command")
	}
	return command
}

// shellBin builds a PATH holding only the tools the command may use, so
// "curl missing" and "no sudo" are real conditions, not assumptions.
func (h *installHarness) shellBin(t *testing.T, fetcher string, sudo bool) string {
	t.Helper()
	bin, err := os.MkdirTemp(h.dir, "bin")
	if err != nil {
		t.Fatal(err)
	}
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"sh", "cat", "rm", "mktemp", "mkdir", "chmod", "tr", "awk", "df", "uname", "sha256sum", "env", fetcher} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		stub(tool, "exec '"+filepath.ToSlash(path)+"' \"$@\"\n")
	}
	realDate, err := exec.LookPath("date")
	if err != nil {
		t.Skip("date is not installed")
	}
	stub("date", "if [ \"$1\" = +%s ] && [ -n \"${SP_FAKE_NOW:-}\" ]; then echo \"$SP_FAKE_NOW\"; else exec '"+filepath.ToSlash(realDate)+"' \"$@\"; fi\n")
	stub("id", "echo 0\n")
	stub("systemctl", "exit 1\n")
	if sudo {
		stub("sudo", "echo sudo > \"$SP_OUT.sudo\"; exec \"$@\"\n")
	}
	return bin
}

func (h *installHarness) run(command, bin string, extra ...string) (string, error) {
	h.t.Helper()
	tmp, err := os.MkdirTemp(h.dir, "tmp")
	if err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Env = append([]string{"PATH=" + bin, "TMPDIR=" + filepath.ToSlash(tmp), "SP_OUT=" + filepath.ToSlash(filepath.Join(h.dir, "out")), "NO_PROXY=*", "no_proxy=*", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}, extra...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func (h *installHarness) out(suffix string) string {
	data, _ := os.ReadFile(filepath.Join(h.dir, "out"+suffix))
	return string(data)
}

func (h *installHarness) reset() {
	for _, suffix := range []string{".token", ".env", ".sudo"} {
		_ = os.Remove(filepath.Join(h.dir, "out"+suffix))
	}
}

func TestLinuxInstallCommandEndToEnd(t *testing.T) {
	h := newInstallHarness(t)
	command := h.command()
	if !strings.HasPrefix(command, "printf '%s' ") || strings.Contains(command, "BEGIN CERTIFICATE") || strings.Contains(command, "base64") {
		t.Fatalf("the command must start with printf and pin the certificate by hash: %s", command)
	}
	if len(command) > 900 {
		t.Fatalf("command is %d characters; it should stay short", len(command))
	}
	for _, variant := range []struct {
		fetcher string
		sudo    bool
	}{{"curl", true}, {"curl", false}, {"wget", false}} {
		t.Run(fmt.Sprintf("%s sudo=%v", variant.fetcher, variant.sudo), func(t *testing.T) {
			h.reset()
			output, err := h.run(command, h.shellBin(t, variant.fetcher, variant.sudo))
			if err != nil {
				t.Fatalf("install failed: %v\n%s", err, output)
			}
			if got := h.out(".token"); got != "tok-123" {
				t.Fatalf("installer got token %q\n%s", got, output)
			}
			env := h.out(".env")
			for _, want := range []string{"PANEL_URL=https://" + h.url, "HOST_ID=host-1", "AGENT_ID=agent-1", "PANEL_CA_FILE=/"} {
				if !strings.Contains(env, want) {
					t.Fatalf("installer environment lacks %s:\n%s", want, env)
				}
			}
			if strings.Contains(env, "tok-123") {
				t.Fatal("the token must not travel in the environment")
			}
			if (h.out(".sudo") != "") != variant.sudo {
				t.Fatalf("sudo use = %q, want %v", h.out(".sudo"), variant.sudo)
			}
		})
	}
	t.Run("wrong certificate hash keeps the token unused", func(t *testing.T) {
		h.reset()
		bad := strings.Replace(command, "PANEL_CA_SHA256=", "PANEL_CA_SHA256=0", 1)
		bad = strings.Replace(bad, " HOST_ID=", "0 HOST_ID=", 1)
		output, err := h.run(bad, h.shellBin(t, "curl", false))
		if err == nil || !strings.Contains(output, "certificate does not match") || h.out(".token") != "" {
			t.Fatalf("a different certificate must stop the install before registration: %v\n%s", err, output)
		}
	})
	t.Run("clock skew is reported before registration", func(t *testing.T) {
		h.reset()
		output, err := h.run(command, h.shellBin(t, "curl", false), "SP_FAKE_NOW="+strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10))
		if err == nil || !strings.Contains(output, "clock is") || h.out(".token") != "" {
			t.Fatalf("a skewed clock must stop the install before registration: %v\n%s", err, output)
		}
	})
	t.Run("changed install.sh is refused", func(t *testing.T) {
		h.reset()
		bad := strings.Replace(command, `{ echo "`, `{ echo "0`, 1)
		output, err := h.run(bad, h.shellBin(t, "curl", false))
		if err == nil || !strings.Contains(output, "install.sh does not match") || h.out(".token") != "" {
			t.Fatalf("a changed install.sh must not run: %v\n%s", err, output)
		}
	})
	t.Run("panel-driven SSH install reads the token from stdin", func(t *testing.T) {
		h.reset()
		request := h.request()
		command := sshInstallCommand(h.server.linuxInstallCommand(request, sshInstallTokenPlaceholder, "host-1", "agent-1"))
		if strings.Contains(command, sshInstallTokenPlaceholder) || !strings.Contains(command, "sudo -n") {
			t.Fatalf("the SSH variant must read the token from stdin and never prompt for a password: %s", command)
		}
		// Exactly as the host runs it: stdin closed inside the command.
		cmd := exec.Command("sh", "-c", hostexec.WrapForTest(command))
		cmd.Env = []string{"PATH=" + h.shellBin(t, "curl", true), "TMPDIR=" + filepath.ToSlash(t.TempDir()), "SP_OUT=" + filepath.ToSlash(filepath.Join(h.dir, "out")), "NO_PROXY=*", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
		cmd.Stdin = strings.NewReader("tok-123\n")
		if output, err := cmd.CombinedOutput(); err != nil || h.out(".token") != "tok-123" {
			t.Fatalf("%v\n%s", err, output)
		}
		if h.out(".sudo") != "" {
			t.Fatal("a root session must not go through sudo")
		}
	})
	for _, shell := range []string{"dash", "bash"} {
		if path, err := exec.LookPath(shell); err == nil {
			t.Run(shell, func(t *testing.T) {
				h.reset()
				cmd := exec.Command(path, "-c", command)
				cmd.Env = []string{"PATH=" + h.shellBin(t, "curl", false), "TMPDIR=" + filepath.ToSlash(t.TempDir()), "SP_OUT=" + filepath.ToSlash(filepath.Join(h.dir, "out")), "NO_PROXY=*", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
				if output, err := cmd.CombinedOutput(); err != nil || h.out(".token") != "tok-123" {
					t.Fatalf("%s: %v\n%s", shell, err, output)
				}
			})
		}
	}
}

// TestWindowsInstallCommandEndToEnd runs the generated Windows command in
// Windows PowerShell 5.1 (and PowerShell 7 when installed) up to the
// installer's preflight: download through the compiled certificate pin, the
// SHA-256 check, the installer fetching and checking the panel certificate,
// and the clock check. The administrator check is left out and the installer
// stops after its checks (-PreflightOnly), so nothing is installed.
func TestWindowsInstallCommandEndToEnd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	h := newInstallHarness(t)
	command := h.server.windowsInstallCommand(h.request(), "tok-123", "host-1", "agent-1")
	if command == "" || strings.Contains(command, "-PanelCaPem") || !strings.Contains(command, "-PanelCaThumbprint ") {
		t.Fatalf("the command must pin the certificate by thumbprint: %s", command)
	}
	admin := strings.Index(command, "if (-not ([Security.Principal.WindowsPrincipal]")
	end := strings.Index(command, "run this command again.' }; ")
	if admin < 0 || end < 0 {
		t.Fatal("administrator check not found")
	}
	test := command[:admin] + command[end+len("run this command again.' }; "):]
	test = strings.Replace(test, " -RegistrationToken ", " -PreflightOnly -RegistrationToken ", 1)
	run := func(t *testing.T, shell, script string) (string, error) {
		path, err := exec.LookPath(shell)
		if err != nil {
			t.Skipf("%s is not installed", shell)
		}
		output, err := exec.Command(path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script).CombinedOutput()
		return string(output), err
	}
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			output, err := run(t, shell, test)
			if err != nil || !strings.Contains(output, "Preflight passed") {
				t.Fatalf("%s: %v\n%s", shell, err, output)
			}
		})
	}
	t.Run("wrong thumbprint", func(t *testing.T) {
		at := strings.Index(test, "-PanelCaThumbprint ") + len("-PanelCaThumbprint ")
		bad := test[:at] + strings.Repeat("0", 40) + test[at+40:]
		output, err := run(t, "powershell.exe", bad)
		if err == nil || strings.Contains(output, "Preflight passed") {
			t.Fatalf("a different certificate must stop the installer:\n%s", output)
		}
	})
}
