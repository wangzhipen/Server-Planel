package k8s

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/market"
)

func TestConvertAllMarketApps(t *testing.T) {
	blocked := 0
	for _, app := range market.ComposeApps() {
		result := ConvertApp(app, "", true, nil)
		if len(result.Problems) > 0 {
			blocked++
			t.Logf("%s: %v", app.ID, result.Problems[0].En)
			continue
		}
		objects, err := ParseYAML(result.YAML)
		if err != nil {
			t.Fatalf("%s: %v\n%s", app.ID, err, result.YAML)
		}
		for _, object := range objects {
			if _, _, _, err := locate(object); err != nil {
				t.Fatalf("%s: %v", app.ID, err)
			}
			if strings.Contains(ToYAML(object), "__SP_") || strings.Contains(ToYAML(object), "${SP_") {
				t.Fatalf("%s: an unresolved placeholder:\n%s", app.ID, ToYAML(object))
			}
		}
	}
	t.Logf("%d apps, %d not convertible", len(market.ComposeApps()), blocked)
}

func TestToYAMLWritesWholeNumbersAsIntegers(t *testing.T) {
	out := ToYAML(map[string]any{"spec": map[string]any{"replicas": float64(2), "ratio": 0.5}})
	if !strings.Contains(out, "replicas: 2\n") || !strings.Contains(out, "ratio: 0.5") {
		t.Fatalf("yaml = %q", out)
	}
}
