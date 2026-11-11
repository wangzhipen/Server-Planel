package diagnostics

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactRemovesSecretsAndOptionallyAddresses(t *testing.T) {
	input := strings.Join([]string{
		`login password=hunter2 user=root`,
		`{"apiKey": "sk-live-123456", "token":"abc.def", "name": "web01"}`,
		`Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N`,
		`dial https://admin:s3cret@db.example.com/x`,
		"-----BEGIN OPENSSH PRIVATE KEY-----\nAAAAB3NzaC1yc2E\n-----END OPENSSH PRIVATE KEY-----",
		`agent 113.44.208.126 talked to 10.0.0.5 and 127.0.0.1 and 172.20.1.1 mail ops@example.com`,
		`S3 secret_key: AKIAxyz, passphrase='p a'`,
	}, "\n")
	out := Redact(input, false)
	for _, secret := range []string{"hunter2", "sk-live-123456", "abc.def", "eyJhbGci", "s3cret", "AAAAB3NzaC1yc2E", "AKIAxyz"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q survived redaction:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "web01") || !strings.Contains(out, "113.44.208.126") || !strings.Contains(out, "user=root") {
		t.Fatalf("redaction removed ordinary text:\n%s", out)
	}
	masked := Redact(input, true)
	if strings.Contains(masked, "113.44.208.126") || !strings.Contains(masked, "113.44.x.x") {
		t.Fatalf("public address not masked:\n%s", masked)
	}
	for _, kept := range []string{"10.0.0.5", "127.0.0.1", "172.20.1.1", "***@example.com"} {
		if !strings.Contains(masked, kept) {
			t.Fatalf("%q missing after masking:\n%s", kept, masked)
		}
	}
}

func TestSelfCheckReportsEachProblem(t *testing.T) {
	dir := t.TempDir()
	meminfo := filepath.Join(dir, "meminfo")
	_ = os.WriteFile(meminfo, []byte("MemTotal:        2000000 kB\nMemFree:          100000 kB\nMemAvailable:     200000 kB\nSwapTotal: 1000 kB\nSwapFree: 500 kB\n"), 0o600)
	now := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	check := SelfCheck{
		Prometheus: func(context.Context) PrometheusState {
			return PrometheusState{Configured: true, Healthy: true, Targets: 3, HealthyTargets: 2}
		},
		Disks: []Disk{{Label: "data", Path: dir}},
		Agents: func(context.Context) ([]AgentState, error) {
			return []AgentState{{Name: "web01", Online: true}, {Name: "web03", Online: false, LastSeen: now.Add(-time.Hour)}}, nil
		},
		Certificate: func() (time.Time, bool) { return now.Add(5 * 24 * time.Hour), false },
		Version:     "r342",
		Started:     now.Add(-time.Minute),
		MemInfo:     meminfo,
		Now:         func() time.Time { return now },
	}
	report := check.Run(context.Background())
	byName := map[string]Check{}
	for _, item := range report.Checks {
		byName[item.Name] = item
	}
	if byName["database"].Status != Failed {
		t.Fatalf("missing database not failed: %#v", byName["database"])
	}
	if byName["prometheus"].Status != Warning || !strings.Contains(byName["prometheus"].Detail, "2 of 3") {
		t.Fatalf("prometheus = %#v", byName["prometheus"])
	}
	if byName["memory"].Status != Warning || !strings.Contains(byName["memory"].Detail, "10%") {
		t.Fatalf("memory = %#v", byName["memory"])
	}
	if byName["agents"].Status != Warning || !strings.Contains(byName["agents"].Detail, "web03") {
		t.Fatalf("agents = %#v", byName["agents"])
	}
	if byName["certificate"].Status != Warning || !strings.Contains(byName["certificate"].Detail, "5 more days") {
		t.Fatalf("certificate = %#v", byName["certificate"])
	}
	if _, ok := byName["disk:data"]; !ok {
		t.Fatalf("disk check missing: %#v", report.Checks)
	}
	if report.Overall != Failed || report.UptimeSec != 60 || report.Version != "r342" {
		t.Fatalf("report = %#v", report)
	}

	check.Agents = func(context.Context) ([]AgentState, error) { return nil, errors.New("boom") }
	check.Certificate = nil
	report = check.Run(context.Background())
	for _, item := range report.Checks {
		if item.Name == "certificate" {
			t.Fatal("certificate checked without a certificate")
		}
		if item.Name == "agents" && item.Status != Warning {
			t.Fatalf("agent listing error = %#v", item)
		}
	}
}

func TestBundleIsRedactedZip(t *testing.T) {
	var out bytes.Buffer
	err := WriteBundle(&out, BundleInput{
		Report:        SelfReport{Version: "r342", Overall: Healthy, Checks: []Check{{Name: "database", Status: Healthy}}},
		Logs:          []string{"2026-11-09 error dial 8.130.42.52:22 password=topsecret"},
		Sections:      map[string]any{"hosts": []map[string]string{{"name": "web01", "address": "8.130.42.52", "token": "abcdefgh"}}},
		MaskAddresses: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range reader.File {
		handle, _ := file.Open()
		data, _ := io.ReadAll(handle)
		_ = handle.Close()
		files[file.Name] = string(data)
	}
	for _, name := range []string{"README.txt", "self-check.json", "panel-log.txt", "hosts.json"} {
		if _, ok := files[name]; !ok {
			t.Fatalf("%s missing: %v", name, files)
		}
	}
	all := strings.Join([]string{files["panel-log.txt"], files["hosts.json"]}, "\n")
	if strings.Contains(all, "topsecret") || strings.Contains(all, "abcdefgh") || strings.Contains(all, "8.130.42.52") {
		t.Fatalf("bundle not redacted:\n%s", all)
	}
	if !strings.Contains(files["hosts.json"], "web01") || !strings.Contains(files["hosts.json"], "8.130.x.x") {
		t.Fatalf("hosts.json = %s", files["hosts.json"])
	}
}

func TestTheProcessCheckNoticesALeak(t *testing.T) {
	for _, item := range []struct {
		goroutines int
		sys        uint64
		want       Status
	}{
		{300, 200 << 20, Healthy},
		{6000, 200 << 20, Warning},
		{300, 1500 << 20, Warning},
		{25000, 200 << 20, Failed},
		{300, 4 << 30, Failed},
	} {
		if got := processCheck(item.goroutines, item.sys); got.Status != item.want || (item.want != Healthy && got.Suggestion == "") {
			t.Fatalf("%d goroutines, %d bytes: %+v", item.goroutines, item.sys, got)
		}
	}
}

func TestAHostBelowTheMinimumIsWarnedAbout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meminfo")
	write := func(total, available int) {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\n", total, available)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(2*1024*1024, 1024*1024) // 2 GB, half free
	if got := checkMemory(path); got.Status != Warning || !strings.Contains(got.Suggestion, "4 GB") {
		t.Fatalf("2 GB host: %+v", got)
	}
	write(8*1024*1024, 4*1024*1024)
	if got := checkMemory(path); got.Status != Healthy {
		t.Fatalf("8 GB host: %+v", got)
	}
	// Running out of memory still outranks the minimum.
	write(2*1024*1024, 50*1024)
	if got := checkMemory(path); got.Status != Failed {
		t.Fatalf("2 GB host nearly out: %+v", got)
	}
}
