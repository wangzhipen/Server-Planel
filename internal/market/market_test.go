package market

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func firstVersion(e Entry) (string, bool) {
	for i := len(e.Lines) - 1; i >= 0; i-- {
		if len(e.Lines[i].Versions) > 0 {
			return e.Lines[i].Versions[0], true
		}
	}
	return "", false
}

func TestEveryAppHasAnInstallableFallbackVersion(t *testing.T) {
	if len(Apps()) < 60 {
		t.Fatalf("catalog has only %d apps", len(Apps()))
	}
	seen := map[string]bool{}
	for _, e := range Apps() {
		if seen[e.ID] {
			t.Fatalf("duplicate app %s", e.ID)
		}
		seen[e.ID] = true
		if !appRE.MatchString(e.ID) {
			t.Fatalf("bad id %q", e.ID)
		}
		v, ok := firstVersion(e)
		if !ok {
			t.Fatalf("%s has no fallback version", e.ID)
		}
		if _, _, err := ValidateVersion(e.ID, v); err != nil {
			t.Fatalf("%s %s: %v", e.ID, v, err)
		}
		known := false
		for _, c := range Categories {
			known = known || c.ID == e.Category
		}
		if !known {
			t.Fatalf("%s: unknown category %s", e.ID, e.Category)
		}
	}
}

func TestVersionValidationRejectsInjection(t *testing.T) {
	for _, v := range []string{"7.4.1;rm -rf /", "$(id)", "7.4 1", "../../etc", "", "'x'"} {
		if _, _, err := ValidateVersion("redis", v); err == nil {
			t.Fatalf("accepted %q", v)
		}
	}
	if _, _, err := ValidateVersion("nope", "1.0.0"); err == nil {
		t.Fatal("unknown app accepted")
	}
	if _, line, err := ValidateVersion("redis", "7.4.11"); err != nil || line.ID != "7.4" {
		t.Fatalf("redis 7.4.11 -> %v %v", line.ID, err)
	}
	if _, line, err := ValidateVersion("jdk", "8u504b01"); err != nil || line.ID != "8" {
		t.Fatalf("jdk 8u504b01 -> %v %v", line.ID, err)
	}
	if _, line, err := ValidateVersion("nginx", "1.30.2"); err != nil || line.ID != "1.30" {
		t.Fatalf("nginx auto line -> %v %v", line.ID, err)
	}
	if ValidJob("x; reboot") || !ValidJob("0f0e1d2c-aaaa-bbbb-cccc-000011112222") {
		t.Fatal("job validation")
	}
}

// Every generated script must parse under POSIX sh.
func TestGeneratedScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	shells := []string{sh}
	// Installers also run through Bash on Linux. Its parser treats quotes in
	// parameter expansions differently from POSIX-mode sh (including Git sh).
	if bash, err := exec.LookPath("bash"); err == nil {
		shells = append(shells, bash)
	}
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, shell := range shells {
			if out, err := exec.Command(shell, "-n", path).CombinedOutput(); err != nil {
				t.Fatalf("%s does not parse with %s: %v\n%s", name, shell, err, out)
			}
		}
	}
	job := "0f0e1d2c-aaaa-bbbb-cccc-000011112222"
	for _, e := range Apps() {
		v, _ := firstVersion(e)
		install, err := InstallScript(e.ID, v, job)
		if err != nil {
			t.Fatalf("%s: %v", e.ID, err)
		}
		write(e.ID+"-install.sh", install)
		launch, err := LaunchCommand(install, job)
		if err != nil {
			t.Fatal(err)
		}
		write(e.ID+"-launch.sh", launch)
		uninstall, err := UninstallScript(e.ID, v, job, true)
		if err != nil {
			t.Fatalf("%s: %v", e.ID, err)
		}
		write(e.ID+"-uninstall.sh", uninstall)
	}
	write("probe.sh", ProbeScript())
	write("list.sh", ListScript())
	status, _ := StatusScript(job, 42)
	write("status.sh", status)
	cancel, _ := CancelScript(job)
	write("cancel.sh", cancel)
}

const centos7Probe = `os.id=centos
os.like=rhel fedora
os.version=7
os.pretty=CentOS Linux 7 (Core)
kernel=3.10.0-1160.el7.x86_64
arch=x86_64
libc=glibc
glibc=2.17
cpus=4
mem.total=5736
mem.avail=2560
disk.free=5541
load1=0.20
systemd=1
pm=yum
gcc=4.8.5
gcc.toolsets=11
openssl=1.0.2k
java.raw=openjdk version "1.8.0_412"
uid=0
sudo=0
ports=22 80 3000 5433 9090
tools=curl tar xz
docker.distro=docker-1.13.1-210.git7d71120.el7.centos.x86_64
installed=redis@7.4.11
net.registry.npmmirror.com=200
net.download.redis.io=200
net.mirrors.aliyun.com=200
net.dlcdn.apache.org=000
net.caddyserver.com=000
`

func lineStatus(t *testing.T, id, line string) LineCheck {
	t.Helper()
	e, _ := Get(id)
	check := Evaluate(e, ParseFacts(centos7Probe), "direct")
	for _, l := range check.Lines {
		if l.Line == line {
			return l
		}
	}
	t.Fatalf("%s has no line %s: %+v", id, line, check)
	return LineCheck{}
}

func TestCentOS7Compatibility(t *testing.T) {
	facts := ParseFacts(centos7Probe)
	if facts.Family != "rhel" || facts.EL != 7 || facts.Java != 8 || facts.Glibc != "2.17" || !facts.Root || len(facts.GccToolsets) != 1 {
		t.Fatalf("facts: %+v", facts)
	}
	cases := []struct{ app, line, status, code string }{
		{"nodejs", "22", "ok", "GLIBC_COMPAT"},
		{"nodejs", "24", "blocked", "GLIBC"},
		{"bun", "1", "blocked", "KERNEL"},
		{"redis", "7.4", "ok", "GCC_TOOLSET"},
		{"kafka", "4.3", "deps", "JAVA"},
		{"tomcat", "9", "ok", "JAVA_OK"},
		{"mongodb", "8.0", "blocked", "EL_VERSION"},
		{"mongodb", "7.0", "ok", ""},
		{"php", "8.4", "blocked", "EL_VERSION"},
		{"docker-ce", "repo", "blocked", "DOCKER_DISTRO"},
		{"caddy", "latest", "warn", "RELAY"},
		{"grafana", "12", "ok", "PORT_BUSY"},
		{"dotnet", "8.0", "blocked", "GLIBC"},
	}
	for _, c := range cases {
		got := lineStatus(t, c.app, c.line)
		if got.Status != c.status {
			t.Fatalf("%s %s: status %s, want %s (%+v)", c.app, c.line, got.Status, c.status, got.Reasons)
		}
		if c.code != "" {
			found := false
			for _, r := range got.Reasons {
				found = found || r.Code == c.code
			}
			if !found {
				t.Fatalf("%s %s: missing %s in %+v", c.app, c.line, c.code, got.Reasons)
			}
		}
	}
	redis := Evaluate(func() Entry { e, _ := Get("redis"); return e }(), facts, "direct")
	if len(redis.Installed) != 1 || redis.Installed[0] != "7.4.11" {
		t.Fatalf("installed: %+v", redis.Installed)
	}
	if !strings.Contains(ProbeScript(), "registry.npmmirror.com") {
		t.Fatal("probe misses sources")
	}
}

func TestNonRootDirectAccountIsBlocked(t *testing.T) {
	facts := ParseFacts(strings.Replace(centos7Probe, "uid=0", "uid=1000", 1))
	e, _ := Get("go")
	if check := Evaluate(e, facts, "direct"); check.Status != "blocked" {
		t.Fatalf("direct non-root: %+v", check)
	}
	if check := Evaluate(e, facts, "agent"); check.Status == "blocked" {
		t.Fatalf("agent uses the root broker: %+v", check)
	}
}

func TestParseSumFormats(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	script := `set -u
` + extractFunc("parse_sum") + `
parse_sum 'f2d8f6a4b5c3e2d1f0a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7  deno-x86_64.zip'
parse_sum 'kafka_2.13-4.3.1.tgz: 3A4F 9C1E 0B2D
 8E7F'
`
	out, err := exec.Command(sh, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	lines := strings.Fields(string(out))
	if len(lines) != 2 || lines[0] != "f2d8f6a4b5c3e2d1f0a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7" || lines[1] != "3a4f9c1e0b2d8e7f" {
		t.Fatalf("parse_sum: %q", out)
	}
}

func extractFunc(name string) string {
	start := strings.Index(prelude, name+"(){")
	end := strings.Index(prelude[start:], "\ndigest(){")
	return prelude[start : start+end]
}

// Mirrors count: an app is reachable through any of its download hosts,
// unreachable archives are relayed by the panel, and installers that
// download by themselves still need the host online.
func TestDownloadHostsAndRelay(t *testing.T) {
	nginx, _ := Get("nginx")
	hosts := strings.Join(nginx.DownloadHosts(), " ")
	if !strings.Contains(hosts, "mirrors.huaweicloud.com") || !strings.Contains(hosts, "nginx.org") {
		t.Fatalf("nginx hosts: %s", hosts)
	}
	if !RelayHost("mirrors.huaweicloud.com") || RelayHost("evil.example.com") {
		t.Fatal("relays only from catalog hosts")
	}
	if !strings.Contains(ProbeScript(), "mirrors.huaweicloud.com") {
		t.Fatal("the probe checks mirrors too")
	}
	facts := Facts{Family: "debian", OSID: "debian", Arch: "amd64", Libc: "glibc", Glibc: "2.36", Kernel: "6.1.0", CPUs: 2, MemTotalMB: 4096, DiskFreeMB: 50000, Systemd: true, Root: true, Probe: ProbeVersion,
		Network: map[string]bool{"nginx.org": false, "mirrors.huaweicloud.com": true}}
	line := nginx.Lines[len(nginx.Lines)-1]
	if check := evaluateLine(nginx, line, facts, "agent"); check.Status == "blocked" {
		t.Fatalf("a reachable mirror is enough: %+v", check.Reasons)
	}
	facts.Network["mirrors.huaweicloud.com"] = false
	check := evaluateLine(nginx, line, facts, "agent")
	if check.Status == "blocked" || !hasCode(check, "RELAY") {
		t.Fatalf("relayed: %+v", check.Reasons)
	}
	k3s, _ := Get("k3s")
	facts.Network = map[string]bool{}
	for _, host := range k3s.DownloadHosts() {
		facts.Network[host] = false
	}
	if check := evaluateLine(k3s, k3s.Lines[0], facts, "agent"); !hasCode(check, "NETWORK") {
		t.Fatalf("installers need the host online: %+v", check.Reasons)
	}
}

func hasCode(check LineCheck, code string) bool {
	for _, reason := range check.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}
