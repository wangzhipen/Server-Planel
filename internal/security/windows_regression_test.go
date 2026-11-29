package security

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWindowsFindingsReachPostureAndRecover(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	s.Hosts = func(context.Context) []HostRef { return []HostRef{{ID: "h", OS: "windows", Enabled: true}} }
	facts := "os=Windows\nsmb1=1\nav.realtime=1\n"
	s.WindowsRunner = func(context.Context, string, string, time.Duration) (string, error) { return facts, nil }
	if _, err := s.CollectWindows(ctx, "h"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Postures(ctx)
	if err != nil || len(rows) != 1 || rows[0].Open == 0 || rows[0].State != StateRisk {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	facts = "os=Windows\nsmb1=0\nav.realtime=1\n"
	if _, err := s.CollectWindows(ctx, "h"); err != nil {
		t.Fatal(err)
	}
	events, _, err := s.List(ctx, Filter{Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Rule == "windows.smb1" {
			t.Fatal("fixed SMB1 event is still open")
		}
	}
}

func TestWindowsFixRequiresVerifiedResult(t *testing.T) {
	for _, mode := range []string{"unchanged", "recheck-failed", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := newTestService(t)
			checks := 0
			s.WindowsRunner = func(_ context.Context, _ string, script string, _ time.Duration) (string, error) {
				if script == windowsCheckScript {
					checks++
					if checks > 1 {
						if mode == "recheck-failed" {
							return "", errors.New("offline")
						}
						if mode == "unknown" {
							return "os=Windows\nav.realtime=1\n", nil
						}
					}
					return "os=Windows\nsmb1=1\nav.realtime=1\n", nil
				}
				return "ok", nil
			}
			if summary, err := s.FixWindows(context.Background(), "h", "smb1"); err == nil {
				t.Fatalf("unverified fix succeeded: %s", summary)
			}
		})
	}
}

func TestWindowsReportWriteFailureIsAnError(t *testing.T) {
	s, _ := newTestService(t)
	s.Store.DB.Close()
	s.WindowsRunner = func(context.Context, string, string, time.Duration) (string, error) {
		return "os=Windows\nav.realtime=1\n", nil
	}
	if _, err := s.CollectWindows(context.Background(), "h"); err == nil {
		t.Fatal("lost report was accepted")
	}
}

func TestWindowsRegisteredAVNameIsNotProtection(t *testing.T) {
	_, passed := evaluateWindows(map[string]string{"os": "Windows", "av.realtime": "0", "av.products": "Example AV"}, time.Now())
	if strings.Contains(strings.Join(passed, ";"), "Example AV") {
		t.Fatal("registration alone counted as protection")
	}
}

func TestWindowsUnknownProbeDoesNotClosePreviousRisk(t *testing.T) {
	s, _ := newTestService(t)
	facts := "os=Windows\nsmb1=1\nav.realtime=1\n"
	s.WindowsRunner = func(context.Context, string, string, time.Duration) (string, error) { return facts, nil }
	if _, err := s.CollectWindows(context.Background(), "h"); err != nil {
		t.Fatal(err)
	}
	facts = "os=Windows\nav.realtime=1\n"
	if _, err := s.CollectWindows(context.Background(), "h"); err != nil {
		t.Fatal(err)
	}
	events, _, err := s.List(context.Background(), Filter{Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Rule == "windows.smb1" {
			found = true
		}
	}
	if !found {
		t.Fatal("unavailable probe erased previous SMB1 risk")
	}
}

func TestWindowsVerifiedFixSucceedsAndResolvesEvent(t *testing.T) {
	s, _ := newTestService(t)
	fixed := false
	s.WindowsRunner = func(_ context.Context, _ string, script string, _ time.Duration) (string, error) {
		if script == windowsCheckScript {
			value := "1"
			if fixed {
				value = "0"
			}
			return "os=Windows\nsmb1=" + value + "\nav.realtime=1\n", nil
		}
		fixed = true
		return "ok", nil
	}
	summary, err := s.FixWindows(context.Background(), "h", "smb1")
	if err != nil || !strings.Contains(summary, "已验证修复 1 项") {
		t.Fatalf("%s %v", summary, err)
	}
	events, _, _ := s.List(context.Background(), Filter{Status: "open"})
	for _, e := range events {
		if e.Rule == "windows.smb1" {
			t.Fatal("fixed event stayed open")
		}
	}
}

func TestWindowsUpgradeProblemIsReported(t *testing.T) {
	s := &Service{AgentRelease: func() AgentRelease { return AgentRelease{WindowsSHA: "ab12"} }}
	for left, want := range map[string]string{
		"":                                     "",
		"__UPGRADE__running|AB12|":             "",
		"__UPGRADE__failed|FFFF|old job":       "",
		"__UPGRADE__failed|AB12|disk full":     "升级没有完成：disk full",
		"__UPGRADE__restored|AB12|it crashed ": "已自动恢复原来的版本：it crashed",
	} {
		s.WindowsRunner = func(context.Context, string, string, time.Duration) (string, error) { return left, nil }
		if got := s.windowsUpgradeProblem(context.Background(), "h1"); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q", left, got)
		}
	}
}
