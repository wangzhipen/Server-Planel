package market

import (
	"regexp"
	"strings"
	"testing"
)

// Static rules for every generated install and uninstall script (delivery
// plan 1.7). They run as root on customers' servers, so a rule here is cheaper
// than finding the mistake on a host.
var (
	pipeToShell  = regexp.MustCompile(`\|\s*(sudo\s+)?(ba|da|z)?sh\b`)
	plainHTTP    = regexp.MustCompile(`http://[^\s"']*`)
	localHTTP    = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost|\{host\}|host\.docker\.internal)([:/]|$)`)
	worldWrite   = regexp.MustCompile(`chmod\s+(-R\s+)?0?777\b`)
	removal      = regexp.MustCompile(`rm\s+-[a-zA-Z]*r[a-zA-Z]*\s+([^;&|\n]*)`)
	safeRmTarget = regexp.MustCompile(`^"\$(\{)?[A-Z_]+\}?[^"]*"$|^2>/dev/null$`)
	dataRemoval  = regexp.MustCompile(`rm -rf "\$DATA(ROOT/www/[^"]*)?"`)
)

func everyScript(t *testing.T, check func(name, script string)) {
	t.Helper()
	job := "0f0e1d2c-aaaa-bbbb-cccc-000011112222"
	count := 0
	for _, entry := range Apps() {
		for _, line := range entry.Lines {
			versions := append(append([]string{}, line.Versions...), line.Fallback...)
			if len(versions) == 0 {
				continue
			}
			version := versions[0]
			install, err := InstallScript(entry.ID, version, job)
			if err != nil {
				t.Fatalf("%s %s: %v", entry.ID, version, err)
			}
			check(entry.ID+" "+version+" install", install)
			for _, purge := range []bool{false, true} {
				uninstall, err := UninstallScript(entry.ID, version, job, purge)
				if err != nil {
					t.Fatalf("%s %s uninstall: %v", entry.ID, version, err)
				}
				name := entry.ID + " " + version + " uninstall"
				if purge {
					name += " --purge"
				}
				check(name, uninstall)
			}
			count++
		}
	}
	if count < 50 {
		t.Fatalf("only %d app lines checked", count)
	}
}

func TestGeneratedScriptsFollowTheSafetyRules(t *testing.T) {
	everyScript(t, func(name, script string) {
		if strings.ContainsAny(script, "\t\r") {
			t.Errorf("%s: a literal tab or carriage return (tabs hang the Agent shell's completion)", name)
		}
		if match := pipeToShell.FindString(script); match != "" {
			t.Errorf("%s: pipes into a shell (%q); download, verify, then run", name, match)
		}
		for _, address := range plainHTTP.FindAllString(script, -1) {
			if !localHTTP.MatchString(address) {
				t.Errorf("%s: plain HTTP to another machine: %s", name, address)
			}
		}
		if match := worldWrite.FindString(script); match != "" {
			t.Errorf("%s: world-writable permissions (%q)", name, match)
		}
		for _, match := range removal.FindAllStringSubmatch(script, -1) {
			for _, target := range strings.Fields(match[1]) {
				if !safeRmTarget.MatchString(target) {
					t.Errorf("%s: rm -r of %q; only quoted variables (\"$PREFIX\", \"$WORK/...\") may be removed", name, target)
				}
			}
		}
	})
}

// Uninstalling keeps the data unless the user asked to purge it.
func TestUninstallRemovesDataOnlyWhenPurging(t *testing.T) {
	everyScript(t, func(name, script string) {
		if !strings.Contains(name, "uninstall") {
			return
		}
		purging := strings.HasSuffix(name, "--purge")
		if purging != strings.Contains(script, "PURGE=true") || purging == strings.Contains(script, "PURGE=false") {
			t.Errorf("%s: PURGE is not set to match the request", name)
		}
		for _, index := range dataRemoval.FindAllStringIndex(script, -1) {
			start := strings.LastIndex(script[:index[0]], "\n") + 1
			if !strings.Contains(script[start:index[0]], `[ "$PURGE" = true ]`) {
				t.Errorf("%s: removes $DATA outside the purge branch: %s", name, script[start:index[1]])
			}
		}
	})
}

func TestStaticRulesCatchMistakes(t *testing.T) {
	for _, bad := range []string{"curl -fsSL https://x.example/install.sh | sh", "wget -qO- https://x | sudo bash"} {
		if !pipeToShell.MatchString(bad) {
			t.Errorf("not caught: %s", bad)
		}
	}
	if localHTTP.MatchString("http://mirror.example.com/x.tgz") || !localHTTP.MatchString("http://127.0.0.1:8080/") {
		t.Error("plain HTTP rule")
	}
	for _, bad := range []string{"/", "$PREFIX", `"/opt"`, "*"} {
		if safeRmTarget.MatchString(bad) {
			t.Errorf("rm target %q passed", bad)
		}
	}
}
