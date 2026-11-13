package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestWizardDraftKeepsOnlyFieldsThatFit(t *testing.T) {
	reply := "```json\n{\"value\":{\"domain\":\"blog.example.com\",\"mode\":\"proxy\",\"proxy\":\"http://127.0.0.1:3000\",\"port\":\"80\",\"backup\":true,\"root\":\"../../etc\",\"password\":\"hunter2\",\"extra\":1},\"note\":\"反向代理到 3000\"}\n```"
	service := draftUpstream(t, reply, nil)
	result, err := service.Draft(context.Background(), DraftRequest{Kind: "wizard.site", Description: "给 blog.example.com 建一个反代到 3000 端口"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(result.Value), &fields); err != nil {
		t.Fatalf("value is not an object: %s", result.Value)
	}
	if fields["domain"] != "blog.example.com" || fields["mode"] != "proxy" || fields["port"] != float64(80) || fields["backup"] != true {
		t.Fatalf("fields: %v", fields)
	}
	for _, dropped := range []string{"root", "password", "extra"} {
		if _, ok := fields[dropped]; ok {
			t.Fatalf("%s should have been dropped: %v", dropped, fields)
		}
	}
}

func TestWizardDraftShapes(t *testing.T) {
	cases := []struct {
		kind, reply string
		want        map[string]any
	}{
		// The object may arrive as a string.
		{"wizard.database", `{"value":"{\"name\":\"blog\",\"user\":\"blog_app\",\"backup\":true}","note":""}`, map[string]any{"name": "blog", "user": "blog_app", "backup": true}},
		{"wizard.vm", `{"value":{"name":"web-1","count":3,"cpus":2.5,"memoryMb":2048,"diskGb":1,"start":"yes"}}`, map[string]any{"name": "web-1", "count": float64(3), "memoryMb": float64(2048)}},
		{"wizard.deploy", `{"value":{"name":"web","repo":"https://github.com/team/web.git; rm -rf /","branch":"main","deploy":"docker compose up -d --build","keep":50}}`, map[string]any{"name": "web", "branch": "main", "deploy": "docker compose up -d --build"}},
	}
	for _, item := range cases {
		result, err := parseDraft(item.kind, item.reply)
		if err != nil {
			t.Fatalf("%s: %v", item.kind, err)
		}
		var fields map[string]any
		_ = json.Unmarshal([]byte(result.Value), &fields)
		if len(fields) != len(item.want) {
			t.Fatalf("%s: got %v want %v", item.kind, fields, item.want)
		}
		for key, value := range item.want {
			if fields[key] != value {
				t.Fatalf("%s.%s: got %v want %v", item.kind, key, fields[key], value)
			}
		}
	}
	for _, reply := range []string{`{"value":{"password":"x"}}`, `{"value":42}`, `not json`, `{"value":{}}`} {
		if _, err := parseDraft("wizard.site", reply); err != ErrDraftUnreadable {
			t.Fatalf("%s: %v", reply, err)
		}
	}
	if _, err := parseDraft("wizard.nothing", `{"value":{"a":1}}`); err != ErrDraftUnreadable {
		t.Fatalf("unknown wizard: %v", err)
	}
	for kind := range wizardKinds {
		if !strings.Contains(draftKinds[kind], "never include passwords") {
			t.Fatalf("%s has no shape", kind)
		}
	}
}
