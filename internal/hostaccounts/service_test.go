package hostaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func fakeService(output string, scripts *[]string) *Service {
	return &Service{
		Platform: func(context.Context, string) (string, error) { return "Ubuntu 24.04", nil },
		Runner: func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
			if scripts != nil {
				*scripts = append(*scripts, decode(script))
			}
			return output, 0, nil
		},
	}
}

func decode(wrapped string) string {
	start := strings.Index(wrapped, "printf '%s' '") + len("printf '%s' '")
	end := strings.Index(wrapped[start:], "'")
	data, _ := base64.StdEncoding.DecodeString(wrapped[start : start+end])
	return string(data)
}

func TestParseAccounts(t *testing.T) {
	accounts := parseAccounts(`sudogroup|wheel|1|deploy
shell|/bin/bash
shell|/usr/local/bin/evil
group|wheel|10|deploy,alice
group|devs|1001|alice
user|root|0|0|/root|/bin/bash|root|0|root|root
user|alice|1001|1001|/home/alice|/bin/bash|Alice A|1|alice,devs,wheel|group
user|deploy|1002|1002|/home/deploy|/bin/bash||0|deploy|nopasswd
user|bad|x|1|/|/bin/sh||0||none
`)
	if accounts.SudoGroup != "wheel" || !accounts.SudoReady || len(accounts.Shells) != 1 {
		t.Fatalf("header %+v", accounts)
	}
	if len(accounts.Users) != 3 || accounts.Users[0].Name != "alice" || accounts.Users[2].Name != "root" || !accounts.Users[2].System {
		t.Fatalf("users %+v", accounts.Users)
	}
	alice := accounts.Users[0]
	if !alice.Locked || alice.Sudo != SudoGroup || alice.Group != "devs" || len(alice.Groups) != 3 || alice.Comment != "Alice A" {
		t.Fatalf("alice %+v", alice)
	}
	if !accounts.Users[1].Self || accounts.Users[1].Sudo != SudoNoPasswd {
		t.Fatalf("deploy %+v", accounts.Users[1])
	}
	if accounts.Groups[0].Name != "devs" || !accounts.Groups[1].System {
		t.Fatalf("groups %+v", accounts.Groups)
	}
}

func TestValidationRefusesBeforeRunning(t *testing.T) {
	var scripts []string
	service := fakeService("__OK__", &scripts)
	ctx := context.Background()
	cases := []error{
		service.CreateUser(ctx, "h", UserInput{Name: "root", Password: "Password-1"}),
		service.CreateUser(ctx, "h", UserInput{Name: "Bad Name", Password: "Password-1"}),
		service.CreateUser(ctx, "h", UserInput{Name: "ok", Password: "short"}),
		service.CreateUser(ctx, "h", UserInput{Name: "ok", Password: "Password-1", Shell: "/tmp/evil"}),
		service.CreateUser(ctx, "h", UserInput{Name: "ok", Password: "Password-1", Comment: "x'; rm -rf /"}),
		service.CreateUser(ctx, "h", UserInput{Name: "ok", Password: "Password-1", Groups: []string{"a;b"}}),
		service.CreateUser(ctx, "h", UserInput{Name: "ok", Password: "Password-1", Sudo: "everything"}),
		service.DeleteGroup(ctx, "h", "sudo"),
	}
	for index, err := range cases {
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d: %v", index, err)
		}
	}
	for _, dir := range []string{"/", "/etc", "/etc/nginx", "/root/x", "relative", "/var/www/../../etc", "/srv/a b"} {
		if _, err := service.CreateFTPAccount(ctx, "h", FTPInput{Name: "web", Password: "Password-1", Directory: dir}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("directory %q: %v", dir, err)
		}
	}
	if len(scripts) != 0 {
		t.Fatalf("scripts ran: %d", len(scripts))
	}
}

func TestScriptsQuoteAndProtect(t *testing.T) {
	var scripts []string
	service := fakeService("__OK__", &scripts)
	ctx := context.Background()
	if err := service.CreateUser(ctx, "h", UserInput{Name: "alice", Password: "Pass'word-1", Comment: "Alice (ops)", Groups: []string{"devs", "sudo"}, Sudo: SudoPassword}); err != nil {
		t.Fatal(err)
	}
	script := scripts[0]
	if strings.Contains(script, "Pass'word-1") || !strings.Contains(script, "$6$") {
		t.Fatal("the password left the panel in clear text")
	}
	if !strings.Contains(script, "-G 'devs'") || strings.Contains(script, "devs,sudo") {
		t.Fatalf("sudo group kept with a file rule:\n%s", script)
	}
	if !strings.Contains(script, "visudo -cf") || !strings.Contains(script, "ALL=(ALL:ALL) ALL") {
		t.Fatalf("sudo rule not checked:\n%s", script)
	}
	if err := service.UpdateUser(ctx, "h", UserInput{Name: "alice", Locked: true, Sudo: SudoNone}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scripts[1], `fail self $N`) || !strings.Contains(scripts[1], "usermod -L -e 1") {
		t.Fatalf("lock does not protect the panel's own account:\n%s", scripts[1])
	}
	if err := service.DeleteUser(ctx, "h", "alice", false); err != nil || strings.Contains(scripts[2], "userdel -r") || !strings.Contains(scripts[2], "fail self") {
		t.Fatalf("delete: %v\n%s", err, scripts[2])
	}
}

func TestFailuresAndWindows(t *testing.T) {
	service := fakeService("__FAILED__ primary devs alice bob\n", nil)
	err := service.DeleteGroup(context.Background(), "h", "devs")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "alice、bob") {
		t.Fatalf("primary group: %v", err)
	}
	service = fakeService("__FAILED__ root\n", nil)
	if _, err := service.List(context.Background(), "h"); err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("root: %v", err)
	}
	service.Platform = func(context.Context, string) (string, error) { return "Windows Server 2022", nil }
	if _, err := service.FTP(context.Background(), "h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("windows: %v", err)
	}
	status := parseFTP("ftp|1|1|1|/etc/vsftpd.conf|1|0|1\naccount|web|/srv/www|0|1\naccount|Bad|/x|1|1\n")
	if !status.Managed || !status.TLS || status.ForceTLS || len(status.Accounts) != 1 || !status.Accounts[0].ReadOnly {
		t.Fatalf("ftp %+v", status)
	}
	// A host that serves FTP with pure-ftpd: vsftpd is not installed, and
	// the status says which server is there instead of just "not installed".
	other := parseFTP("ftp|0|0|0|/etc/vsftpd.conf|0|0|1|pure-ftpd\n")
	if other.Installed || other.Other != "pure-ftpd" {
		t.Fatalf("pure-ftpd host %+v", other)
	}
	if odd := parseFTP("ftp|0|0|0|/etc/vsftpd.conf|0|0|1|; rm -rf /\n"); odd.Other != "" {
		t.Fatalf("unknown server name kept: %+v", odd)
	}
	if err := failure("otherftp pure-ftpd"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "pure-ftpd") {
		t.Fatalf("otherftp: %v", err)
	}
}
