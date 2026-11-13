package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"

	"github.com/gin-gonic/gin"
)

// A provider refusing the panel's key must not answer 401: the pages treat
// 401 as the end of the sign-in session, and the assistant page looped
// through the sign-in page while a provider with a bad key was selected.
func TestProviderAuthFailureIsNotASessionError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, err := range []error{core.ErrProviderAuth, fmt.Errorf("list models: %w", core.ErrProviderAuth)} {
		record := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(record)
		writeAIServiceError(c, err)
		if record.Code == http.StatusUnauthorized || record.Code != http.StatusBadGateway {
			t.Fatalf("%v: status %d, want 502", err, record.Code)
		}
		var body struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(record.Body.Bytes(), &body)
		if body.Code != "AI_PROVIDER_AUTH" {
			t.Fatalf("%v: code %q, want AI_PROVIDER_AUTH", err, body.Code)
		}
	}
}
