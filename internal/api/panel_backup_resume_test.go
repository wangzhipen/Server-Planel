package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type copiesKV map[string]string

func (m copiesKV) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m copiesKV) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func TestDownloadCopyGoesOnWhereItStopped(t *testing.T) {
	dir := t.TempDir()
	name := "panel-files-20261201T030000Z.tar.gz"
	plain := make([]byte, 3<<20+5)
	_, _ = rand.Read(plain)
	digest := sha256.Sum256(plain)
	sum := hex.EncodeToString(digest[:])
	_ = os.WriteFile(filepath.Join(dir, name), plain, 0o600)
	_ = os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"sha256":"`+sum+`"}`), 0o600)
	code := "ABCDE-FGHJK-MNPQR-STVWX-01234"
	hash := sha256.Sum256([]byte(code))
	copies := &panelbackup.Copies{KV: copiesKV{}}
	if _, err := copies.Enroll(context.Background(), panelbackup.ComputerCopy{ID: "pc-000001", Computer: "PC", CodeHash: hex.EncodeToString(hash[:])}); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "a", Username: "admin", Role: "admin"})
	})
	RegisterPanelBackupRoutes(engine.Group(""), &PanelBackupHandler{Store: panelbackup.Store{Dir: dir}, Copies: copies})
	post := func(in map[string]any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(in)
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/settings/panel-backups/copies/download", bytes.NewReader(body)))
		return recorder
	}
	const header = 6 + 24
	const sealed = 4 + 1<<20 + 16
	whole := post(map[string]any{"id": "pc-000001", "name": name, "code": code})
	if whole.Code != http.StatusOK || whole.Header().Get("X-Panel-Backup-Resume") != "" {
		t.Fatal(whole.Code)
	}
	first := whole.Body.Bytes()
	rest := post(map[string]any{"id": "pc-000001", "name": name, "code": code, "sha256": sum, "header": first[:header], "chunks": 2})
	if rest.Header().Get("X-Panel-Backup-Resume") != "2" || !bytes.Equal(append(append([]byte{}, first[:header+2*sealed]...), rest.Body.Bytes()...), first) {
		t.Fatal("the two parts are not the file")
	}
	// Another bundle's beginning, or one past the end, gets the whole file.
	for _, in := range []map[string]any{
		{"sha256": "00", "header": first[:header], "chunks": 2},
		{"sha256": sum, "header": first[:header], "chunks": 4},
		{"sha256": sum, "header": first[:10], "chunks": 2},
	} {
		in["id"], in["name"], in["code"] = "pc-000001", name, code
		if answer := post(in); answer.Header().Get("X-Panel-Backup-Resume") != "" || answer.Body.Len() != len(first) {
			t.Fatalf("%v", in)
		}
	}
	if answer := post(map[string]any{"id": "pc-000001", "name": name, "code": "ABCDE-FGHJK-MNPQR-STVWX-99999", "sha256": sum, "header": first[:header], "chunks": 2}); answer.Code == http.StatusOK {
		t.Fatal("another code went on")
	}
}
