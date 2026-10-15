package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebshellScanFindsBackdoorsNotNormalCode(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	site := t.TempDir()
	files := map[string]string{
		"index.php":           "<?php echo 'hello'; include 'lib.php'; ?>",
		"lib.php":             "<?php function render($x) { return htmlspecialchars($x); } ?>",
		"shell.php":           "<?php @eval($_POST['cmd']); ?>",
		"img/logo.php":        "<?php echo 1; ?>",
		"wp/cache.php":        "<?php eval(base64_decode('ZWNobyAxOw==')); ?>",
		"cmd.jsp":             "<% Runtime.getRuntime().exec(request.getParameter(\"c\")); %>",
		"admin/settings.php":  "<?php $f = $_GET['fn']($_GET['arg']); ?>",
		"uploads/avatar.png":  "png",
		"uploads/evil.php":    "<?php echo 1; ?>",
		"lib/Files/Mime.php":  "<?php class Mime {} ?>",
		"js/image/view.php":   "<?php return []; ?>",
		"vendor/notshell.inc": "<?php // eval is mentioned in a comment only ?>",
	}
	for name, body := range files {
		path := filepath.Join(site, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.ToSlash(site)
	if converted, err := exec.Command("cygpath", "-u", site).Output(); err == nil {
		root = strings.TrimSpace(string(converted)) // Git Bash on Windows
	}
	body := strings.Replace(webshellJobBody(), "for d in /var/www ", "for d in "+root+" ", 1)
	cmd := exec.Command("sh", "-c", body)
	if shell, err := exec.LookPath("sh"); err == nil {
		// On Windows, Git Bash's own find and sort must win over System32's.
		cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("scan failed: %v\n%s", err, out)
	}
	report, ok := parseWebshell(string(out))
	if !ok {
		t.Fatalf("no report:\n%s", out)
	}
	found := map[string]Severity{}
	for _, item := range report.Findings {
		found[filepath.Base(item.Path)] = item.Severity
	}
	want := map[string]Severity{"shell.php": Critical, "cache.php": High, "cmd.jsp": Critical, "settings.php": High, "evil.php": Medium}
	wantPath := map[string]string{"shell.php": "shell.php", "cache.php": "wp/cache.php", "cmd.jsp": "cmd.jsp", "settings.php": "admin/settings.php", "evil.php": "uploads/evil.php"}
	for name, severity := range want {
		if _, err := os.Stat(filepath.Join(site, wantPath[name])); err != nil {
			t.Logf("%s was removed by the local antivirus; skipped", name)
			continue
		}
		if found[name] != severity {
			t.Fatalf("%s: got %q want %q (all: %v)\n%s", name, found[name], severity, found, out)
		}
	}
	for _, clean := range []string{"index.php", "lib.php", "notshell.inc", "logo.php", "Mime.php", "view.php"} {
		if _, ok := found[clean]; ok {
			t.Fatalf("false positive on %s: %v", clean, found)
		}
	}
	if report.Files < 5 || len(webshellEvents("h1", report)) != len(report.Findings) {
		t.Fatalf("report = %+v", report)
	}
}

func TestRkhunterAndContainerParsers(t *testing.T) {
	rk, ok := parseRkhunter("noise\n__REPORT__\nWarning: The command '/usr/bin/egrep' has been replaced by a script: /usr/bin/egrep: POSIX shell script\nWarning: The file properties have changed:\n         File: /usr/bin/ssh\n         Current hash: aaa\nWarning: Suckit Rootkit                          [ Warning ]\n__END__\n")
	if !ok || rk.Ignored != 1 || len(rk.Warnings) != 2 || rk.Warnings[0].Severity != High || rk.Warnings[1].Severity != Critical || !strings.Contains(rk.Warnings[0].Text, "/usr/bin/ssh") {
		t.Fatalf("rkhunter = %+v", rk)
	}
	sample := "C\t/web\tnginx:1.25\tfalse\tbridge\t\t\t/srv/site>/usr/share/nginx/html,\t|8080|80/tcp,\t[]\n" +
		"C\t/portainer\tportainer/portainer\tfalse\tbridge\t\t\t/var/run/docker.sock>/var/run/docker.sock,\t127.0.0.1|9000|9000/tcp,\t[]\n" +
		"C\t/db\tmysql:5.7\ttrue\thost\thost\t\t\t0.0.0.0|3306|3306/tcp,\t[SYS_ADMIN]\n" +
		"API\t0.0.0.0:2375\nTRIVY\nV\tmysql:5.7\tCVE-1|openssl|1.0|1.1|CRITICAL\nV\tmysql:5.7\tCVE-2|zlib|1.2||HIGH\n__END__\n"
	report, ok := parseContainers(sample)
	if !ok || !report.Docker || !report.Trivy || len(report.Containers) != 2 || len(report.Images) != 1 || report.Images[0].Fixable != 1 {
		t.Fatalf("containers = %+v", report)
	}
	keys := map[string]bool{}
	for _, finding := range report.Findings {
		keys[strings.SplitN(finding.Key, "|", 2)[0]] = true
	}
	for _, key := range []string{"ctr.api", "ctr.dockersock", "ctr.privileged", "ctr.hostnet", "ctr.hostpid", "ctr.dataport", "ctr.caps", "ctr.image"} {
		if !keys[key] {
			t.Fatalf("missing %s in %v", key, keys)
		}
	}
	if none, ok := parseContainers("NODOCKER\n__END__\n"); !ok || none.Docker {
		t.Fatal("no docker")
	}
}
