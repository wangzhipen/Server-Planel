package aitools

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestWebTextHeadingsBecomeSections(t *testing.T) {
	root, err := html.Parse(strings.NewReader(`<html><head><title>Runbook</title></head><body><nav>menu</nav><h1>Nginx</h1><p>Check the config.</p><h2>
  Reload
</h2><p>Run <code>nginx -s reload</code>.</p><script>x()</script></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	text := webText(root, true)
	for _, want := range []string{"## Nginx", "Check the config.", "## Reload", "nginx -s reload"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	if strings.Contains(text, "menu") || strings.Contains(text, "x()") || strings.Contains(webNodeText(root), "##") {
		t.Fatalf("unexpected text %q", text)
	}
}
