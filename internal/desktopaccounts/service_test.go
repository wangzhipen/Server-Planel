package desktopaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

func TestUnknownPlatformDoesNotRunLinuxScripts(t *testing.T) {
	for _, platform := range []string{"", "unknown", " UNKNOWN "} {
		s := &Service{Platform: func(context.Context, string) (string, error) { return platform, nil }, Runner: func(context.Context, string, string, time.Duration) (string, int, error) {
			t.Fatal("unknown OS executed a Linux script")
			return "", 0, nil
		}}
		if _, err := s.List(context.Background(), "host"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("platform %q: %v", platform, err)
		}
	}
}

func decodeRoot(t *testing.T, command string) string {
	start := strings.Index(command, "printf '%s' '") + len("printf '%s' '")
	end := strings.Index(command[start:], "'")
	data, err := base64.StdEncoding.DecodeString(command[start : start+end])
	if err != nil {
		t.Fatalf("not an asRoot script: %v", err)
	}
	return string(data)
}

func linuxService(t *testing.T, reply func(script string) string) (*Service, *[]string) {
	scripts := []string{}
	return &Service{
		Platform: func(context.Context, string) (string, error) { return "linux", nil },
		Runner: func(_ context.Context, _ string, command string, _ time.Duration) (string, int, error) {
			script := decodeRoot(t, command)
			scripts = append(scripts, script)
			return reply(script), 0, nil
		},
	}, &scripts
}

func TestLinuxAccountsAndTest(t *testing.T) {
	hash := HashPassword("Correct-Horse-9")
	s, scripts := linuxService(t, func(script string) string {
		switch {
		case strings.Contains(script, "getent passwd | awk"):
			return "user|alice|1|1\nuser|bob|0|0\nuser|Bad Name|1|0\n"
		case strings.Contains(script, "printf 'hash|%s"):
			return "hash|" + hash + "\n"
		}
		return "__OK__\n"
	})
	overview, err := s.List(context.Background(), "h")
	if err != nil || len(overview.Accounts) != 2 || !overview.Accounts[0].Managed || overview.Accounts[1].Enabled {
		t.Fatalf("%+v %v", overview, err)
	}
	result, err := s.Test(context.Background(), "h", "alice", "Correct-Horse-9")
	if err != nil || !result.Valid {
		t.Fatalf("valid password: %+v %v", result, err)
	}
	if result, _ := s.Test(context.Background(), "h", "alice", "wrong-password"); result.Valid {
		t.Fatal("wrong password accepted")
	}
	if err := s.Create(context.Background(), "h", "carol", "Another-Pass-1"); err != nil {
		t.Fatal(err)
	}
	create := (*scripts)[len(*scripts)-1]
	if strings.Contains(create, "Another-Pass-1") || !strings.Contains(create, "usermod -p '$6$") || !strings.Contains(create, "useradd -m -s /bin/bash -c '"+operations.DesktopAccountTag+"'") {
		t.Fatalf("only the hash may reach the host:\n%s", create)
	}
	for _, bad := range []string{"Root", "root", "a b", "-x", strings.Repeat("a", 40)} {
		if err := s.Create(context.Background(), "h", bad, "Another-Pass-1"); !errors.Is(err, ErrInvalid) {
			t.Errorf("name %q accepted", bad)
		}
	}
	if err := s.Create(context.Background(), "h", "dave", "short"); !errors.Is(err, ErrInvalid) {
		t.Error("short password accepted")
	}
	// Every script must parse.
	if shell, err := exec.LookPath("sh"); err == nil {
		_ = s.SetPassword(context.Background(), "h", "carol", "Another-Pass-2")
		_ = s.Delete(context.Background(), "h", "carol")
		for i, script := range *scripts {
			file := filepath.Join(t.TempDir(), "s.sh")
			_ = os.WriteFile(file, []byte(script), 0o600)
			if out, err := exec.Command(shell, "-n", file).CombinedOutput(); err != nil {
				t.Errorf("script %d does not parse: %v %s\n%s", i, err, out, script)
			}
		}
	}
	failed, _ := linuxService(t, func(string) string { return "__FAILED__ not managed\n" })
	if err := failed.Delete(context.Background(), "h", "bob"); err == nil || !strings.Contains(err.Error(), "不是面板创建") {
		t.Fatalf("unmanaged accounts are refused: %v", err)
	}
}

func TestWindowsAccounts(t *testing.T) {
	var last protocol.OperationRequest
	s := &Service{
		Platform: func(context.Context, string) (string, error) { return "windows", nil },
		Windows: func(_ context.Context, _ string, request protocol.OperationRequest) (string, error) {
			last = request
			switch request.Action {
			case "accounts":
				return "host|Microsoft Windows 11 Home|1\nuser|Administrator|False|False|False\nuser|ops|True|True|True\n", nil
			case "account_test":
				return "__VALID__\n__RDPGROUP__\n", nil
			}
			return "__OK__", nil
		},
	}
	overview, err := s.List(context.Background(), "h")
	if err != nil || overview.Edition != "Microsoft Windows 11 Home" || !overview.RDPOff || len(overview.Accounts) != 1 || !overview.Accounts[0].RemoteGroup {
		t.Fatalf("%+v %v", overview, err)
	}
	if err := s.Create(context.Background(), "h", "ops2", "alllowercase1"); !errors.Is(err, ErrInvalid) {
		t.Fatal("Windows complexity must be checked first")
	}
	if err := s.Create(context.Background(), "h", "ops2", "Good-Pass-1"); err != nil || last.Secret != "Good-Pass-1" || last.Area != "desktop" || !last.Confirm {
		t.Fatalf("create %+v %v", last, err)
	}
	script, err := operations.WindowsDesktopScript(last)
	if err != nil || strings.Contains(script, "Good-Pass-1") || !strings.Contains(script, "$env:SP_SECRET") || !strings.Contains(script, "S-1-5-32-555") {
		t.Fatalf("the password must never be in the script:\n%s %v", script, err)
	}
	if result, err := s.Test(context.Background(), "h", "ops", "Good-Pass-1"); err != nil || !result.Valid {
		t.Fatalf("test %+v %v", result, err)
	}
	if _, err := operations.WindowsDesktopScript(protocol.OperationRequest{Area: "desktop", Action: "account_create", Name: "Administrator", Secret: "x"}); err == nil {
		t.Fatal("built-in accounts are refused")
	}
	if _, err := operations.WindowsDesktopScript(protocol.OperationRequest{Area: "desktop", Action: "accounts", Secret: "leak"}); err == nil {
		t.Fatal("a secret is only accepted where needed")
	}
}
