package market

import (
	"strings"
	"testing"
)

const debianProbe = `os.id=debian
os.like=
os.version=12
os.pretty=Debian GNU/Linux 12 (bookworm)
kernel=6.1.0-26-amd64
arch=x86_64
libc=glibc
glibc=2.36
cpus=2
mem.total=3900
mem.avail=2900
disk.free=40000
load1=0.10
systemd=1
pm=apt-get
uid=0
ports=22 80
tools=curl tar
probe=2
cpu.avx=1
`

func check(t *testing.T, id, probe, mode string) LineCheck {
	t.Helper()
	e, ok := Get(id)
	if !ok {
		t.Fatalf("no app %s", id)
	}
	c := Evaluate(e, ParseFacts(probe), mode)
	if len(c.Lines) == 0 {
		t.Fatalf("%s: no lines", id)
	}
	return c.Lines[len(c.Lines)-1]
}

func TestDockerAppNeedsDockerFirst(t *testing.T) {
	got := check(t, "uptime-kuma", debianProbe, "agent")
	if got.Status != "deps" || len(got.Needs) != 1 || got.Needs[0].App != "docker-ce" {
		t.Fatalf("without docker: %+v", got)
	}
	withDocker := debianProbe + "docker.version=27.3.1\ncompose.version=2.29.7\ndocker.running=1\n"
	if got := check(t, "uptime-kuma", withDocker, "agent"); got.Status != "ok" || len(got.Needs) != 0 {
		t.Fatalf("with docker: %+v", got)
	}
	// CentOS 7's own docker 1.13 is replaced by Docker CE.
	if got := check(t, "uptime-kuma", centos7Probe+"probe=2\n", "direct"); got.Status != "deps" || got.Needs[0].Line != "replace" {
		t.Fatalf("distro docker: %+v", got)
	}
}

func TestOldAgentCannotInstallNewApps(t *testing.T) {
	old := strings.Replace(debianProbe, "probe=2\n", "", 1)
	got := check(t, "lnmp", old, "agent")
	if got.Status != "blocked" || got.Reasons[0].Code != "AGENT_OLD" {
		t.Fatalf("old agent: %+v", got)
	}
	// Direct SSH hosts run the panel's own scripts.
	if got := check(t, "helm", old, "direct"); got.Status == "blocked" {
		t.Fatalf("direct host: %+v", got)
	}
}

func TestStackJavaComesFromItsOwnJDK(t *testing.T) {
	got := check(t, "lntp", strings.Replace(centos7Probe, "java.raw=openjdk version \"1.8.0_412\"\n", "", 1)+"probe=2\n", "direct")
	for _, r := range got.Reasons {
		if r.Code == "JAVA" {
			t.Fatalf("JDK is part of the stack: %+v", got.Reasons)
		}
	}
	if len(got.Needs) != 0 {
		t.Fatalf("needs: %+v", got.Needs)
	}
}

func TestTomcatNeedsAJDK(t *testing.T) {
	got := check(t, "tomcat", debianProbe, "agent")
	if got.Status != "deps" || got.Needs[0].App != "jdk" || got.Needs[0].Line != "17" {
		t.Fatalf("tomcat 11: %+v", got)
	}
}

func TestAVXIsRequiredForMongo(t *testing.T) {
	noAVX := strings.Replace(debianProbe, "cpu.avx=1", "cpu.avx=0", 1) + "docker.version=27.3.1\ncompose.version=2.29.7\ndocker.running=1\n"
	if got := check(t, "mongo-docker", noAVX, "agent"); got.Status != "blocked" {
		t.Fatalf("no avx: %+v", got)
	}
}

func TestStackScriptRunsEachComponent(t *testing.T) {
	script, err := InstallScript("lnmp", "1", "job-12345678")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`run_component 'nginx'`, `run_component 'mysql'`, `run_component 'php'`, `fastcgi_pass $FPM;`, `owned=%s`} {
		if !strings.Contains(script, want) {
			t.Fatalf("lnmp script misses %q", want)
		}
	}
	compose, err := InstallScript("wordpress", "6", "job-12345678")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SPCOMPOSE", "pick_port SP_PORT1 8080", "SP_PW1=${SP_PW1:-$(gen_password)}", "docker.m.daocloud.io/"} {
		if !strings.Contains(compose, want) {
			t.Fatalf("wordpress script misses %q", want)
		}
	}
	if strings.Contains(compose, "\t") || strings.Contains(script, "\t") {
		t.Fatal("scripts must not contain tabs")
	}
}
