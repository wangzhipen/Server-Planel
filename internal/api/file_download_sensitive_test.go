package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestFileDownloadRefusesSensitiveFiles(t *testing.T) {
	for _, refusal := range []error{fileaccess.ErrSensitive, fileaccess.ErrForbidden} {
		h := NewFileDownloadHandler(func(context.Context, hosts.User, string, string, string) (int64, string, error) {
			return 0, "", refusal
		})
		h.TempDir = t.TempDir()
		request := httptest.NewRequest("GET", "/api/v8/hosts/allowed/files/download?path=/etc/shadow", nil)
		writer := httptest.NewRecorder()
		downloadTestGateway(h, false).ServeHTTP(writer, request)
		if writer.Code != http.StatusForbidden || !strings.Contains(writer.Body.String(), refusal.Error()) || writer.Header().Get("Content-Disposition") != "" {
			t.Fatalf("%v: got %d %s", refusal, writer.Code, writer.Body.String())
		}
	}
}
