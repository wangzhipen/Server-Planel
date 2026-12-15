package aitools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The script lists a 12,000-file project well under the 256 KB a host
// command may answer, and skips node_modules.
func TestIDEFilesScriptListsABigProject(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" && os.Getenv("IDE_FILES_BASH") == "" {
		t.Skip("needs a POSIX shell (IDE_FILES_BASH=1 on Windows)")
	}
	root := t.TempDir()
	for i := 0; i < 12000; i++ {
		dir := filepath.Join(root, "src", fmt.Sprintf("module%03d", i/100), "internal")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("component_%05d.ts", i)), nil, 0o644)
	}
	os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(root, "node_modules", "x", "index.js"), nil, 0o644)
	script := "inside() { P=\"$1\"; }\n" + ideFilesScript(filepath.ToSlash(root))
	start := time.Now()
	out, err := exec.Command(bash, "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	files, truncated, err := parseIDEFiles(string(out))
	t.Logf("%d files in %v, %d bytes of answer", len(files), time.Since(start), len(out))
	if err != nil || truncated || len(files) != 12000 || len(out) > 256<<10 {
		t.Fatalf("files %d truncated %v err %v size %d", len(files), truncated, err, len(out))
	}
	for _, file := range files {
		if filepath.Base(filepath.Dir(file)) == "x" {
			t.Fatalf("node_modules listed: %s", file)
		}
	}
}

func TestParseIDEFilesPlainAndCapped(t *testing.T) {
	files, truncated, err := parseIDEFiles("PLAIN\n./a.go\nb/c.go\n\n")
	if err != nil || truncated || len(files) != 2 || files[0] != "a.go" {
		t.Fatalf("%v %v %v", files, truncated, err)
	}
}
