//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrashIsReportedOnceAndOnlyWhenNew(t *testing.T) {
	dir := t.TempDir()
	log, seen := filepath.Join(dir, "crash.log"), filepath.Join(dir, "crash.seen")
	if finding := checkLastCrash(log, seen); !finding.OK {
		t.Fatalf("no log: %+v", finding)
	}
	trace := "goroutine 1 [running]:\npanic: runtime error: invalid memory address or nil pointer dereference\n[signal 0xc0000005]\n"
	if err := os.WriteFile(log, []byte(trace), 0o600); err != nil {
		t.Fatal(err)
	}
	finding := checkLastCrash(log, seen)
	if finding.OK || !strings.Contains(finding.EN, "panic: runtime error") || !strings.Contains(finding.ZH, "崩溃") {
		t.Fatalf("new crash: %+v", finding)
	}
	if finding := checkLastCrash(log, seen); !finding.OK {
		t.Fatalf("the same crash came back: %+v", finding)
	}
	// A log that was moved aside and started again is read from its start.
	if err := os.WriteFile(log, []byte("fatal error: concurrent map writes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if finding := checkLastCrash(log, seen); finding.OK || !strings.Contains(finding.EN, "concurrent map writes") {
		t.Fatalf("after rotation: %+v", finding)
	}
	// Lines that are not a crash say nothing.
	if err := os.WriteFile(log, []byte("fatal error: concurrent map writes\nsome other line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if finding := checkLastCrash(log, seen); !finding.OK {
		t.Fatalf("no crash in the new lines: %+v", finding)
	}
}

func TestWritableAndLoopbackOnAHealthyMachine(t *testing.T) {
	if finding := checkWritable("data", filepath.Join(t.TempDir(), "new")); !finding.OK {
		t.Fatalf("writable: %+v", finding)
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if finding := checkWritable("data", filepath.Join(blocked, "below")); finding.OK || !strings.Contains(finding.EN, "cannot be created") {
		t.Fatalf("a folder under a file: %+v", finding)
	}
	if finding := checkLoopback(); !finding.OK {
		t.Fatalf("loopback: %+v", finding)
	}
}

func TestDiskAndReport(t *testing.T) {
	if finding := diskFinding(100 << 20); finding.OK || !strings.Contains(finding.ZH, "100 MB") {
		t.Fatalf("low disk: %+v", finding)
	}
	if finding := diskFinding(10 << 30); !finding.OK {
		t.Fatalf("enough disk: %+v", finding)
	}
	findings := []startupFinding{{Name: "a", OK: true, ZH: "好", EN: "fine"}, {Name: "b", ZH: "坏", EN: "broken"}}
	report := selfCheckReport("zh-CN", findings)
	if !strings.HasPrefix(report, "自检发现以下问题：\n✗ 坏") || !strings.Contains(report, "✓ 好") {
		t.Fatalf("report: %q", report)
	}
	if !startupProblems(findings) || startupProblems(findings[:1]) {
		t.Fatal("startupProblems")
	}
	if report := selfCheckReport("en", findings[:1]); !strings.HasPrefix(report, "The self-check found no problem.") {
		t.Fatalf("report: %q", report)
	}
	if summary := selfCheckSummary(findings); !strings.Contains(summary, "FAIL b") || !strings.Contains(summary, "ok   a") {
		t.Fatalf("summary: %q", summary)
	}
}
