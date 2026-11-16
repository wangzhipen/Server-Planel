package docgen

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func generator() *Generator {
	g := &Generator{}
	g.Register(Provider{ID: "host", Title: [2]string{"主机概况", "Host overview"}, Build: func(_ context.Context, scope Scope) ([]Block, error) {
		return []Block{
			Facts(Fact{Name: scope.Words("名称", "Name"), Value: "web-1"}, Fact{Name: "db_password", Value: "hunter2"}, Fact{Name: "note", Value: "token=abc123def456"}),
			Table([]string{"site", "api_key"}, [][]string{{"example.com | main", "sk-abcdefghijklmnopqrstuv"}}),
			List("cron <daily>"),
		}, nil
	}})
	g.Register(Provider{ID: "backups", Title: [2]string{"备份", "Backups"}, Build: func(context.Context, Scope) ([]Block, error) {
		return nil, errors.New("backup store offline password=letmein")
	}})
	g.Register(Provider{ID: "ports", Title: [2]string{"对外端口", "Open ports"}, Build: func(context.Context, Scope) ([]Block, error) { return nil, nil }})
	return g
}

var now = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

func TestGenerateRedactsAndKeepsMissingSections(t *testing.T) {
	document, err := generator().Generate(context.Background(), "交接文档", Scope{Now: now}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Sections) != 3 || document.Language != Chinese {
		t.Fatalf("document %+v", document)
	}
	markdown := Markdown(document)
	page := HTML(document)
	for _, secret := range []string{"hunter2", "abc123def456", "sk-abcdefghijklmnopqrstuv", "letmein"} {
		if strings.Contains(markdown, secret) || strings.Contains(page, secret) {
			t.Fatalf("secret %q leaked", secret)
		}
	}
	for _, want := range []string{"## 主机概况", "这一章读不到", "没有内容", "| site | api_key |", `example.com \| main`, "**名称**: web-1"} {
		if !strings.Contains(markdown, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, markdown)
		}
	}
	if !strings.Contains(page, "cron &lt;daily&gt;") || !strings.Contains(page, "@media print") || !strings.Contains(page, `lang="zh-CN"`) {
		t.Fatalf("html not escaped or not printable")
	}
}

func TestGenerateChosenSectionsInEnglish(t *testing.T) {
	document, err := generator().Generate(context.Background(), "Handover", Scope{Language: English, Now: now}, []string{"ports", "host"})
	if err != nil {
		t.Fatal(err)
	}
	if document.Sections[0].Title != "Open ports" || document.Sections[1].Title != "Host overview" {
		t.Fatalf("order %+v", document.Sections)
	}
	if !strings.Contains(Markdown(document), "**Name**: web-1") {
		t.Fatal("English words not used")
	}
	if _, err := generator().Generate(context.Background(), "x", Scope{}, []string{"nope"}); err == nil {
		t.Fatal("unknown section accepted")
	}
}

func TestSummaryIsOptional(t *testing.T) {
	g := generator()
	var seen []string
	g.Summarize = func(_ context.Context, _ Scope, section Section) (string, error) {
		for _, block := range section.Blocks {
			for _, fact := range block.Facts {
				seen = append(seen, fact.Value)
			}
		}
		if section.ID == "host" {
			return "一台网站主机，口令 password=oops。", nil
		}
		return "", errors.New("AI off")
	}
	document, err := g.Generate(context.Background(), "x", Scope{Now: now}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary := document.Sections[0].Summary; summary == "" || strings.Contains(summary, "oops") {
		t.Fatalf("summary %q", summary)
	}
	if strings.Contains(strings.Join(seen, " "), "hunter2") {
		t.Fatal("the summarizer saw an unredacted value")
	}
	// Failed or empty sections are never sent and have no summary.
	if document.Sections[1].Summary != "" || document.Sections[2].Summary != "" {
		t.Fatal("summary on an empty section")
	}
}
