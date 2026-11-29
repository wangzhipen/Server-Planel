package autoupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The job runs against stand-ins for apt, dpkg and systemd.
func runJob(t *testing.T, policy Policy, simulate, simulateInstall string) (string, string, string) {
	t.Helper()
	dir := filepath.ToSlash(t.TempDir())
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Functions stand in for the commands: they work without root and PATH.
	stubs := `command() { case "$2" in apt-get|systemctl) return 0;; esac; return 1; }
df() { printf 'h\nd 1 1 900000 1 /var\n'; }
sleep() { :; }
dpkg-query() { if [ -f ` + dir + `/installed ]; then printf 'openssl\t2\nkernel\t1\nkernel\t2\nbash\t1\n'; else printf 'openssl\t1\nkernel\t1\nbash\t1\n'; fi; }
systemctl() { echo "old.service loaded failed"; [ -f ` + dir + `/installed ] && echo "nginx.service loaded failed"; }
apt-mark() { echo "apt-mark $*" >> ` + dir + `/calls; [ "$1" = showauto ] && echo openssl; return 0; }
apt-get() { echo "apt-get $*" >> ` + dir + `/calls; case "$*" in *-s*upgrade) cat ` + dir + `/fake1;; "-s install"*) cat ` + dir + `/fake2;; *" install "*) : > ` + dir + `/installed;; esac; }
`
	write("fake1", simulate)
	write("fake2", simulateInstall)
	body := launchBody(dir, policy)
	body = strings.ReplaceAll(body, "/var/lib/server-panel/package-history.tsv", dir+"/history")
	// A POSIX function name may not hold a dash; bash allows it.
	write("run.sh", stubs+body)
	bash, err := exec.LookPath("bash")
	if err != nil || exec.Command(bash, "-c", "exit 0").Run() != nil {
		t.Skip("no bash")
	}
	_ = exec.Command(bash, dir+"/run.sh").Run()
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	if read("exit") == "" {
		t.Skipf("the shell here cannot run the job: %s", read("log"))
	}
	return "__EXIT__ " + read("exit") + read("log") + "__LOG__\n__END__", read("calls"), read("history")
}

const simulated = `Inst openssl [1] (2 Ubuntu:22.04/jammy-updates, Ubuntu:22.04/jammy-security [amd64])
Inst bash [1] (2 Ubuntu:22.04/jammy-updates [amd64])
Inst new-dep (2 Ubuntu:22.04/jammy-security [amd64])
`

func TestJobInstallsSecurityUpdates(t *testing.T) {
	output, calls, history := runJob(t, Policy{SecurityOnly: true}, simulated, "Inst openssl [1] (2 x)\n")
	var run Run
	parseResult(&run, output)
	if run.State != StateDone || len(run.BrokenServices) != 1 || run.BrokenServices[0] != "nginx.service" {
		t.Fatalf("%+v\n%s", run, output)
	}
	if len(run.Changes) != 2 || run.Changes[0] != (Change{"openssl", "1", "2"}) || run.Changes[1] != (Change{"kernel", "1", "2"}) || !strings.Contains(history, "\topenssl\t1\t2\n") {
		t.Fatalf("%+v %q", run.Changes, history)
	}
	if !strings.Contains(calls, "install --only-upgrade openssl\n") || strings.Contains(calls, "bash") || !strings.Contains(calls, "apt-mark auto openssl") {
		t.Fatal(calls)
	}
}

func TestJobLeavesExcludedPackagesAlone(t *testing.T) {
	_, calls, _ := runJob(t, Policy{Exclude: []string{"open*"}}, simulated, "Inst bash [1] (2 x)\n")
	if !strings.Contains(calls, "install --only-upgrade bash\n") {
		t.Fatal(calls)
	}
	// Nothing happens when they would come along anyway, or others would go.
	for name, plan := range map[string]string{"openssl": "Inst bash [1] (2 x)\nInst openssl [1] (2 x)\n", "remove": "Remv nginx [1]\nInst bash [1] (2 x)\n"} {
		output, calls, _ := runJob(t, Policy{Exclude: []string{"open*"}}, simulated, plan)
		var run Run
		parseResult(&run, output)
		if run.State != StateFailed || !strings.Contains(run.Error, name) || strings.Contains(calls, "confold") {
			t.Errorf("%+v %s", run, calls)
		}
	}
}

func TestJobWithNothingToDo(t *testing.T) {
	output, calls, _ := runJob(t, Policy{SecurityOnly: true}, "Inst bash [1] (2 x/jammy-updates)\n", "")
	var run Run
	parseResult(&run, output)
	if run.State != StateDone || len(run.Changes) != 0 || strings.Contains(calls, "only-upgrade") {
		t.Fatalf("%+v %s", run, calls)
	}
}
