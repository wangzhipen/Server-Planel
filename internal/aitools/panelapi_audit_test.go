package aitools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Tests for the 2026-12-04 panel call audit (F-02 to F-05).

func catalogOperations(t *testing.T, args map[string]any) []map[string]any {
	t.Helper()
	result, err := (&Deps{}).apiCatalog(context.Background(), ai.LocalCall{Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	operations, _ := result.(map[string]any)["operations"].([]map[string]any)
	return operations
}

// F-02: "终端", "terminal" and "snippet" all find the saved commands, and the
// entry says which module holds them.
func TestCatalogFindsTerminalSnippets(t *testing.T) {
	for _, args := range []map[string]any{
		{"module": "terminal"},
		{"module": "终端"},
		{"query": "终端 收藏"},
		{"query": "snippet"},
		{"module": "files_terminal", "query": "snippet"},
	} {
		found := false
		for _, entry := range catalogOperations(t, args) {
			if entry["operation"] == "terminal.snippets.list" {
				found = true
				if entry["module"] != "hosts" {
					t.Fatalf("%v: snippets listed under %v", args, entry["module"])
				}
			}
		}
		if !found {
			t.Fatalf("%v does not find terminal.snippets.list", args)
		}
	}
}

// F-01: the module map's board names and the old names it used resolve.
func TestCatalogResolvesModuleMapNames(t *testing.T) {
	for module, operation := range map[string]string{
		"websites": "siteSsl.inspect", "operations": "cron.status", "audit": "audit.list",
		"alerts": "alerts.center.rules", "files": "files.trash", "network": "portmap.list",
	} {
		found := false
		for _, entry := range catalogOperations(t, map[string]any{"module": module}) {
			if entry["operation"] == operation {
				found = true
			}
		}
		if !found {
			t.Fatalf("module=%s does not find %s", module, operation)
		}
	}
}

// F-03: the catalog shows the query parameters a route reads.
func TestCatalogShowsQueryContract(t *testing.T) {
	var connection, checks map[string]any
	for _, entry := range catalogOperations(t, map[string]any{"module": "database", "query": "connection"}) {
		if entry["operation"] == "database.connection" {
			connection = entry
		}
	}
	for _, entry := range catalogOperations(t, map[string]any{"module": "probe", "query": "checks"}) {
		if entry["operation"] == "probe.checks" {
			checks = entry
		}
	}
	if connection == nil || !strings.Contains(fmt.Sprint(connection["query"]), "mysql 或 postgresql") {
		t.Fatalf("database.connection: %v", connection)
	}
	if query, ok := checks["query"].(map[string]string); !ok || len(query) != 0 {
		t.Fatalf("probe.checks must say it reads no query parameters: %v", checks)
	}
}

func pagedDeps(response string, calls *[]recordedCall) *Deps {
	return &Deps{
		HostAccess: func(context.Context, string) string { return ai.HostAIFull },
		PanelAPI: func(_ context.Context, userID, method, path string, query url.Values, body []byte) (int, []byte, error) {
			*calls = append(*calls, recordedCall{userID, method, path, query, string(body)})
			return 200, []byte(response), nil
		},
	}
}

// F-03, F-04: limit on probe.checks is reported as not read, page/pageSize
// pages the list and says how much is left; the pages put together are the
// whole list.
func TestPanelAPIReadPagesListsAndReportsIgnoredQuery(t *testing.T) {
	checks := []map[string]any{}
	for i := range 7 {
		checks = append(checks, map[string]any{"id": fmt.Sprintf("c%d", i), "state": "up"})
	}
	data, _ := json.Marshal(map[string]any{"success": true, "checks": checks, "incidents": []any{}})
	calls := []recordedCall{}
	deps := pagedDeps(string(data), &calls)
	seen := []string{}
	for page := 1; page <= 4; page++ {
		raw, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "probe.checks", "query": map[string]any{"limit": "2"}, "page": float64(page), "pageSize": float64(2)}}, true)
		if err != nil {
			t.Fatal(err)
		}
		result := raw.(map[string]any)
		if ignored, _ := result["ignoredQuery"].([]string); len(ignored) != 1 || ignored[0] != "limit" {
			t.Fatalf("limit must be reported as not read: %v", result["ignoredQuery"])
		}
		info := result["page"].(map[string]any)
		if info["field"] != "result.checks" || info["total"] != 7 {
			t.Fatalf("page info %v", info)
		}
		for _, item := range result["result"].(map[string]any)["checks"].([]any) {
			seen = append(seen, item.(map[string]any)["id"].(string))
		}
		if hasMore := info["hasMore"].(bool); hasMore != (page < 4) {
			t.Fatalf("page %d hasMore=%v", page, hasMore)
		}
	}
	if strings.Join(seen, ",") != "c0,c1,c2,c3,c4,c5,c6" {
		t.Fatalf("pages put together: %v", seen)
	}
}

// F-04: a result too large for the assistant is paged on its own, marked
// incomplete, and never cut through the middle of the JSON.
func TestPanelAPIReadLargeListIsPagedNotCut(t *testing.T) {
	users := []map[string]any{}
	for i := range 400 {
		users = append(users, map[string]any{"name": fmt.Sprintf("user%03d", i), "shell": "/bin/bash", "home": "/home/" + strings.Repeat("x", 40)})
	}
	data, _ := json.Marshal(map[string]any{"success": true, "users": users})
	calls := []recordedCall{}
	raw, err := pagedDeps(string(data), &calls).apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "h1", Arguments: map[string]any{"operation": "hostaccounts.list"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	result := raw.(map[string]any)
	encoded, _ := json.Marshal(result)
	if len(encoded) > apiResponseBudget {
		t.Fatalf("result is %d bytes", len(encoded))
	}
	if result["complete"] != false || result["truncated"] != nil {
		t.Fatalf("expected a paged, incomplete result: complete=%v truncated=%v", result["complete"], result["truncated"])
	}
	info := result["page"].(map[string]any)
	if info["hasMore"] != true || info["total"] != 400 || info["next"] == nil {
		t.Fatalf("page info %v", info)
	}
	small, _ := pagedDeps(`{"success":true,"users":[]}`, &calls).apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "h1", Arguments: map[string]any{"operation": "hostaccounts.list"}}, true)
	if small.(map[string]any)["complete"] != true {
		t.Fatalf("a small result is complete: %v", small)
	}
	// An empty or absent list asked for in pages is still whole, not "cut".
	for _, body := range []string{`{"success":true,"groups":null}`, `{"success":true,"groups":[]}`, `{"success":true,"log":{"id":"a1","action":"x"}}`} {
		paged, _ := pagedDeps(body, &calls).apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "h1", Arguments: map[string]any{"operation": "hostaccounts.list", "page": float64(1), "pageSize": float64(20), "listField": "groups"}}, true)
		result := paged.(map[string]any)
		if result["truncated"] != nil || result["complete"] != true {
			t.Fatalf("%s: a small result asked for in pages is whole: %v", body, result)
		}
	}
	// The interface's own paging is not hidden behind a finished local page.
	more, _ := pagedDeps(`{"success":true,"items":[{"id":1},{"id":2}],"hasMore":true,"next":"2026-12-05T00:00:00Z"}`, &calls).apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "h1", Arguments: map[string]any{"operation": "hostaccounts.list"}}, true)
	if result := more.(map[string]any); result["complete"] != false || result["serverHasMore"] != true {
		t.Fatalf("server paging must make the result incomplete: %v", result)
	}
}

// F-05: the reviewed read-only POSTs go through panel_api_read without a
// change confirmation; panel_api_call sends them back; others stay writes.
func TestReviewedReadPostsUsePanelAPIRead(t *testing.T) {
	catalog := panelCatalog()
	for name := range reviewedReadPosts {
		operation, ok := catalog.operations[name]
		if !ok {
			t.Fatalf("%s is not in the catalog", name)
		}
		if operation.Method != "POST" || operationRisk(operation, nil) != "L1" {
			t.Fatalf("%s: %s %s", name, operation.Method, operationRisk(operation, nil))
		}
	}
	calls := []recordedCall{}
	deps := pagedDeps(`{"success":true,"runs":[]}`, &calls)
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "cron.status", "body": map[string]any{"hostId": "h1"}}}, true); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].method != "POST" || !strings.Contains(calls[0].body, "h1") {
		t.Fatalf("calls %+v", calls)
	}
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "cron.status", "body": map[string]any{"hostId": "h1"}}}, false); err == nil {
		t.Fatal("panel_api_call must send a reviewed read to panel_api_read")
	}
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "cron.logClear", "body": map[string]any{"hostId": "h1"}}}, true); err == nil {
		t.Fatal("cron.logClear clears a log and must stay a change")
	}
	// A host whose AI access is read-only still allows the reviewed reads.
	readOnlyHost := pagedDeps(`{"success":true,"runs":[]}`, &calls)
	readOnlyHost.HostAccess = func(context.Context, string) string { return ai.HostAIReadOnly }
	if _, err := readOnlyHost.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "cron.history", "body": map[string]any{"hostId": "h1", "scope": "user", "name": "x"}}}, true); err != nil {
		t.Fatal(err)
	}
}

// Section 6: the hosts field of hostgroups.list is explained so an empty list
// is not read as lost hosts, and the drill list says what policyId does.
func TestCatalogExplainsEasilyMisreadResponses(t *testing.T) {
	for operation, want := range map[string]string{"hostgroups.list": "不是全量主机", "backups.drills": "不带时列出所有可见策略"} {
		found := false
		for _, entry := range catalogOperations(t, map[string]any{"query": operation}) {
			if entry["operation"] == operation {
				found = true
				if note, _ := entry["responseNote"].(string); !strings.Contains(note, want) {
					t.Fatalf("%s note %q", operation, note)
				}
			}
		}
		if !found {
			t.Fatalf("%s not found", operation)
		}
	}
	for name := range responseNotes {
		if _, ok := routeQueryParams[name]; !ok {
			t.Fatalf("responseNotes names unknown operation %s", name)
		}
	}
}

// Section 6: a host whose sites Apache serves shows "nginx missing". The
// assistant must not read that as "no web server" and install nginx beside
// Apache, which would fight it for ports 80/443.
func TestWebsiteListingRefusesNginxBesideApache(t *testing.T) {
	_, _, err := readWebsiteListing("nginx\tmissing\tunknown\t\napache\tapache2\tactive\t3\n", "a.example.com")
	if err == nil || !strings.Contains(err.Error(), "Apache (apache2)") {
		t.Fatalf("apache host: %v", err)
	}
	exists, install, err := readWebsiteListing("site\ta.example.com\t1\t80\t/var/www/a\t\tserver-panel-a.conf\nnginx\tinstalled\tactive\t\napache\thttpd\tactive\t0\n", "a.example.com")
	if err != nil || !exists || install {
		t.Fatalf("nginx beside apache: %v %v %v", exists, install, err)
	}
	if _, install, err := readWebsiteListing("nginx\tmissing\tinactive\t\n", "b.example.com"); err != nil || !install {
		t.Fatalf("plain host: %v %v", install, err)
	}
}
