package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	body := strings.Replace(webshellJobBody(), "for d in /var/www ", "for d in "+shellQuote(root)+" ", 1)
	cmd := exec.Command("sh", "-c", body)
	if shell, err := exec.LookPath("sh"); err == nil {
		// On Windows, Git Bash's own find and sort must win over System32's.
		cmd.Args[len(cmd.Args)-1] = testShellPath(t, filepath.Dir(shell)) + body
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

// Prefix PATH inside sh: a Windows ';' PATH inserted into Git Bash does not
// reliably resolve fake executables or GNU find ahead of System32/find.exe.
func testShellPath(t *testing.T, paths ...string) string {
	t.Helper()
	converted := []string{}
	for _, path := range paths {
		if runtime.GOOS == "windows" {
			value, err := exec.Command("cygpath", "-u", path).Output()
			if err != nil {
				t.Fatal(err)
			}
			path = strings.TrimSpace(string(value))
		}
		converted = append(converted, path)
	}
	return "export PATH=" + shellQuote(strings.Join(converted, ":")) + ":\"$PATH\"\n"
}

// Exercise signatures through stdin as well: endpoint protection can remove
// PHP/JSP fixture files before the integration scan reads them.
func TestWebshellSignaturesOnStdin(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	samples := map[string]string{
		"request-eval": "<?php eval($_POST['x']); ?>",
		"request-exec": "<?php system($_GET['x']); ?>",
		"request-call": "<?php $_GET['fn']($_GET['arg']); ?>",
		"encoded-eval": "<?php eval(base64_decode('sample')); ?>",
		"preg-e":       "preg_replace('/x/e', 'x', 'x');",
		"known-shell":  "WSO 1",
		"jsp-exec":     `Runtime.getRuntime().exec(request.getParameter("x"))`,
		"jsp-loader":   "defineClass(Base64.decode(x))",
		"asp-eval":     "eval(request(1))",
	}
	for _, rule := range webshellRules {
		t.Run(rule.ID, func(t *testing.T) {
			cmd := exec.Command(sh, "-c", testShellPath(t, filepath.Dir(sh))+"grep -E -- "+shellQuote(rule.Pattern))
			cmd.Stdin = strings.NewReader(samples[rule.ID] + "\n")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("signature missed: %v %s", err, output)
			}
		})
	}
}

func TestWebshellSpacesAndPartialCoverage(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	site := filepath.Join(t.TempDir(), "site with spaces", "uploads")
	if err := os.MkdirAll(site, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "hello world.php"), []byte("<?php echo 'hello'; ?>"), 0644); err != nil {
		t.Fatal(err)
	}
	root := filepath.ToSlash(filepath.Dir(site))
	if runtime.GOOS == "windows" {
		value, err := exec.Command("cygpath", "-u", filepath.Dir(site)).Output()
		if err != nil {
			t.Fatal(err)
		}
		root = strings.TrimSpace(string(value))
	}
	body := webshellJobBody()
	// Deterministically replace discovery, leaving real bounded enumeration and matching.
	begin := strings.Index(body, "{\n  nginx")
	end := strings.Index(body[begin:], " > \"$R.roots\"") + begin + len(" > \"$R.roots\"")
	body = body[:begin] + "printf '%s\\n' " + shellQuote(root) + " > \"$R.roots\"" + body[end:]
	output, err := exec.Command(sh, "-c", testShellPath(t, filepath.Dir(sh))+body).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, output)
	}
	report, ok := parseWebshell(string(output))
	if !ok || report.Incomplete || len(report.Roots) != 1 || report.Roots[0] != root || len(report.Findings) != 1 || !strings.HasSuffix(report.Findings[0].Path, "hello world.php") {
		t.Fatalf("%+v\n%s", report, output)
	}
	for _, sample := range []string{"ROOT\t/site\nFILES\t3\nCOVERAGE\t1\t0\t0\t0\n__END__", "ROOT\t/site\nFILES\t3\nCOVERAGE\t0\t1\t0\t0\n__END__", "FILES\t0\nCOVERAGE\t0\t0\t0\t0\n__END__"} {
		if got, ok := parseWebshell(sample); !ok || !got.Incomplete {
			t.Fatalf("partial scan accepted: %+v", got)
		}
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
