package aitools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestUILinkBuildsLinksThePanelAccepts(t *testing.T) {
	cases := []struct {
		arguments map[string]any
		want      string
	}{
		{map[string]any{"page": "alerts"}, "panel:/alerts"},
		{map[string]any{"page": "settings/general"}, "panel:/settings/general"},
		{map[string]any{"page": "docker", "hostId": "h1", "search": "nginx", "open": "abc123"}, "panel:/hosts/h1/docker?open=abc123&q=nginx"},
		{map[string]any{"page": "monitor", "hostId": "h1", "range": "6h"}, "panel:/hosts/h1/monitoring?range=6h"},
		{map[string]any{"page": "websites", "hostId": "h1", "filters": map[string]any{"status": "disabled"}}, "panel:/hosts/h1/websites?f.status=disabled"},
	}
	for _, item := range cases {
		got, err := buildPanelLink(item.arguments)
		if err != nil || got != item.want {
			t.Fatalf("%v: got %q, %v; want %q", item.arguments, got, err, item.want)
		}
	}
	link, err := buildPanelLink(map[string]any{"page": "cron", "hostId": "h1", "form": "cron", "values": map[string]any{"name": "cleanup", "schedule": "0 3 * * *", "command": "find /tmp -delete"}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(strings.TrimPrefix(link, "panel:"))
	data, _ := base64.RawURLEncoding.DecodeString(parsed.Query().Get("prefill"))
	var prefill struct {
		Form   string            `json:"form"`
		Values map[string]string `json:"values"`
	}
	if json.Unmarshal(data, &prefill) != nil || prefill.Form != "cron" || prefill.Values["schedule"] != "0 3 * * *" {
		t.Fatalf("prefill %s", data)
	}
}

func TestUILinkRefusesWhatThePanelWouldNot(t *testing.T) {
	for _, arguments := range []map[string]any{
		{"page": "nowhere"},
		{"page": "javascript:alert(1)"},
		{"page": "../etc", "hostId": "h1"},
		{"page": "docker", "hostId": "../h2"},
		{"page": "docker", "hostId": "h1/x"},
		{"page": "alerts/a/b"},
		{"page": "monitoring", "hostId": "h1", "range": "2h"},
		{"page": "docker", "hostId": "h1", "filters": map[string]any{"a b": "x"}},
		{"page": "cron", "hostId": "h1", "form": "users"},
		{"page": "cron", "hostId": "h1", "form": "cron", "values": map[string]any{"password": "x"}},
	} {
		if link, err := buildPanelLink(arguments); err == nil {
			t.Fatalf("%v gave %q", arguments, link)
		}
	}
}

func TestUILinkToolLabelsAndHostAccess(t *testing.T) {
	deps, _ := moduleDeps(map[string]string{"off": ai.HostAIOff})
	tool := moduleTool(t, deps, "readonly", "ui_link")
	result, err := tool.Run(context.Background(), ai.LocalCall{Arguments: map[string]any{"page": "docker", "hostId": "h1", "label": "open](javascript:x)"}})
	if err != nil {
		t.Fatal(err)
	}
	markdown := asMap(result)["markdown"].(string)
	if strings.Count(markdown, "](") != 1 || !strings.HasSuffix(markdown, "(panel:/hosts/h1/docker)") {
		t.Fatalf("label broke out of the link: %s", markdown)
	}
	if _, err := tool.Run(context.Background(), ai.LocalCall{Arguments: map[string]any{"page": "docker", "hostId": "off", "label": "x"}}); err == nil {
		t.Fatal("link to an AI-off host")
	}
}

// The panel's pages and host sections here are the browser's.
func TestUILinkPagesMatchTheFrontend(t *testing.T) {
	routes, err := os.ReadFile("../../frontend/src/app/routes.ts")
	if err != nil {
		t.Skip("frontend sources not present")
	}
	pages := map[string]bool{}
	for _, match := range regexp.MustCompile(`\n    path: "/([^"/]*)`).FindAllStringSubmatch(string(routes), -1) {
		pages[match[1]] = true
	}
	for _, page := range panelPages {
		if !pages[page] {
			t.Errorf("ui_link offers page %q that routes.ts does not have", page)
		}
		delete(pages, page)
	}
	if len(pages) > 0 {
		missing := []string{}
		for page := range pages {
			missing = append(missing, page)
		}
		sort.Strings(missing)
		t.Errorf("routes.ts pages missing from ui_link: %v", missing)
	}
	links, err := os.ReadFile("../../frontend/src/lib/panel-links.ts")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`HOST_SECTIONS = \[([^\]]*)\]`).FindStringSubmatch(string(links))
	if match == nil {
		t.Fatal("HOST_SECTIONS not found")
	}
	front := strings.ReplaceAll(strings.ReplaceAll(match[1], `"`, ""), " ", "")
	if front != strings.Join(hostSections, ",") {
		t.Fatalf("host sections differ:\nfrontend %s\nui_link  %s", front, strings.Join(hostSections, ","))
	}
}
