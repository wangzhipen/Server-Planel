package fileaccess

import "testing"

func TestSensitive(t *testing.T) {
	for _, item := range []string{
		"/etc/shadow", "/etc/gshadow", "/etc//shadow", "/etc/ssh/ssh_host_ed25519_key", "/root/.ssh/id_rsa", "/home/a/.ssh/deploy",
		"/etc/server-panel.env", "/etc/server-panel-agent.env", "/etc/ssl/private/site.pem", "/etc/letsencrypt/live/x/privkey.pem",
		"/var/lib/server-panel/data/panel.db", "/var/lib/postgresql/16/main/base/1", "/opt/app/tls.key", "/root/.pgpass",
		`C:\ProgramData\ServerPanel\agent.json`, "/etc/shadow/../shadow",
	} {
		if !Sensitive(item) {
			t.Errorf("%s should be sensitive", item)
		}
	}
	for _, item := range []string{
		"", "/etc/passwd", "/etc/ssh/sshd_config", "/etc/ssh/ssh_host_ed25519_key.pub", "/root/.ssh/authorized_keys",
		"/root/.ssh/known_hosts", "/root/.ssh/id_rsa.pub", "/etc/nginx/nginx.conf", "/var/log/syslog", "/var/lib/server-panel-data",
		"/etc/server-panel/compose/app.yml", "/opt/app/key.txt",
	} {
		if Sensitive(item) {
			t.Errorf("%s should not be sensitive", item)
		}
	}
	if !Forbidden("/etc/server-panel.env") || !Forbidden("/etc/./server-panel.env") || Forbidden("/etc/server-panel-agent.env") {
		t.Error("only the panel environment file is forbidden")
	}
}

func TestCheckRead(t *testing.T) {
	calls := 0
	yes := func() bool { calls++; return true }
	no := func() bool { calls++; return false }
	if err := CheckRead(no, "/etc/nginx/nginx.conf"); err != nil || calls != 0 {
		t.Fatalf("plain file: %v, %d calls", err, calls)
	}
	if err := CheckRead(no, "/tmp/a", "/etc/shadow"); err != ErrSensitive {
		t.Fatalf("view member reading shadow: %v", err)
	}
	if err := CheckRead(nil, "/etc/shadow"); err != ErrSensitive {
		t.Fatalf("no level check: %v", err)
	}
	if err := CheckRead(yes, "/etc/shadow"); err != nil {
		t.Fatalf("manager reading shadow: %v", err)
	}
	if err := CheckRead(yes, "/etc/server-panel.env"); err != ErrForbidden {
		t.Fatalf("panel env file: %v", err)
	}
}
