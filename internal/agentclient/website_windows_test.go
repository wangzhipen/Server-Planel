//go:build windows

package agentclient

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestWindowsSiteRoot(t *testing.T) {
	t.Setenv("SystemDrive", "D:")
	cases := map[string]string{
		"/var/www/example.com":      "D:/www/example.com",
		"/opt/server-panel/www/a/b": "D:/www/a/b",
		`C:\www\site`:               "C:/www/site",
		"E:/sites/blog/":            "E:/sites/blog",
	}
	for input, want := range cases {
		if got, err := windowsSiteRoot(input); err != nil || got != want {
			t.Errorf("windowsSiteRoot(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"/etc/passwd", "C:/www/../x", "relative/path", "C:/a b"} {
		if _, err := windowsSiteRoot(bad); err == nil {
			t.Errorf("windowsSiteRoot(%q) accepted", bad)
		}
	}
}

func TestWindowsWebsiteListParsesPanelSites(t *testing.T) {
	data := t.TempDir()
	t.Setenv("ProgramData", data)
	confD := filepath.Join(windowsNginxDir(), "conf", "conf.d")
	if err := os.MkdirAll(confD, 0o755); err != nil {
		t.Fatal(err)
	}
	static := "server {\n    listen 8080;\n    server_name example.com;\n    root C:/www/example.com;\n    index index.html;\n}\n"
	proxy := "server {\n    listen 80;\n    server_name app.example.com;\n    location / { proxy_pass http://127.0.0.1:3000; }\n}\n"
	_ = os.WriteFile(filepath.Join(confD, "server-panel-example-com.conf"), []byte(static), 0o644)
	_ = os.WriteFile(filepath.Join(confD, "server-panel-app-example-com.conf.disabled"), []byte(proxy), 0o644)
	output, err := windowsWebsiteOperation(protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "site\texample.com\t1\t8080\tC:/www/example.com\t\tserver-panel-example-com.conf") {
		t.Fatalf("static site row missing:\n%s", output)
	}
	if !strings.Contains(output, "site\tapp.example.com\t0\t80\t\thttp://127.0.0.1:3000\tserver-panel-app-example-com.conf.disabled") {
		t.Fatalf("proxy site row missing:\n%s", output)
	}
	if !strings.Contains(output, "nginx\tmissing\tinactive") {
		t.Fatalf("nginx row missing:\n%s", output)
	}
	if _, err := windowsWebsiteOperation(protocol.OperationRequest{Area: "website", Action: "create", Domain: "x.com", Root: "/var/www/x.com"}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("create without nginx: %v", err)
	}
}

func TestImageProgramAndComposeMapping(t *testing.T) {
	if got := imageProgram(`"C:\Program Files\MySQL\MySQL Server 8.0\bin\mysqld.exe" --defaults-file="x" MySQL80`); got != `C:\Program Files\MySQL\MySQL Server 8.0\bin\mysqld.exe` {
		t.Fatalf("quoted image = %q", got)
	}
	if got := imageProgram(`C:\Redis\redis-server.exe --service-run redis.conf`); got != `C:\Redis\redis-server.exe` {
		t.Fatalf("bare image = %q", got)
	}
	t.Setenv("ProgramData", `C:\PD`)
	if got := windowsComposeFile("/opt/server-panel/compose/app/compose.yml"); got != `C:\PD\ServerPanel\compose\app\compose.yml` {
		t.Fatalf("compose mapping = %q", got)
	}
	if windowsComposeFile("/srv/compose.yml") != "" || windowsComposeFile("/opt/server-panel/compose/../x.yml") != "" {
		t.Fatal("paths outside the compose roots must not map")
	}
}

// The developer machine has MySQL 8 as a service; CI machines skip.
func TestWindowsDatabaseStatusFindsLocalServers(t *testing.T) {
	if os.Getenv("WINDOWS_DB_LIVE_TEST") == "" {
		t.Skip("set WINDOWS_DB_LIVE_TEST=1 on a machine with a database service")
	}
	status := windowsDatabaseStatus()
	t.Logf("status:\n%s", status)
	if !strings.Contains(status, "service mysql ") || !strings.Contains(status, "version mysql ") {
		t.Fatalf("MySQL not found:\n%s", status)
	}
	if path := locateDatabaseClient("mysqldump"); path == "mysqldump" {
		t.Fatal("mysqldump not located")
	}
	if !windowsDatabaseManageable() {
		t.Fatal("database management should be available")
	}
}
