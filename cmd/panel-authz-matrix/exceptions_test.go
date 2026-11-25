package main

import (
	"strings"
	"testing"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

var knownScenarios = map[string]bool{
	"*": true, "member-no-grant": true, "readonly": true, "auditor": true, "member-view": true,
	"member-operate": true, "member-hidden-host-body": true, "member-other-owner": true,
}

// Every reviewed exception names a real scenario, carries a reason and
// matches at least one contract route, so a renamed route cannot leave a
// stale line behind that quietly hides nothing (or the wrong thing).
func TestExceptionsAreWellFormed(t *testing.T) {
	lines := 0
	for _, line := range strings.Split(exceptionsText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines++
		spec, reason, _ := strings.Cut(line, "#")
		if len(strings.Fields(spec)) != 3 || strings.TrimSpace(reason) == "" {
			t.Errorf("exception %q needs <scenario> <METHOD> <path>  # reason", line)
		}
	}
	items := parseExceptions(exceptionsText)
	if len(items) != lines {
		t.Fatalf("parsed %d of %d exception lines", len(items), lines)
	}
	for _, item := range items {
		scenario := strings.TrimSuffix(item.scenario, "-leak")
		if !knownScenarios[scenario] {
			t.Errorf("exception %+v: unknown scenario", item)
		}
		matched := false
		for _, route := range generated.Routes() {
			if (item.method == "*" || item.method == route.Method) && matchPath(item.path, route.Path) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("exception %+v matches no contract route", item)
		}
	}
}

func TestPolicyFollowsTheRoleRules(t *testing.T) {
	route := func(method, path, permission string) generated.Route {
		return generated.Route{Method: method, Path: path, Permission: permission}
	}
	cases := []struct {
		scenario scenario
		route    generated.Route
		want     string
	}{
		{scenario{name: "readonly", level: "view"}, route("GET", "/api/v8/hosts/{hostId}/files", "host-access"), expectPassed},
		{scenario{name: "readonly", level: "view"}, route("POST", "/api/v8/hosts/{hostId}/files", "host-access"), expectRefused},
		{scenario{name: "member-view", level: "view"}, route("POST", "/api/v8/hosts/{hostId}/files", "host-access"), expectRefused},
		{scenario{name: "member-operate", level: "operate"}, route("POST", "/api/v8/hosts/{hostId}/files", "host-access"), expectPassed},
		{scenario{name: "member-operate", level: "operate"}, route("DELETE", "/api/v8/hosts/{hostId}/files", "host-access"), expectRefused},
		{scenario{name: "member-operate", level: "operate"}, route("DELETE", "/api/v8/hosts/{hostId}/files/downloads/{id}", "host-access"), expectPassed},
		{scenario{name: "member-no-grant"}, route("GET", "/api/v8/hosts/{hostId}/files", "host-access"), expectRefused},
		{scenario{name: "member-operate", level: "operate"}, route("GET", "/api/v8/users", "admin"), expectRefused},
		{scenario{name: "auditor"}, route("GET", "/api/v8/audit", "authenticated"), expectService},
		{scenario{name: "auditor"}, route("GET", "/api/v8/hosts/{hostId}/files", "host-access"), expectRefused},
		{scenario{name: "auditor"}, route("POST", "/api/v8/audit/export", "authenticated"), expectRefused},
		{scenario{name: "readonly", level: "view"}, route("POST", "/api/v8/ai/chat", "authenticated"), expectService},
	}
	for _, item := range cases {
		if got := expectation(item.scenario, item.route); got != item.want {
			t.Errorf("%s %s %s: got %s, want %s", item.scenario.name, item.route.Method, item.route.Path, got, item.want)
		}
	}
}
