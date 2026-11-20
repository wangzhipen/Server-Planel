package recovery

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Under set -e the manifest must still be written when the last listed path
// does not exist (inspection RP-01: deleting a site without a certificate
// could never keep a recovery point).
func TestManifestScriptSurvivesMissingLastPath(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "site.conf"), []byte("server {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "set -e; " + manifestScript(filepath.ToSlash(dir), []string{"site.conf", "ssl-missing"})
	output, err := exec.Command(shell, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("manifest script failed: %v\n%s", err, output)
	}
	manifest, ok := parseManifest(string(output))
	if !ok || manifest.Files != 1 || manifest.Bytes != int64(len("server {}\n")) {
		t.Fatalf("manifest = %+v, %v from %q", manifest, ok, strings.TrimSpace(string(output)))
	}
}
