package database

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestImportScriptIsValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	for _, engine := range []string{"mysql", "mariadb", "postgresql"} {
		for _, gz := range []bool{false, true} {
			script, err := ImportScript(engine, 3306, "root", "shop", ImportFile("0123456789abcdef", gz))
			if err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v: %s", engine, err, output)
			}
			if strings.Contains(script, "PWD=") || strings.Contains(script, "PASSWORD") {
				t.Fatal("no password belongs in the script")
			}
		}
	}
	if output, err := exec.Command(sh, "-n", "-c", ImportStatusScript("0123456789abcdef")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func TestImportInputsAreChecked(t *testing.T) {
	for _, file := range []string{"/etc/passwd", "/var/tmp/sp-import-../x.sql", "/var/tmp/sp-import-0123456789ABCDEF.sql", "/var/tmp/sp-import-0123456789abcdef.txt"} {
		if _, err := ImportScript("mysql", 3306, "root", "shop", file); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s accepted", file)
		}
	}
	if _, err := ImportScript("mysql", 3306, "root", "a;b", ImportFile("0123456789abcdef", false)); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad database accepted")
	}
}

func TestImportState(t *testing.T) {
	for output, want := range map[string]string{
		"pre-restore snapshot: /var/tmp/x\n": "running",
		"":                                   "running",
		"pre-restore snapshot: /var/tmp/x\n__EXIT__ 0\n":     "done",
		"ERROR 1064 (42000) at line 3: syntax\n__EXIT__ 1\n": "failed",
		"__GONE__\n": "failed",
	} {
		if state, _ := ImportState(output); state != want {
			t.Fatalf("%q: %s", output, state)
		}
	}
	if _, detail := ImportState("ERROR 1064 at line 3\n__EXIT__ 1"); detail != "ERROR 1064 at line 3" {
		t.Fatal(detail)
	}
}

func TestImportFailureNamesTheLine(t *testing.T) {
	state, detail := ImportState("pre-restore snapshot: /var/tmp/x\nERROR 1064 (42000) at line 42: You have an error\n__LINE__ 42\n__SQL__ INSERT INTO t VALUES (1,\n__EXIT__ 1\n")
	if state != "failed" || !strings.Contains(detail, "line 42") || !strings.Contains(detail, "INSERT INTO t VALUES (1,") || strings.Contains(detail, "__") {
		t.Fatalf("%s: %q", state, detail)
	}
}
