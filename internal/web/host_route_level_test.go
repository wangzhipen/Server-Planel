package web

import (
	"net/http"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestHostRouteLevel(t *testing.T) {
	cases := []struct {
		path, method string
		want         hosts.Level
	}{
		{"/ws/v8/terminal", http.MethodGet, hosts.LevelManage},
		// The raw Agent channel can open a shell or run any operation.
		{"/ws/v8/agent", http.MethodGet, hosts.LevelManage},
		{"/ws/v8/files", http.MethodGet, hosts.LevelOperate},
		{"/api/v8/hosts/h/files/download", http.MethodGet, hosts.LevelView},
		{"/api/v8/hosts/h/files/archive", http.MethodPost, hosts.LevelOperate},
		{"/api/v8/hosts/h", http.MethodDelete, hosts.LevelManage},
	}
	for _, item := range cases {
		if got := hostRouteLevel(item.path, item.method); got != item.want {
			t.Errorf("%s %s: got %s, want %s", item.method, item.path, got, item.want)
		}
	}
}
