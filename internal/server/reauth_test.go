package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPermissionMiddlewareAsksForReauth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, item := range []struct {
		err  error
		code string
	}{
		{ErrReauthRequired, "REAUTH_REQUIRED"},
		{errors.New("admin access required"), ""},
	} {
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set(principalKey, Principal{ID: "u1"}) })
		router.Use(PermissionMiddleware(func(context.Context, Principal, *http.Request) error { return item.err }))
		router.POST("/x", func(c *gin.Context) { c.Status(http.StatusOK) })
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/x", nil))
		var body struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		if recorder.Code != http.StatusForbidden || body.Code != item.code {
			t.Fatalf("%v: %d %s", item.err, recorder.Code, recorder.Body.String())
		}
	}
}

func TestPermissionMiddlewareMissingHostIDIsBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(principalKey, Principal{ID: "u1"}) })
	router.Use(PermissionMiddleware(func(context.Context, Principal, *http.Request) error { return ErrHostIDRequired }))
	router.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/x", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing hostId = %d %s", recorder.Code, recorder.Body.String())
	}
}
