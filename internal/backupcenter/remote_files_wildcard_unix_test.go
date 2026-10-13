//go:build linux

package backupcenter

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestWildcardIncludesSelectMatchingFilesAtAnyDepth(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "site")
	for name, body := range map[string]string{
		"nginx.conf":        "a",
		"conf.d/app.conf":   "b",
		"conf.d/readme.txt": "c",
		"logs/access.log":   "d",
		"keep/notes.md":     "e",
		"skip/cache.conf":   "f",
	} {
		file := filepath.Join(site, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(root, "out.tar.gz")
	script := tarCreateScript(site, []string{"*.conf", "keep"}, []string{"site/skip"}, archive)
	if output, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("archive failed: %v\n%s", err, output)
	}
	listing, err := exec.Command("tar", "-tzf", archive).Output()
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
		if !strings.HasSuffix(line, "/") {
			files = append(files, line)
		}
	}
	sort.Strings(files)
	want := []string{"site/conf.d/app.conf", "site/keep/notes.md", "site/nginx.conf"}
	if strings.Join(files, ",") != strings.Join(want, ",") {
		t.Fatalf("archived %v, want %v", files, want)
	}
}

func TestWildcardIncludesWithoutMatchesFail(t *testing.T) {
	site := filepath.Join(t.TempDir(), "site")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := tarCreateScript(site, []string{"*.sql"}, nil, filepath.Join(t.TempDir(), "out.tar.gz"))
	output, err := exec.Command("/bin/sh", "-c", script).CombinedOutput()
	if err == nil || !strings.Contains(string(output), "no files matched") {
		t.Fatalf("expected a no-match failure, got err=%v output=%s", err, output)
	}
}
