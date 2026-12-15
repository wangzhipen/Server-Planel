package fileshare

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewAndUse(t *testing.T) {
	now := time.Now()
	for _, bad := range []struct {
		path  string
		hours int
		code  string
	}{{"relative", 1, ""}, {"/a/../b", 1, ""}, {"/a", 0, ""}, {"/a", 24*30 + 1, ""}, {"/a", 1, "ab"}, {"/a", 1, "a b c d"}} {
		if _, err := New("h", bad.path, 1, bad.hours, 0, bad.code, "u", now); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	share, err := New("h", "/var/log/app.log", 10, 2, 1, "Ab12", "u", now)
	if err != nil || !ValidToken(share.Token) || share.Name != "app.log" || !share.HasCode {
		t.Fatal(share, err)
	}
	if !share.CodeMatches("ab12") || share.CodeMatches("wrong") || share.CodeMatches("") {
		t.Fatal("code check")
	}
	if share.Usable(now) != "" || share.Usable(now.Add(3*time.Hour)) != "expired" {
		t.Fatal("expiry")
	}
	share.Downloads = 1
	if share.Usable(now) != "used" {
		t.Fatal("download limit")
	}
	old, _ := New("h", "/a", 1, 1, 0, "", "u", now.Add(-48*time.Hour))
	if kept := Prune([]Share{share, old}, now); len(kept) != 1 || kept[0].Token != share.Token {
		t.Fatal(kept)
	}
}

func TestScriptsReadAFile(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "it's.bin")
	data := make([]byte, ChunkBytes+1000)
	for index := range data {
		data[index] = byte(index * 7)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	shellPath := filepath.ToSlash(file)
	if len(shellPath) > 1 && shellPath[1] == ':' {
		shellPath = "/" + strings.ToLower(shellPath[:1]) + shellPath[2:]
	}
	output, err := exec.Command(sh, "-c", StatScript(shellPath)).CombinedOutput()
	if size, parseErr := ParseStat(string(output)); err != nil || parseErr != nil || size != int64(len(data)) {
		t.Fatalf("%v %v %s", err, parseErr, output)
	}
	got := []byte{}
	for index := int64(0); index < 2; index++ {
		output, err := exec.Command(sh, "-c", ChunkScript(shellPath, index)).Output()
		if err != nil {
			t.Fatal(err)
		}
		chunk, err := ParseChunk(string(output))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, chunk...)
	}
	if string(got) != string(data) {
		t.Fatalf("read %d bytes, want %d", len(got), len(data))
	}
	if _, err := ParseStat("__NOFILE__"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestAddVisitKeepsTheLatest(t *testing.T) {
	var share Share
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for i := 0; i < MaxVisits+5; i++ {
		share.AddVisit("203.0.113.1", strings.Repeat("a", 300), "downloaded", start.Add(time.Duration(i)*time.Minute))
	}
	if len(share.Visits) != MaxVisits || share.Visits[0].At != start.Add(time.Duration(MaxVisits+4)*time.Minute).Format(time.RFC3339) || len(share.Visits[0].Agent) != 120 {
		t.Fatalf("%d visits, first %+v", len(share.Visits), share.Visits[0])
	}
}
