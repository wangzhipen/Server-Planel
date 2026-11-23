package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunRequestsNeedATokenAndPost(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, RunsPath, nil)
	if IsRunRequest(request) {
		t.Fatal("a session request taken as a token run")
	}
	request.Header.Set("Authorization", "Bearer spm_abc")
	if !IsRunRequest(request) {
		t.Fatal("token run not recognised")
	}
	other := httptest.NewRequest(http.MethodPost, "/api/v8/ai/runs/x", nil)
	other.Header.Set("Authorization", "Bearer spm_abc")
	if IsRunRequest(other) {
		t.Fatal("another path taken")
	}
	recorder := httptest.NewRecorder()
	(&Server{}).ServeRun(recorder, httptest.NewRequest(http.MethodGet, RunsPath, nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", recorder.Code)
	}
	recorder = httptest.NewRecorder()
	(&Server{}).ServeRun(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("no AI: %d", recorder.Code)
	}
}
