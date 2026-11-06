package api

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/gin-gonic/gin"
)

func TestSecurityReadErrorsAreActionableWithoutLeakingDetails(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{security.ErrHostUnavailable, 503}, {security.ErrCheckTimeout, 504}, {security.ErrCheckFailed, 502}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v8/security/hosts/h/resources", nil)
		writeSecurityError(c, fmt.Errorf("%w: private-connection-detail", tc.err))
		if w.Code != tc.status || strings.Contains(w.Body.String(), "private-connection-detail") {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
