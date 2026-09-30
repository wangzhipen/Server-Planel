package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
)

func TestWriteVMLabErrorExplainsGuestReadinessWithoutRawDiagnostics(t *testing.T) {
	previousMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	defer gin.SetMode(previousMode)

	tests := []struct {
		name  string
		cause error
		want  string
	}{
		{name: "pinned host identity", cause: vmlab.ErrGuestHostKeyUnverified, want: "主机身份"},
		{name: "login key", cause: vmlab.ErrGuestAuthenticationFailed, want: "拒绝了所选私钥"},
		{name: "cloud init", cause: vmlab.ErrGuestCloudInitIncomplete, want: "cloud-init"},
		{name: "ssh timeout", cause: vmlab.ErrGuestVerifyTimeout, want: "超时"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			engine.GET("/error", func(c *gin.Context) {
				diagnostic := fmt.Errorf("%w: raw-host-detail", test.cause)
				writeVMLabError(c, fmt.Errorf("%w: %w", vmlab.ErrGuestNotReady, diagnostic))
			})
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/error", nil))
			if response.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), test.want) {
				t.Fatalf("response %q does not explain %q", response.Body.String(), test.want)
			}
			if strings.Contains(response.Body.String(), "raw-host-detail") {
				t.Fatalf("response leaked raw diagnostic: %q", response.Body.String())
			}
		})
	}
}

func TestWriteVMLabErrorReturnsDetailedCapacityFailure(t *testing.T) {
	previousMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	defer gin.SetMode(previousMode)

	detail := &vmlab.CapacityError{
		Resource: vmlab.CapacityResourceDisk, Unit: vmlab.CapacityUnitBytes,
		Requested: 5 * vmlab.GiB, Available: 4 * vmlab.GiB, Deficit: vmlab.GiB,
		Total: 16 * vmlab.GiB, HostReserve: 10 * vmlab.GiB, Committed: 2 * vmlab.GiB,
	}
	engine := gin.New()
	engine.POST("/api/v8/vmlab/instances", func(c *gin.Context) {
		writeVMLabError(c, detail)
	})

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/vmlab/instances", strings.NewReader("{}"))
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode capacity error response: %v", err)
	}
	message, _ := body["message"].(string)
	success, _ := body["success"].(bool)
	if success {
		t.Fatal("capacity rejection was returned as success")
	}
	for _, want := range []string{"申请 5.00 GiB", "可分配 4.00 GiB", "缺少 1.00 GiB", "VM_DATA_DIR", "2 GiB"} {
		if !strings.Contains(message, want) {
			t.Fatalf("message %q does not include actionable detail %q", message, want)
		}
	}
}
