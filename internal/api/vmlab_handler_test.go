package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
)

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
