package aitools

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestManualSearchCitesSections(t *testing.T) {
	d := &Deps{}
	result, err := d.manualSearch(context.Background(), ai.LocalCall{Arguments: map[string]any{"query": "网站 伪静态"}})
	if err != nil {
		t.Fatal(err)
	}
	sections, _ := result.(map[string]any)["sections"].([]map[string]any)
	if len(sections) == 0 || len(sections) > 3 {
		t.Fatalf("sections: %v", result)
	}
	cite := regexp.MustCompile(`^\[手册：[^\]]+\]\(manual:[a-z0-9-]+#[a-z0-9-]+\)$`)
	for _, section := range sections {
		if !cite.MatchString(section["cite"].(string)) || len([]rune(section["text"].(string))) > manualExcerptRunes+1 {
			t.Errorf("section: %v", section)
		}
	}
	if !strings.Contains(sections[0]["cite"].(string), "manual:") {
		t.Fatal("no manual link")
	}
	empty, err := d.manualSearch(context.Background(), ai.LocalCall{Arguments: map[string]any{"query": "zzzqqq"}})
	if err != nil || empty.(map[string]any)["note"] == nil {
		t.Fatalf("no hits: %v %v", empty, err)
	}
	for _, query := range []string{"", strings.Repeat("长", 201)} {
		if _, err := d.manualSearch(context.Background(), ai.LocalCall{Arguments: map[string]any{"query": query}}); err == nil {
			t.Errorf("query of %d runes accepted", len([]rune(query)))
		}
	}
}
