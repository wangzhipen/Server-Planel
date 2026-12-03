package urlfetch

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	for _, bad := range [][3]string{{"ftp://x/a", "/tmp", ""}, {"https://", "/tmp", ""}, {"https://x/a b", "/tmp", ""}, {"https://x/a", "tmp", ""}, {"https://x/a", "/tmp/../etc", ""}, {"https://x/a", "/tmp", "a/b"}, {"https://x/a", "/tmp", ".."}} {
		if _, err := Check(bad[0], bad[1], bad[2]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%v accepted", bad)
		}
	}
	for url, want := range map[string]string{"https://x.com/dl/app%20v1.tar.gz?x=1": "app v1.tar.gz", "https://x.com/": "download", "http://x.com": "download"} {
		if name, err := Check(url, "/srv", ""); err != nil || name != want {
			t.Fatalf("%s: %q %v", url, name, err)
		}
	}
	if name, _ := Check("https://x.com/a", "/srv", " given.bin "); name != "given.bin" {
		t.Fatal(name)
	}
}

func TestParseStatus(t *testing.T) {
	if s := ParseStatus("__TOTAL__ 100\n__DONE__ 40\n"); s.State != "running" || s.Bytes != 40 || s.Total != 100 {
		t.Fatal(s)
	}
	if s := ParseStatus("__TOTAL__ 0\n__DONE__ 100\n__EXIT__ 0\n"); s.State != "done" {
		t.Fatal(s)
	}
	if s := ParseStatus("__TOTAL__ 0\ncurl: (22) The requested URL returned error: 404\n__EXIT__ 22\n"); s.State != "failed" || !strings.Contains(s.Detail, "404") {
		t.Fatal(s)
	}
	if s := ParseStatus("__GONE__"); s.State != "failed" {
		t.Fatal(s)
	}
}

func TestScriptsRun(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	for _, script := range []string{StartScript("0123456789abcdef", "https://x/it's", "/srv/a b", "it's.bin"), StatusScript("0123456789abcdef")} {
		if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, output)
		}
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	if output, err := exec.Command(sh, "-c", "mkdir -p /var/tmp && : > /var/tmp/sp-fetch-probe && rm -f /var/tmp/sp-fetch-probe").CombinedOutput(); err != nil {
		t.Skipf("no /var/tmp: %s", output)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer server.Close()
	dir := t.TempDir()
	shellDir := filepath.ToSlash(dir)
	if len(shellDir) > 1 && shellDir[1] == ':' {
		shellDir = "/" + strings.ToLower(shellDir[:1]) + shellDir[2:]
	}
	run := func(script string) string {
		output, err := exec.Command(sh, "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, output)
		}
		return string(output)
	}
	wait := func(id string) Status {
		for range 100 {
			if status := ParseStatus(run(StatusScript(id))); status.State != "running" {
				return status
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the download did not end")
		return Status{}
	}
	if output := run(StartScript("00000000000000a1", server.URL+"/file", shellDir, "got.bin")); !strings.Contains(output, "__STARTED__") {
		t.Fatal(output)
	}
	if status := wait("00000000000000a1"); status.State != "done" || status.Bytes != 5000 {
		t.Fatal(status)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "got.bin")); err != nil || len(data) != 5000 {
		t.Fatal(err, len(data))
	}
	if output := run(StartScript("00000000000000a2", server.URL+"/file", shellDir, "got.bin")); !strings.Contains(output, "__FAILED__") {
		t.Fatal("an existing file is not replaced:", output)
	}
	run(StartScript("00000000000000a3", server.URL+"/missing", shellDir, "missing.bin"))
	if status := wait("00000000000000a3"); status.State != "failed" {
		t.Fatal(status)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.bin.part")); !os.IsNotExist(err) {
		t.Fatal("the partial file is removed")
	}
}
