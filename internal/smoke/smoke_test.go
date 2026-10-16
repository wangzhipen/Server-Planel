package smoke

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHandlerNeedsTheToken(t *testing.T) {
	runner := &Runner{Dir: t.TempDir()}
	if err := runner.Init(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(runner.Dir, "smoke.token"))
	if len(strings.TrimSpace(string(raw))) != 48 {
		t.Fatalf("token = %q", raw)
	}
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "/internal/smoke", nil),
		httptest.NewRequest(http.MethodGet, "/internal/smoke", nil),
	} {
		request.Header.Set("X-Smoke-Token", "wrong")
		recorder := httptest.NewRecorder()
		runner.Handler().ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s without the token = %d", request.Method, recorder.Code)
		}
	}
}

func TestAsTimeAndExclude(t *testing.T) {
	now := time.Now().UTC()
	for _, value := range []any{now, now.Format(time.RFC3339Nano), []byte(now.Format(time.RFC3339Nano))} {
		if got, ok := asTime(value); !ok || !got.Equal(now) {
			t.Fatalf("asTime(%T) = %v %v", value, got, ok)
		}
	}
	runner := &Runner{Exclude: []string{"", " host-b "}}
	if runner.excluded("host-a") || !runner.excluded("host-b") {
		t.Fatal("exclude list")
	}
}
