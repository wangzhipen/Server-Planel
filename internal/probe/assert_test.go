package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONPath(t *testing.T) {
	var document any
	_ = json.Unmarshal([]byte(`{"data":{"items":[{"id":7,"ok":true},{"id":8}]},"name":"x","list":[[1,2]]}`), &document)
	cases := map[string]string{"data.items[0].id": "7", "$.data.items[1].id": "8", "data.items.#": "2", "data.items[0].ok": "true", "name": "x", "list[0][1]": "2"}
	for path, want := range cases {
		value, ok := jsonValue(document, path)
		if !ok || textOf(value) != want {
			t.Fatalf("%s = %v %v", path, value, ok)
		}
	}
	for _, path := range []string{"data.items[5]", "missing", "name.deeper"} {
		if _, ok := jsonValue(document, path); ok {
			t.Fatalf("%s found", path)
		}
	}
}

func TestAssertions(t *testing.T) {
	got := &answer{body: []byte(`{"status":"ok","count":12}`), header: http.Header{"Content-Type": {"application/json"}}, totalMs: 120}
	pass := []Assertion{{Source: "json", Path: "status", Op: "eq", Value: "ok"}, {Source: "json", Path: "count", Op: "gt", Value: "10"}, {Source: "header", Path: "content-type", Op: "contains", Value: "json"}, {Source: "time", Op: "lt", Value: "500"}, {Source: "json", Path: "error", Op: "absent"}, {Source: "body", Op: "regex", Value: `"count":\d+`}}
	if failure := got.check(pass); failure != "" {
		t.Fatal(failure)
	}
	for _, item := range []Assertion{{Source: "json", Path: "status", Op: "ne", Value: "ok"}, {Source: "json", Path: "count", Op: "lt", Value: "5"}, {Source: "time", Op: "lt", Value: "100"}, {Source: "json", Path: "error", Op: "exists"}} {
		if got.check([]Assertion{item}) == "" {
			t.Fatalf("%+v passed", item)
		}
	}
	if !strings.Contains((&answer{body: []byte("<html>")}).check([]Assertion{{Source: "json", Path: "a", Op: "exists"}}), "JSON") {
		t.Fatal("non-JSON body not reported")
	}
	if _, err := normalizeAssertions([]Assertion{{Source: "json", Op: "eq"}}); err == nil {
		t.Fatal("json without path accepted")
	}
	if _, err := normalizeAssertions([]Assertion{{Source: "body", Op: "regex", Value: "("}}); err == nil {
		t.Fatal("bad regex accepted")
	}
	if _, err := normalizeAssertions([]Assertion{{Source: "json", Path: "a", Op: "gt", Value: "x"}}); err == nil {
		t.Fatal("non-number gt accepted")
	}
}

func TestMultiStepAPICheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Header().Set("X-Session", "s1")
			_, _ = w.Write([]byte(`{"token":"tk 9"}`))
		case "/orders":
			if r.Header.Get("Authorization") != "Bearer tk 9" || r.URL.Query().Get("s") != "s1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"orders":[{"id":1}]}`))
		}
	}))
	defer server.Close()
	service := newTestService(t)
	run := func(spec Spec) Result {
		spec.AllowPrivate = true
		normal, err := spec.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		return service.runPanel(context.Background(), normal)
	}
	login := Step{Name: "login", Method: "POST", URL: server.URL + "/login", Body: `{"user":"a"}`, Assertions: []Assertion{{Source: "json", Path: "token", Op: "exists"}}, Extract: []Extract{{Name: "token", Source: "json", Path: "token"}, {Name: "session", Source: "header", Path: "X-Session"}}}
	spec := Spec{Kind: "http", Target: server.URL + "/orders?s={{session}}", Headers: []string{"Authorization: Bearer {{token}}"}, Steps: []Step{login}, Assertions: []Assertion{{Source: "json", Path: "orders.#", Op: "gt", Value: "0"}}}
	result := run(spec)
	if !result.OK {
		t.Fatalf("multi-step: %+v", result)
	}
	if steps, _ := result.Detail["steps"].([]StepResult); len(steps) != 1 || steps[0].Code != 200 {
		t.Fatalf("steps detail %+v", result.Detail)
	}
	login.Extract = []Extract{{Name: "token", Source: "json", Path: "missing"}}
	spec.Steps = []Step{login}
	if result := run(spec); result.OK || !strings.Contains(result.Error, "login") {
		t.Fatalf("failed step: %+v", result)
	}
	// Without the token the call is refused.
	spec.Steps = nil
	if result := run(spec); result.OK || result.Code != 401 {
		t.Fatalf("no token: %+v", result)
	}
	check, err := Check{Spec: Spec{Kind: "http", Target: server.URL, AllowPrivate: true, Steps: []Step{{URL: server.URL + "/login"}}}, Nodes: []string{"host-1", PanelNode}}.normalize()
	if err != nil || len(check.Nodes) != 1 || check.Nodes[0] != PanelNode {
		t.Fatalf("multi-step nodes %+v %v", check.Nodes, err)
	}
}

func TestHostScriptSendsAnswerForAssertions(t *testing.T) {
	script := hostScript(Spec{Kind: "http", Target: "https://example.com/", Method: "GET", Timeout: 5, Assertions: []Assertion{{Source: "json", Path: "a", Op: "exists"}}})
	if !strings.Contains(script, "__BODY__") || !strings.Contains(script, `-D "$B.h"`) {
		t.Fatal(script)
	}
	header := parseHeaderDump("HTTP/1.1 301 Moved\r\nLocation: /x\r\n\r\nHTTP/2 200\r\nContent-Type: application/json\r\n")
	if header.Get("Location") != "" || header.Get("Content-Type") != "application/json" {
		t.Fatalf("%v", header)
	}
}
