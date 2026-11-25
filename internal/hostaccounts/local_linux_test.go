package hostaccounts

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestSystemUsersOnThisMachine drives the real scripts against the machine
// running the test. It changes real accounts, so it runs only as root with
// HOSTACCOUNTS_LOCAL=1 (a throwaway container or CI runner).
func TestSystemUsersOnThisMachine(t *testing.T) {
	if os.Geteuid() != 0 || os.Getenv("HOSTACCOUNTS_LOCAL") != "1" {
		t.Skip("set HOSTACCOUNTS_LOCAL=1 and run as root in a throwaway machine")
	}
	service := localService()
	ctx := context.Background()
	const user, group = "sp-test-user", "sp-test-group"
	_ = service.DeleteUser(ctx, "local", user, true)
	_ = service.DeleteGroup(ctx, "local", group)
	if err := service.CreateGroup(ctx, "local", group); err != nil {
		t.Fatal(err)
	}
	if err := service.CreateUser(ctx, "local", UserInput{Name: user, Password: "Secret-pass-1", Shell: "/bin/bash", Comment: "测试 user", Groups: []string{group}, Sudo: SudoNoPasswd}); err != nil {
		t.Fatal(err)
	}
	accounts, err := service.List(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	found := findUser(accounts, user)
	if found == nil || found.Sudo != SudoNoPasswd || found.Comment != "测试 user" || !contains(found.Groups, group) || found.Locked || found.System {
		t.Fatalf("created user: %+v", found)
	}
	if err := service.DeleteGroup(ctx, "local", user); err == nil || !strings.Contains(err.Error(), "主组") {
		t.Fatalf("deleted a primary group: %v", err)
	}
	if err := service.UpdateUser(ctx, "local", UserInput{Name: user, Shell: "/bin/sh", Groups: nil, Sudo: SudoPassword, Locked: true}); err != nil {
		t.Fatal(err)
	}
	accounts, _ = service.List(ctx, "local")
	found = findUser(accounts, user)
	if found == nil || found.Sudo != SudoPassword || !found.Locked || found.Shell != "/bin/sh" || contains(found.Groups, group) {
		t.Fatalf("updated user: %+v", found)
	}
	if err := service.UpdateUser(ctx, "local", UserInput{Name: user, Shell: "/bin/bash", Sudo: SudoNone}); err != nil {
		t.Fatal(err)
	}
	accounts, _ = service.List(ctx, "local")
	if found = findUser(accounts, user); found.Sudo != SudoNone || found.Locked {
		t.Fatalf("unlocked user: %+v", found)
	}
	if err := service.SetPassword(ctx, "local", user, "Another-pass-2"); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPassword(ctx, "local", "daemon", "Another-pass-2"); err == nil || !strings.Contains(err.Error(), "系统账号") {
		t.Fatalf("changed a system account: %v", err)
	}
	if err := service.DeleteUser(ctx, "local", user, true); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteGroup(ctx, "local", group); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/etc/sudoers.d/90-server-panel-" + user); !os.IsNotExist(err) {
		t.Fatal("sudo rule left behind")
	}
}

func localService() *Service {
	return &Service{
		Platform: func(context.Context, string) (string, error) { return "linux", nil },
		Runner: func(ctx context.Context, _ string, script string, timeout time.Duration) (string, int, error) {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			output, err := exec.CommandContext(ctx, "sh", "-c", script).CombinedOutput()
			code := 0
			if exit, ok := err.(*exec.ExitError); ok {
				code, err = exit.ExitCode(), nil
			}
			return string(output), code, err
		},
	}
}

func findUser(accounts Accounts, name string) *User {
	for index := range accounts.Users {
		if accounts.Users[index].Name == name {
			return &accounts.Users[index]
		}
	}
	return nil
}

func contains(items []string, item string) bool {
	for _, value := range items {
		if value == item {
			return true
		}
	}
	return false
}
