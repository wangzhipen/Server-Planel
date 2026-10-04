package web

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func NewTestServices() Services {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true})
	captcha, _ := newLoginCaptchaManager(time.Now, func() (string, error) { return "ABCDE", nil }, bytes.Repeat([]byte{0x42}, 32))
	return Services{Auth: auth.NewService(store, time.Hour), LoginCaptcha: captcha, Hosts: hosts.NewAccessResolver(repository, nil), HostManager: hosts.NewService(repository), StaticDir: filepath.Join("web", "static"), V8Only: true}
}

func TestNewTestServicesIsV8Only(t *testing.T) {
	if !NewTestServices().V8Only {
		t.Fatal("test services must exercise the V8-only boundary")
	}
}
