package deploy

import (
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func firstMatch(t *testing.T, text, pattern string) string {
	t.Helper()
	found := regexp.MustCompile(pattern).FindStringSubmatch(text)
	if found == nil {
		t.Fatalf("nothing matches %s", pattern)
	}
	return found[1]
}

// A newer Go in go.mod without a new pin would stop every build on a server.
func TestServerBuildPinsTheGoVersionOfGoMod(t *testing.T) {
	want := firstMatch(t, readRepoFile(t, "go.mod"), `(?m)^go ([0-9.]+)\r?$`)
	if got := firstMatch(t, readRepoFile(t, "deploy/build-on-server.sh"), `GO_VERSION" = ([0-9.]+) \]`); got != want {
		t.Fatalf("deploy/build-on-server.sh pins Go %s but go.mod asks for %s: update the version and GO_SHA256", got, want)
	}
}

// What a server builds must be what a release contains.
func TestServerBuildMatchesTheReleaseBuild(t *testing.T) {
	release, server := readRepoFile(t, "deploy/build-release.sh"), readRepoFile(t, "deploy/build-on-server.sh")
	names := func(text, pattern string) string {
		set := map[string]bool{}
		for _, found := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
			set[found[1]] = true
		}
		list := []string{}
		for name := range set {
			list = append(list, name)
		}
		sort.Strings(list)
		return strings.Join(list, " ")
	}
	built := names(release, `\$OUT_NATIVE/(server-panel[a-z0-9.-]*)"`)
	if got := names(server, `(?m)^build \w+ \w+ (server-panel[a-z0-9.-]*)`); got != built || built == "" {
		t.Fatalf("binaries differ:\nrelease: %s\nserver:  %s", built, got)
	}
	for _, pattern := range []string{`runtimecontract\.(\w+)=`, `componentidentity\.(\w+)=`, `"(\w+)":(?:"%s"|%s)`} {
		if a, b := names(release, pattern), names(server, pattern); a != b || a == "" {
			t.Fatalf("%s differs:\nrelease: %s\nserver:  %s", pattern, a, b)
		}
	}
	if a, b := firstMatch(t, release, `sha256sum (server-panel [^>]*) > SHA256SUMS`), firstMatch(t, server, `sha256sum (server-panel [^>]*) > SHA256SUMS`); a != b {
		t.Fatalf("SHA256SUMS differ: %q %q", a, b)
	}
}

// The compose file and setup.sh name the same images, each by a digest.
func TestDependencyImagesArePinned(t *testing.T) {
	setup := readRepoFile(t, "deploy/deps/setup.sh")
	for _, found := range regexp.MustCompile(`image: (\S+)`).FindAllStringSubmatch(readRepoFile(t, "deploy/deps/docker-compose.yml"), -1) {
		if !regexp.MustCompile(regexp.QuoteMeta(found[1]) + ` sha256:[0-9a-f]{64}"`).MatchString(setup) {
			t.Fatalf("%s has no digest in deploy/deps/setup.sh", found[1])
		}
	}
}

func TestLinuxScriptsHaveLFLineEnds(t *testing.T) {
	for _, name := range []string{"install.sh", "deploy/build-on-server.sh", "deploy/SOURCE", "deploy/install.sh", "deploy/uninstall.sh", "deploy/deps/setup.sh"} {
		if strings.Contains(readRepoFile(t, name), "\r") {
			t.Fatalf("%s has CRLF line ends", name)
		}
	}
	if got := readRepoFile(t, "deploy/SOURCE"); got != "commit=$Format:%H$\n" {
		t.Fatalf("deploy/SOURCE is %q; git archive fills it in, it must stay a placeholder", got)
	}
}

// The password must never be an argument or a line in the log.
func TestInstallerKeepsThePasswordOffTheCommandLine(t *testing.T) {
	text := readRepoFile(t, "install.sh")
	if regexp.MustCompile(`--admin-password[ )]`).MatchString(text) {
		t.Fatal("the password must not be an option")
	}
	if strings.Contains(text, "export PASSWORD") {
		t.Fatal("the password must not reach every child process")
	}
}

// Runs the installer's own checks with a Bash, where there is one.
func TestInstallerChecksWhatIsTyped(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("runs the script with the system's Bash")
	}
	text := readRepoFile(t, "install.sh")
	functions := text[strings.Index(text, "check_dir() {"):strings.Index(text, "ask() { #")]
	prelude := "LANGUAGE=en\nBASE=/opt/sp-test-none\nROOT=/root/server-panel-test\nCONF=/nonexistent\nSYSTEMD=249\nADMIN=boss\n" +
		"m() { printf '%s' \"$2\"; }\nport_busy() { [ \"$1\" = 8080 ]; }\nconf() { :; }\nexisting_parent() { echo /; }\n"
	cases := []struct {
		check, value string
		ok           bool
	}{
		{"check_dir", "/opt/sp-test-none", true}, {"check_dir", "/data-sp-test/panel", true}, {"check_dir", "relative", false},
		{"check_dir", "/", false}, {"check_dir", "/etc/panel", false}, {"check_dir", "/usr", false}, {"check_dir", "/home", false},
		{"check_dir", "/var/lib", false}, {"check_dir", "/data/../etc", false}, {"check_dir", "/data/a b", false},
		{"check_dir", "/data/$(id)", false}, {"check_dir", "/data/", false}, {"check_dir", "/root/server-panel-test", false}, {"check_dir", "/root", false},
		{"check_port", "8443", true}, {"check_port", "443", true}, {"check_port", "08443", true}, {"check_port", "0", false}, {"check_port", "65536", false},
		{"check_port", "22", false}, {"check_port", "8080", false}, {"check_port", "abc", false}, {"check_port", "", false}, {"check_port", "99999999999", false},
		{"check_admin", "boss", true}, {"check_admin", "a.b-c_1", true}, {"check_admin", "root", false}, {"check_admin", "ROOT", false},
		{"check_admin", "ab", false}, {"check_admin", "1abc", false}, {"check_admin", "a b", false}, {"check_admin", "x'; id", false},
		{"check_password", "abcdef1234", true}, {"check_password", `a1 "$quoted\`, true}, {"check_password", "short1", false}, {"check_password", "abcdefghij", false},
		{"check_password", "1234567890", false}, {"check_password", "xxBOSS12345", false}, {"check_password", "abc\tdef1234", false},
	}
	for _, c := range cases {
		command := exec.Command("bash", "-c", prelude+functions+"\n\"$1\" \"$2\"", "bash", c.check, c.value)
		out, err := command.CombinedOutput()
		if err != nil && len(out) == 0 && !c.ok {
			t.Fatalf("%s %q failed without a reason: %v", c.check, c.value, err)
		}
		if (len(out) == 0) != c.ok {
			t.Fatalf("%s %q: %q", c.check, c.value, out)
		}
	}
}
