package aitools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLSPCompletionsReadBothShapes(t *testing.T) {
	list := json.RawMessage(`{"isIncomplete":true,"items":[
		{"label":"Println","kind":3,"detail":"func(a ...any)","sortText":"b","textEdit":{"range":{"start":{"line":0,"character":4},"end":{"line":0,"character":6}},"newText":"Println(${1:a})"},"insertTextFormat":2},
		{"label":"Printf","kind":3,"sortText":"a","insertText":"Printf"},
		{"label":""}
	]}`)
	items, incomplete := lspCompletions(list, "fmt.Pr")
	if !incomplete || len(items) != 2 {
		t.Fatalf("items %+v incomplete %v", items, incomplete)
	}
	if items[0].Label != "Printf" || items[1].Label != "Println" {
		t.Fatalf("sorted by sortText: %+v", items)
	}
	if items[1].Insert != "Println(a)" || items[1].From != 5 || items[1].Kind != "function" {
		t.Fatalf("snippet and range: %+v", items[1])
	}
	plain, _ := lspCompletions(json.RawMessage(`[{"label":"x","insertTextReplace":1}]`), "")
	if len(plain) != 1 || plain[0].Insert != "x" || plain[0].From != 0 {
		t.Fatalf("a plain list: %+v", plain)
	}
	if none, _ := lspCompletions(json.RawMessage(`null`), ""); len(none) != 0 {
		t.Fatalf("null: %+v", none)
	}
}

func TestLSPPlainSnippet(t *testing.T) {
	cases := map[string]string{
		"for ${1:i} := 0; $2 {\n\t$0\n}": "for i := 0;  {\n\t\n}",
		"cost \\$${1}":                   "cost $",
		"plain":                          "plain",
	}
	for in, want := range cases {
		if got := lspPlainSnippet(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestLSPAllProblemsStaysInTheProject(t *testing.T) {
	diags := map[string][]lspDiagnostic{
		"/srv/app/b.go":     {{Severity: 2, Message: "unused"}},
		"/srv/app/a.go":     {{Severity: 1, Message: "broken"}},
		"/usr/lib/go/x.go":  {{Severity: 1, Message: "library"}},
		"/srv/application/": {{Severity: 1, Message: "next door"}},
	}
	problems, more := lspAllProblems("/srv/app", diags)
	if more || len(problems) != 2 {
		t.Fatalf("%+v", problems)
	}
	if problems[0].Path != "a.go" || problems[0].Severity != "error" || problems[1].Path != "b.go" {
		t.Fatalf("errors first, project only: %+v", problems)
	}
}

func TestSyncTextSendsTheEditorsDocument(t *testing.T) {
	s := &lspSession{docs: map[string]*lspDoc{}}
	if _, changed := s.syncText("/srv/app/a.go", "go", "package a"); !changed || !strings.Contains(string(s.outbox), "didOpen") {
		t.Fatalf("first time opens: %s", s.outbox)
	}
	s.outbox = nil
	if _, changed := s.syncText("/srv/app/a.go", "go", "package a"); changed || len(s.outbox) != 0 {
		t.Fatal("the same text sends nothing")
	}
	if _, changed := s.syncText("/srv/app/a.go", "go", "package b"); !changed || !strings.Contains(string(s.outbox), "didChange") {
		t.Fatalf("new text changes: %s", s.outbox)
	}
	if s.docs["/srv/app/a.go"].digest != "editor" || s.docs["/srv/app/a.go"].version != 2 {
		t.Fatalf("doc %+v", s.docs["/srv/app/a.go"])
	}
}
