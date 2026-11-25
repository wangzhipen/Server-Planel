package hostaccounts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFTPOnThisMachine sets up vsftpd and an account for real. Like the
// system-user test it runs only as root with HOSTACCOUNTS_LOCAL=1, and it
// needs vsftpd installed; FTP_LOGIN_CHECK names a script that signs in.
func TestFTPOnThisMachine(t *testing.T) {
	if os.Geteuid() != 0 || os.Getenv("HOSTACCOUNTS_LOCAL") != "1" {
		t.Skip("set HOSTACCOUNTS_LOCAL=1 and run as root in a throwaway machine")
	}
	service := localService()
	ctx := context.Background()
	const name = "sp-ftp-test"
	_ = service.DeleteFTPAccount(ctx, "local", name)
	dir := filepath.Join(t.TempDir(), "site")
	if err := service.SetupFTP(ctx, "local", false); err != nil {
		t.Fatalf("setup: %v", err)
	}
	status, err := service.FTP(ctx, "local")
	if err != nil || !status.Installed || !status.Managed || !status.TLS || status.ForceTLS {
		t.Fatalf("status %+v %v", status, err)
	}
	if _, err := service.CreateFTPAccount(ctx, "local", FTPInput{Name: name, Password: "Ftp-pass-123", Directory: "/etc/nginx"}); err == nil {
		t.Fatal("a system folder was accepted")
	}
	warn, err := service.CreateFTPAccount(ctx, "local", FTPInput{Name: name, Password: "Ftp-pass-123", Directory: dir})
	if err != nil || warn {
		t.Fatalf("create: warn=%v %v", warn, err)
	}
	status, _ = service.FTP(ctx, "local")
	if len(status.Accounts) != 1 || status.Accounts[0].Directory != dir || !status.Accounts[0].Enabled || status.Accounts[0].ReadOnly {
		t.Fatalf("accounts %+v", status.Accounts)
	}
	if script := os.Getenv("FTP_LOGIN_CHECK"); script != "" {
		runLogin(t, script, name, "Ftp-pass-123", true)
	}
	disabled := false
	if _, err := service.UpdateFTPAccount(ctx, "local", FTPInput{Name: name, Directory: dir, ReadOnly: true, Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	status, _ = service.FTP(ctx, "local")
	if status.Accounts[0].Enabled || !status.Accounts[0].ReadOnly {
		t.Fatalf("after update %+v", status.Accounts)
	}
	if script := os.Getenv("FTP_LOGIN_CHECK"); script != "" {
		runLogin(t, script, name, "Ftp-pass-123", false)
	}
	if err := service.DeleteFTPAccount(ctx, "local", name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("the folder was removed with the account")
	}
	if err := service.DeleteFTPAccount(ctx, "local", "daemon"); err == nil {
		t.Fatal("deleted a non-FTP account")
	}
}

func runLogin(t *testing.T, script, user, password string, want bool) {
	t.Helper()
	output, _, _ := localService().Runner(context.Background(), "", script+" "+user+" "+password, 30e9)
	if got := strings.Contains(output, "LOGIN OK"); got != want {
		t.Fatalf("login %s: want %v, got %q", user, want, output)
	}
}
