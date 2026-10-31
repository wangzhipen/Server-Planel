package backupcenter

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func writeTestArchive(t *testing.T, files map[string]string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "site.tar.gz")
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	zipped := gzip.NewWriter(file)
	writer := tar.NewWriter(zipped)
	if err = writer.WriteHeader(&tar.Header{Name: "site/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err = writer.WriteHeader(&tar.Header{Name: "site/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err = writer.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err = errors.Join(writer.Close(), zipped.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestInspectArchiveReadsWholeStream(t *testing.T) {
	archive := writeTestArchive(t, map[string]string{"index.html": "hello", "css/app.css": "body{}"})
	summary, err := inspectArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	if summary.entries != 3 || summary.files != 2 || summary.bytes != 11 || summary.topLevel != "site" || len(summary.samples) != 2 {
		t.Fatalf("summary = %#v", summary)
	}
	raw, _ := os.ReadFile(archive)
	truncated := filepath.Join(t.TempDir(), "broken.tar.gz")
	_ = os.WriteFile(truncated, raw[:len(raw)/2], 0o600)
	if _, err = inspectArchive(truncated); err == nil {
		t.Fatal("a truncated archive must fail verification")
	}
}

func TestPatternsAndScripts(t *testing.T) {
	if _, err := validPatterns([]string{"../etc"}, true); err == nil {
		t.Fatal("includes must stay inside the directory")
	}
	includes, err := validPatterns([]string{"public/", " uploads "}, true)
	if err != nil || strings.Join(includes, ",") != "public,uploads" {
		t.Fatalf("includes=%v err=%v", includes, err)
	}
	if _, err = validPatterns([]string{"a\nb"}, false); err == nil {
		t.Fatal("newlines are rejected")
	}
	script := tarCreateScript("/var/www/site", includes, []string{"*.log", "it's"}, "-")
	for _, want := range []string{"cd -- '/var/www'", "--exclude='*.log'", `--exclude='it'\''s'`, "'site/public' 'site/uploads'", `[ "$rc" -eq 1 ] && rc=0`} {
		if !strings.Contains(script, want) {
			t.Fatalf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestAgentPathsRejectPseudoAndPanelTrees(t *testing.T) {
	executor := &RemoteFilesExecutor{}
	for _, value := range []string{"/", "/proc/1", "/sys", "/etc/server-panel-agent-v8/config.json", agentStagingDir + "/x"} {
		if _, err := executor.checkPath("h", "agent", value); err == nil {
			t.Fatalf("%s must be rejected", value)
		}
	}
	if got, err := executor.checkPath("h", "agent", "/var/www//site/"); err != nil || got != "/var/www/site" {
		t.Fatalf("got %q err %v", got, err)
	}
}

func TestRemoteFilesInPlace(t *testing.T) {
	source := Source{Kind: SourceFiles, HostID: "h", Path: "/var/www/site"}
	if !remoteFilesInPlace(source, "/var/www") || remoteFilesInPlace(source, "/srv/restore") || remoteFilesInPlace(Source{Kind: SourceFiles, Path: "/var/www/site"}, "/var/www") {
		t.Fatal("in-place detection is wrong")
	}
}

type fakeAgentFiles struct {
	downloaded, uploaded string
	archive              string
}

func (f *fakeAgentFiles) DownloadVerified(_ context.Context, _ hosts.User, _ string, remotePath, destination string) (int64, string, error) {
	f.downloaded = remotePath
	raw, err := os.ReadFile(f.archive)
	if err != nil {
		return 0, "", err
	}
	return int64(len(raw)), "", os.WriteFile(destination, raw, 0o600)
}

func (f *fakeAgentFiles) UploadFile(_ context.Context, _ hosts.User, _ string, remotePath, _ string) error {
	f.uploaded = remotePath
	return nil
}

func TestAgentBackupBuildsInStagingAndCleansUp(t *testing.T) {
	host := hosts.Host{ID: "agent-host", ConnectionMode: "agent", Enabled: true}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	files := &fakeAgentFiles{archive: writeTestArchive(t, map[string]string{"a.txt": "abc"})}
	var commands []string
	executor := &RemoteFilesExecutor{Hosts: access, AgentFiles: files, JobPoll: time.Millisecond, Shell: fakeAgentJob(func(command string) (string, int) {
		commands = append(commands, command)
		return "", 0
	})}
	destination := filepath.Join(t.TempDir(), "out.tar.gz")
	result, err := executor.Backup(context.Background(), hosts.User{ID: "admin", Role: "admin"}, Source{Kind: SourceFiles, HostID: host.ID, Path: "/var/www/site", Excludes: []string{"cache"}}, destination)
	if err != nil {
		t.Fatal(err)
	}
	if result.Metadata["transport"] != "agent" || result.Metadata["files"] != "1" || result.Metadata["excludes"] != "cache" || result.Checksum == "" {
		t.Fatalf("result = %#v", result)
	}
	if !strings.HasPrefix(files.downloaded, agentStagingDir+"/.backup-") || len(commands) != 2 || !strings.Contains(commands[0], "--exclude='cache'") || !strings.Contains(commands[1], "rm -f -- '"+files.downloaded+"'") {
		t.Fatalf("downloaded=%q commands=%q", files.downloaded, commands)
	}

	// A non-zero tar exit is reported with the host's message.
	executor.Shell = fakeAgentJob(func(command string) (string, int) {
		if strings.Contains(command, "tar ") {
			return "tar: site/secret: Cannot open: Permission denied", 2
		}
		return "", 0
	})
	if _, err = executor.Backup(context.Background(), hosts.User{ID: "admin", Role: "admin"}, Source{Kind: SourceFiles, HostID: host.ID, Path: "/var/www/site"}, destination); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("err = %v", err)
	}
}

// fakeAgentJob answers an agentJob's start and poll commands; run sees the job's
// script and every other command once.
func fakeAgentJob(run func(command string) (string, int)) HostShell {
	output, code := "", 0
	return func(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (string, int, error) {
		if match := regexp.MustCompile(`printf %s (\S+) \| base64 -d`).FindStringSubmatch(command); match != nil {
			script, _ := base64.StdEncoding.DecodeString(match[1])
			output, code = run(string(script))
			return "__STARTED__\n", 0, nil
		}
		if strings.Contains(command, ".rc ]") {
			return fmt.Sprintf("__DONE__ %d\n%s\n", code, output), 0, nil
		}
		if strings.Contains(command, ".job-") {
			return "", 0, nil
		}
		output, code := run(command)
		return output, code, nil
	}
}
