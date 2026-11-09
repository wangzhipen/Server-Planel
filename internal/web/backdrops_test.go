package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sign-in page and the panel draw the same backdrop themes.
func TestBackdropsMatchThePanel(t *testing.T) {
	panel, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "styles", "backdrops.css"))
	if err != nil {
		t.Skip("frontend sources not present:", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(panel, []byte("\r\n"), []byte("\n")), []byte(strings.ReplaceAll(backdropCSS, "\r\n", "\n"))) {
		t.Fatal("internal/web/backdrops.css differs from frontend/src/styles/backdrops.css")
	}
	for _, name := range []string{"shanshui", "ins", "nature", "aurora", "dusk", "frost", "neon", "mountains", "waves", "blueprint", "topo"} {
		if !strings.Contains(backdropCSS, `html[data-backdrop="`+name+`"]`) {
			t.Errorf("no backdrop %s", name)
		}
	}
}

// The sign-in page carries the backdrops as written, not escaped.
func TestLoginPageCarriesTheBackdrops(t *testing.T) {
	server := NewServer(NewTestServices())
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/login", nil))
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, `html[data-backdrop="mountains"] body::after`) || !strings.Contains(body, `url("data:image/svg+xml,`) {
		t.Fatalf("backdrops missing from the sign-in page: %d", response.Code)
	}
}
