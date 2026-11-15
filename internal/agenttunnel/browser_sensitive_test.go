package agenttunnel

import (
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type levelOf hosts.Level

func (l levelOf) HostLevel(hosts.User, string) (hosts.Level, error) { return hosts.Level(l), nil }

func TestBrowserFileRequestsRefuseSensitivePaths(t *testing.T) {
	member := hosts.User{ID: "m", Role: "operator"}
	operate := &BrowserHandler{Levels: levelOf(hosts.LevelOperate)}
	for _, payload := range []string{
		`{"action":"read","path":"/etc/shadow"}`,
		`{"action":"download.begin","path":"/root/.ssh/id_ed25519"}`,
		`{"action":"copy","path":"/etc/gshadow","target":"/tmp/g"}`,
		`{"action":"archive.create","path":"/tmp/a.zip","paths":["/etc/ssl/private/site.pem"]}`,
	} {
		if err := operate.refuseSensitive(member, "h", []byte(payload)); !errors.Is(err, fileaccess.ErrSensitive) {
			t.Errorf("%s: %v", payload, err)
		}
	}
	if err := operate.refuseSensitive(member, "h", []byte(`{"action":"read","path":"/etc/nginx/nginx.conf"}`)); err != nil {
		t.Fatalf("plain file refused: %v", err)
	}
	manage := &BrowserHandler{Levels: levelOf(hosts.LevelManage)}
	if err := manage.refuseSensitive(member, "h", []byte(`{"action":"read","path":"/etc/shadow"}`)); err != nil {
		t.Fatalf("manager refused: %v", err)
	}
	if err := manage.refuseSensitive(member, "h", []byte(`{"action":"read","path":"/etc/server-panel.env"}`)); !errors.Is(err, fileaccess.ErrForbidden) {
		t.Fatalf("panel key file: %v", err)
	}
	// Without a level checker only administrators may name a sensitive path.
	if err := (&BrowserHandler{}).refuseSensitive(member, "h", []byte(`{"action":"read","path":"/etc/shadow"}`)); !errors.Is(err, fileaccess.ErrSensitive) {
		t.Fatalf("no checker: %v", err)
	}
	if err := (&BrowserHandler{}).refuseSensitive(hosts.User{ID: "a", Role: hosts.RoleAdmin}, "h", []byte(`{"action":"read","path":"/etc/shadow"}`)); err != nil {
		t.Fatalf("admin refused: %v", err)
	}
}
