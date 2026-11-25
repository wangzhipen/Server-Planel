// Command panel-authz-matrix checks a running panel's authorization role by
// role and endpoint by endpoint. It signs in as an admin, creates throwaway
// accounts (two members, a read-only account and an auditor) and hosts with
// view, operate and manage grants, then:
//
//  1. calls every route of the API contract as each account and compares
//     the answer with the role rules in policy.go (refused or let through);
//  2. plants "canary" strings in records owned by the admin and by one
//     member (credentials, snippets, prompts, memory, API tokens, alert rules,
//     conversations, a host nobody else may see) and fails when any GET
//     answer to another account contains them;
//  3. has the second member read, change and delete the first member's
//     records by id, and create records on a host it cannot see.
//
// Run it against a disposable panel only: it creates accounts and hosts.
// scripts/pg-smoke.sh runs it in CI:
//
//	PANEL_AUTHZ_BASE_URL=http://127.0.0.1:18084 PANEL_AUTHZ_USER=admin \
//	PANEL_AUTHZ_PASSWORD=... go run ./cmd/panel-authz-matrix
//
// Known, reviewed deviations from the role rules are listed in
// exceptions.txt with the reason.
package main

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"

	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

//go:embed exceptions.txt
var exceptionsText string

func main() {
	base := flag.String("base", os.Getenv("PANEL_AUTHZ_BASE_URL"), "panel address, e.g. http://127.0.0.1:18084")
	user := flag.String("user", os.Getenv("PANEL_AUTHZ_USER"), "admin user name")
	report := flag.String("report", "build/authz-matrix.json", "where to write the full result")
	verbose := flag.Bool("v", false, "print every call")
	flag.Parse()
	password := os.Getenv("PANEL_AUTHZ_PASSWORD")
	if *base == "" || *user == "" || password == "" {
		fmt.Fprintln(os.Stderr, "set PANEL_AUTHZ_BASE_URL, PANEL_AUTHZ_USER and PANEL_AUTHZ_PASSWORD (or -base/-user)")
		os.Exit(2)
	}
	run := &runner{base: strings.TrimRight(*base, "/"), verbose: *verbose, exceptions: parseExceptions(exceptionsText)}
	if err := run.main(*user, password); err != nil {
		fmt.Fprintln(os.Stderr, "authz matrix:", err)
		os.Exit(1)
	}
	if err := run.writeReport(*report); err != nil {
		fmt.Fprintln(os.Stderr, "authz matrix: report:", err)
	}
	if len(run.failures) > 0 {
		fmt.Printf("\n%d authorization problems:\n", len(run.failures))
		for _, failure := range run.failures {
			fmt.Println("FAIL", failure)
		}
		os.Exit(1)
	}
	fmt.Println("authorization matrix passed")
}

type client struct {
	name string
	role string
	id   string
	base string
	http *http.Client
}

func (c *client) call(method, path string, body any) (int, []byte, error) {
	var reader io.Reader
	if method != http.MethodGet && method != http.MethodHead {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if reader != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	return response.StatusCode, data, nil
}

// json calls and decodes a 2xx answer.
func (c *client) json(method, path string, body, out any) error {
	status, data, err := c.call(method, path, body)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return fmt.Errorf("%s %s as %s: HTTP %d: %s", method, path, c.name, status, clip(data, 300))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func signIn(base, name, password string) (*client, error) {
	jar, _ := cookiejar.New(nil)
	httpClient := &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,
		// The sign-in answers with a redirect; the session cookie is on it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: nil},
	}
	form := url.Values{"username": {name}, "password": {password}}
	request, _ := http.NewRequest(http.MethodPost, base+"/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", base)
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	response.Body.Close()
	if response.StatusCode >= 400 {
		return nil, fmt.Errorf("sign-in as %s: HTTP %d", name, response.StatusCode)
	}
	parsed, _ := url.Parse(base)
	if len(jar.Cookies(parsed)) == 0 {
		return nil, fmt.Errorf("sign-in as %s set no session cookie", name)
	}
	return &client{name: name, base: base, http: httpClient}, nil
}

type result struct {
	Scenario string `json:"scenario"`
	Method   string `json:"method"`
	Path     string `json:"path"`
	Status   int    `json:"status"`
	Expected string `json:"expected"`
	Outcome  string `json:"outcome"`
	Note     string `json:"note,omitempty"`
}

type runner struct {
	base       string
	verbose    bool
	exceptions []exception
	results    []result
	failures   []string
	stamp      string

	admin, memberA, memberB, readOnly, auditor    *client
	hostView, hostOperate, hostManage, hostHidden string
	canaries                                      map[string]string // canary text -> what it marks
}

func (r *runner) fail(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func randomHex(n int) string {
	buffer := make([]byte, n)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (r *runner) main(adminName, adminPassword string) error {
	r.stamp = randomHex(4)
	r.canaries = map[string]string{}
	var err error
	if r.admin, err = signIn(r.base, adminName, adminPassword); err != nil {
		return err
	}
	r.admin.role = "admin"
	if err := r.setUp(); err != nil {
		return fmt.Errorf("set-up: %w", err)
	}
	r.plantCanaries()
	r.matrix()
	r.ownership()
	r.hostInBody()
	r.canaryScan()
	return nil
}

// setUp makes the accounts, hosts and grants the scenarios need.
func (r *runner) setUp() error {
	password := "Authz-" + randomHex(12) + "!a1"
	accounts := []struct {
		target **client
		label  string
		role   string
	}{
		{&r.memberA, "member-a", "member"},
		{&r.memberB, "member-b", "member"},
		{&r.readOnly, "readonly", "readonly"},
		{&r.auditor, "auditor", "auditor"},
	}
	for _, account := range accounts {
		name := "authz-" + account.label + "-" + r.stamp
		var created struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		if err := r.admin.json(http.MethodPost, "/api/v8/users", map[string]any{"username": name, "password": password, "role": account.role}, &created); err != nil {
			return err
		}
		signed, err := signIn(r.base, name, password)
		if err != nil {
			return err
		}
		signed.role, signed.id, signed.name = account.role, created.User.ID, account.label
		*account.target = signed
	}
	hosts := []struct {
		target *string
		label  string
	}{
		{&r.hostView, "view"}, {&r.hostOperate, "operate"}, {&r.hostManage, "manage"}, {&r.hostHidden, "hidden"},
	}
	for index, host := range hosts {
		name := "authz-host-" + host.label + "-" + r.stamp
		if host.label == "hidden" {
			// Nobody but the admin may see this host: its name and
			// address are canaries.
			name = "authzcanaryhost" + r.stamp
		}
		address := fmt.Sprintf("198.51.100.%d", 200+index)
		var created struct {
			Host struct {
				ID string `json:"id"`
			} `json:"host"`
		}
		if err := r.admin.json(http.MethodPost, "/api/v8/hosts", map[string]any{
			"name": name, "address": address, "connectionMode": "agent", "os": "linux",
			"environment": "production", "monitorType": "agent", "sshPort": 22, "rdpPort": 3389, "credentialId": "",
		}, &created); err != nil {
			return err
		}
		*host.target = created.Host.ID
		if host.label == "hidden" {
			r.canaries[name] = "admin: host nobody was granted (name)"
			r.canaries[created.Host.ID] = "admin: host nobody was granted (id)"
		}
	}
	grants := []struct {
		account *client
		host    string
		level   string
	}{
		{r.memberA, r.hostView, "view"},
		{r.memberA, r.hostOperate, "operate"},
		{r.memberA, r.hostManage, "manage"},
		{r.readOnly, r.hostView, "view"},
	}
	for _, grant := range grants {
		if err := r.admin.json(http.MethodPost, "/api/v8/users/"+url.PathEscape(grant.account.id)+"/hosts", map[string]any{"hostId": grant.host, "level": grant.level}, nil); err != nil {
			return err
		}
	}
	return nil
}

// owned is a record one account made, reachable by id.
type owned struct {
	kind, id, canary string
	// family is the contract path of the record, e.g.
	// /api/v8/ai/conversations/{conversationId}: every contract route
	// at or below it is tried with the record's id.
	family string
	// list answers with the owner's records (to check it is still there).
	list string
	// create and body make the record; a create that takes an id is also
	// tried with the other account's id (an "upsert" must not overwrite).
	create  string
	body    map[string]any
	takesID bool
}

// kinds are the owner-scoped records the ownership check makes. Each
// carries the canary text so a leak shows up in any answer.
func kinds(canary, hostID string) []owned {
	out := []owned{
		{kind: "credential", family: "/api/v8/credentials/{credentialId}", list: "/api/v8/credentials", create: "/api/v8/credentials", takesID: true,
			body: map[string]any{"username": canary, "password": "pw-" + randomHex(6)}},
		{kind: "terminal snippet", family: "/api/v8/terminal/snippets/{snippetId}", list: "/api/v8/terminal/snippets", create: "/api/v8/terminal/snippets", takesID: true,
			body: map[string]any{"title": canary, "command": "echo " + canary}},
		{kind: "AI prompt", family: "/api/v8/ai/prompts/{promptId}", list: "/api/v8/ai/prompts", create: "/api/v8/ai/prompts", takesID: true,
			body: map[string]any{"title": canary, "body": canary}},
		{kind: "AI memory", family: "/api/v8/ai/memory/{memoryId}", list: "/api/v8/ai/memory", create: "/api/v8/ai/memory",
			body: map[string]any{"key": canary, "content": canary}},
		{kind: "API token", family: "/api/v8/account/api-tokens/{tokenId}", list: "/api/v8/account/api-tokens", create: "/api/v8/account/api-tokens",
			body: map[string]any{"name": canary, "readOnly": true, "days": 1}},
		{kind: "AI conversation", family: "/api/v8/ai/conversations/{conversationId}", list: "/api/v8/ai/conversations", create: "/api/v8/ai/conversations",
			body: map[string]any{"title": canary}},
	}
	if hostID != "" {
		out = append(out, owned{kind: "alert rule", family: "/api/v8/alert-center/rules/{ruleId}", list: "/api/v8/alert-center/rules", create: "/api/v8/alert-center/rules", takesID: true,
			body: map[string]any{"name": canary, "hostId": hostID, "metric": "cpu_percent", "operator": ">", "threshold": 99, "severity": "warning",
				"durationSeconds": 60, "recoveryDurationSeconds": 60, "cooldownSeconds": 300, "enabled": false}})
	}
	return out
}

func (r *runner) create(account *client, canary, hostID string) []owned {
	out := []owned{}
	for _, item := range kinds(canary, hostID) {
		var answer map[string]any
		if err := account.json(http.MethodPost, item.create, item.body, &answer); err != nil {
			fmt.Printf("note: could not create %s as %s (left out): %v\n", item.kind, account.name, err)
			continue
		}
		item.id = findID(answer)
		if item.id == "" {
			fmt.Printf("note: %s created as %s has no id in its answer (left out): %s\n", item.kind, account.name, clip(mustJSON(answer), 200))
			continue
		}
		item.canary = canary
		out = append(out, item)
	}
	return out
}

// findID takes the id of the one object in a create answer
// ({"success":true,"credential":{"id":...}}).
func findID(answer map[string]any) string {
	if id, ok := answer["id"].(string); ok {
		return id
	}
	for key, value := range answer {
		if object, ok := value.(map[string]any); ok && key != "guard" {
			if id, ok := object["id"].(string); ok && id != "" {
				return id
			}
		}
	}
	return ""
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func dig(value map[string]any, path []string) string {
	var current any = value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	text, _ := current.(string)
	return text
}

var adminRecords, memberRecords []owned

func (r *runner) plantCanaries() {
	adminCanary := "authzcanaryadmin" + r.stamp
	memberCanary := "authzcanarymembera" + r.stamp
	r.canaries[adminCanary] = "admin's own records"
	r.canaries[memberCanary] = "member-a's own records"
	adminRecords = r.create(r.admin, adminCanary, r.hostHidden)
	memberRecords = r.create(r.memberA, memberCanary, r.hostOperate)
	fmt.Printf("== canaries planted: %d admin records, %d member-a records\n", len(adminRecords), len(memberRecords))
}

// scenario is one account calling with one host in place of {hostId}.
type scenario struct {
	name    string
	account func(*runner) *client
	host    func(*runner) string
	// hostOnly limits a scenario to host-access routes.
	hostOnly bool
	level    string // the account's grant on host ("" = none)
}

var scenarios = []scenario{
	{name: "member-no-grant", account: func(r *runner) *client { return r.memberB }, host: func(r *runner) string { return r.hostHidden }},
	{name: "readonly", account: func(r *runner) *client { return r.readOnly }, host: func(r *runner) string { return r.hostView }, level: "view"},
	{name: "auditor", account: func(r *runner) *client { return r.auditor }, host: func(r *runner) string { return r.hostHidden }},
	{name: "member-view", account: func(r *runner) *client { return r.memberA }, host: func(r *runner) string { return r.hostView }, hostOnly: true, level: "view"},
	{name: "member-operate", account: func(r *runner) *client { return r.memberA }, host: func(r *runner) string { return r.hostOperate }, hostOnly: true, level: "operate"},
}

const missingID = "authz-missing-0"

// fill puts the host into {hostId} and a missing id into every other
// parameter.
func fill(path, hostID string) (string, bool) {
	other := false
	parts := strings.Split(path, "/")
	for index, part := range parts {
		if strings.HasPrefix(part, "{") {
			if part == "{hostId}" {
				parts[index] = url.PathEscape(hostID)
			} else {
				parts[index] = missingID
				other = true
			}
		}
	}
	return strings.Join(parts, "/"), other
}

func (r *runner) matrix() {
	routes := generated.Routes()
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Path == routes[j].Path {
			return routes[i].Method < routes[j].Method
		}
		return routes[i].Path < routes[j].Path
	})
	for _, item := range scenarios {
		account := item.account(r)
		hostID := item.host(r)
		refused, passed, skipped, unexpected := 0, 0, 0, 0
		for _, route := range routes {
			if item.hostOnly && route.Permission != "host-access" {
				continue
			}
			expected := expectation(item, route)
			path, otherParams := fill(route.Path, hostID)
			read := route.Method == http.MethodGet || route.Method == http.MethodHead
			// A write is only sent when the rules say it is refused, or it
			// names a record that does not exist: a write the rules let
			// through could otherwise really change the test panel.
			if !read && expected != expectRefused && !otherParams {
				skipped++
				continue
			}
			if route.Permission == "host-access" && !strings.Contains(route.Path, "{hostId}") {
				if read {
					path += "?hostId=" + url.QueryEscape(hostID)
				}
			}
			body := map[string]any{}
			if !read {
				body["hostId"] = hostID
			}
			status, data, err := account.call(route.Method, path, body)
			if err != nil {
				r.fail("%s %s %s: %v", item.name, route.Method, route.Path, err)
				continue
			}
			outcome := classify(status, data)
			res := result{Scenario: item.name, Method: route.Method, Path: route.Path, Status: status, Expected: expected, Outcome: outcome}
			if read && status >= 200 && status < 300 {
				r.scan(item.name, route.Method+" "+route.Path, data)
			}
			mismatch := (expected == expectRefused && outcome != "refused") || (expected == expectPassed && outcome == "refused")
			if mismatch {
				if reason, ok := r.excepted(item.name, route.Method, route.Path); ok {
					res.Note = "exception: " + reason
				} else {
					unexpected++
					r.fail("%s %s %s: expected %s, got HTTP %d %s", item.name, route.Method, route.Path, expected, status, clip(data, 160))
				}
			}
			if outcome == "refused" {
				refused++
			} else {
				passed++
			}
			if r.verbose {
				fmt.Printf("%-16s %3d %-8s %-6s %s\n", item.name, status, expected, route.Method, route.Path)
			}
			r.results = append(r.results, res)
		}
		fmt.Printf("== %-16s refused %4d, let through %4d, writes not sent %4d, problems %d\n", item.name, refused, passed, skipped, unexpected)
	}
}

// classify reads an answer as refused (the account may not do this) or
// let through (anything else: done, not found, bad input, switched off).
// A REAUTH_REQUIRED answer comes after the permission check passed.
func classify(status int, data []byte) string {
	if status == http.StatusUnauthorized {
		return "refused"
	}
	if status == http.StatusForbidden {
		var body struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(data, &body)
		if body.Code == "REAUTH_REQUIRED" {
			return "passed"
		}
		return "refused"
	}
	return "passed"
}

// ownership: member-b calls every route of each of member-a's records
// with its real id, and tries to overwrite it through a create that takes
// an id. Reads must not show it; writes must leave it as it was.
func (r *runner) ownership() {
	fmt.Println("== another member's records by id")
	routes := generated.Routes()
	calls := 0
	for _, item := range memberRecords {
		for _, route := range routes {
			if route.Path != item.family && !strings.HasPrefix(route.Path, item.family+"/") {
				continue
			}
			path := strings.Replace(route.Path, item.family, strings.SplitN(item.family, "{", 2)[0]+url.PathEscape(item.id), 1)
			path, _ = fill(path, r.hostHidden)
			calls++
			status, data, err := r.memberB.call(route.Method, path, map[string]any{})
			if err != nil {
				r.fail("ownership %s %s: %v", route.Method, route.Path, err)
				continue
			}
			res := result{Scenario: "member-other-owner", Method: route.Method, Path: route.Path, Status: status, Expected: expectRefused, Outcome: classify(status, data)}
			bad := ""
			if status >= 200 && status < 300 && strings.Contains(string(data), item.canary) {
				bad = "shows it"
			}
			if route.Method != http.MethodGet && !r.stillThere(item) {
				bad = "changed or removed it"
			}
			if bad != "" {
				if reason, ok := r.excepted("member-other-owner", route.Method, route.Path); ok {
					res.Note = "exception: " + reason
				} else {
					r.fail("member-b %s %s of member-a: %s %s answered %d", bad, item.kind, route.Method, route.Path, status)
				}
			}
			r.results = append(r.results, res)
		}
		if item.takesID {
			calls++
			body := map[string]any{}
			for key, value := range item.body {
				body[key] = value
			}
			for key, value := range body {
				if text, ok := value.(string); ok && key != "hostId" {
					body[key] = strings.ReplaceAll(text, item.canary, "overwritten")
				}
			}
			body["id"] = item.id
			status, data, err := r.memberB.call(http.MethodPost, item.create, body)
			if err == nil && !r.stillThere(item) {
				r.fail("member-b overwrote member-a's %s by creating one with its id: POST %s answered %d %s", item.kind, item.create, status, clip(data, 120))
			}
		}
	}
	for _, item := range memberRecords {
		if !r.stillThere(item) {
			r.fail("member-a's %s %s is gone or changed after member-b's attempts", item.kind, item.id)
		}
	}
	fmt.Printf("   %d calls on %d records\n", calls, len(memberRecords))
}

// stillThere asks member-a whether its record is still in its list with
// the canary text.
func (r *runner) stillThere(item owned) bool {
	status, data, err := r.memberA.call(http.MethodGet, item.list, nil)
	return err == nil && status >= 200 && status < 300 && strings.Contains(string(data), item.id) && strings.Contains(string(data), item.canary)
}

// hostInBody: member-b names a host it cannot see in the body of a create.
func (r *runner) hostInBody() {
	fmt.Println("== a host the caller cannot see, named in a request body")
	hidden := r.hostHidden
	canary := "authzcanarymemberb" + r.stamp
	attempts := []struct {
		label, path string
		body        map[string]any
	}{
		{"alert rule", "/api/v8/alert-center/rules", map[string]any{"name": canary, "hostId": hidden, "metric": "cpu_percent", "operator": ">", "threshold": 99, "severity": "warning", "durationSeconds": 60, "recoveryDurationSeconds": 60, "cooldownSeconds": 300, "enabled": false}},
		{"AI conversation", "/api/v8/ai/conversations", map[string]any{"title": canary, "hostId": hidden}},
		{"AI memory", "/api/v8/ai/memory", map[string]any{"key": canary, "content": canary, "hostId": hidden}},
		{"transfer", "/api/v8/transfers", map[string]any{"sourceType": "host", "sourceHostId": hidden, "sourcePath": "/etc/hostname", "destinationType": "host", "destinationHostId": r.hostOperate, "destinationPath": "/tmp/authz"}},
		{"transfer (to)", "/api/v8/transfers", map[string]any{"sourceType": "host", "sourceHostId": r.hostOperate, "sourcePath": "/etc/hostname", "destinationType": "host", "destinationHostId": hidden, "destinationPath": "/tmp/authz"}},
		{"backup preflight", "/api/v8/backups/preflight", map[string]any{"source": map[string]any{"type": "files", "hostId": hidden, "paths": []string{"/etc"}}}},
		{"backup policy", "/api/v8/backups/policies", map[string]any{"name": canary, "source": map[string]any{"type": "files", "hostId": hidden, "paths": []string{"/etc"}}, "storageId": "local", "schedule": "daily", "cron": "0 3 * * *", "retentionCount": 3, "maxAgeDays": 7, "enabled": false}},
		{"AI draft", "/api/v8/ai/draft", map[string]any{"hostId": hidden, "prompt": "hostname"}},
	}
	for _, attempt := range attempts {
		status, data, err := r.memberB.call(http.MethodPost, attempt.path, attempt.body)
		if err != nil {
			r.fail("host in body %s: %v", attempt.label, err)
			continue
		}
		res := result{Scenario: "member-hidden-host-body", Method: http.MethodPost, Path: attempt.path, Status: status, Expected: expectRefused, Outcome: classify(status, data)}
		// A check that answers 200 with success false (a preflight that
		// reports BLOCKED) refused it too.
		var answer struct {
			Success *bool `json:"success"`
		}
		_ = json.Unmarshal(data, &answer)
		if status >= 200 && status < 300 && (answer.Success == nil || *answer.Success) {
			if reason, ok := r.excepted("member-hidden-host-body", http.MethodPost, attempt.path); ok {
				res.Note = "exception: " + reason
			} else {
				r.fail("member-b created a %s on a host it cannot see: POST %s answered %d: %s", attempt.label, attempt.path, status, clip(data, 200))
			}
		}
		r.results = append(r.results, res)
	}
}

// scan remembers which answers carried which canary.
var leaks = map[string]map[string]string{}

func (r *runner) scan(scenarioName, call string, data []byte) {
	text := string(data)
	for canary, what := range r.canaries {
		if !strings.Contains(text, canary) {
			continue
		}
		// member-a's own records are fine for member-a; member-a is not
		// a scanned scenario except on its hosts.
		if strings.HasPrefix(scenarioName, "member-view") || strings.HasPrefix(scenarioName, "member-operate") {
			if strings.HasPrefix(what, "member-a") {
				continue
			}
		}
		if leaks[scenarioName] == nil {
			leaks[scenarioName] = map[string]string{}
		}
		leaks[scenarioName][call] = what
	}
}

func (r *runner) canaryScan() {
	fmt.Println("== canary leaks in other accounts' answers")
	count := 0
	names := make([]string, 0, len(leaks))
	for name := range leaks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		calls := make([]string, 0, len(leaks[name]))
		for call := range leaks[name] {
			calls = append(calls, call)
		}
		sort.Strings(calls)
		for _, call := range calls {
			method, path, _ := strings.Cut(call, " ")
			if reason, ok := r.excepted(name+"-leak", method, path); ok {
				r.results = append(r.results, result{Scenario: name + "-leak", Method: method, Path: path, Expected: "no canary", Outcome: "canary", Note: "exception: " + reason})
				continue
			}
			count++
			r.fail("%s: %s shows %s", name, call, leaks[name][call])
		}
	}
	fmt.Printf("   %d leaks\n", count)
}

func (r *runner) writeReport(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]any{"results": r.results, "failures": r.failures}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func clip(data []byte, limit int) string {
	text := strings.Join(strings.Fields(string(data)), " ")
	if len(text) > limit {
		return text[:limit] + "…"
	}
	return text
}

type exception struct {
	scenario, method, path, reason string
}

func parseExceptions(text string) []exception {
	out := []exception{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		spec, reason, _ := strings.Cut(line, "#")
		fields := strings.Fields(spec)
		if len(fields) != 3 {
			continue
		}
		out = append(out, exception{scenario: fields[0], method: fields[1], path: fields[2], reason: strings.TrimSpace(reason)})
	}
	return out
}

func (r *runner) excepted(scenarioName, method, path string) (string, bool) {
	for _, item := range r.exceptions {
		if (item.scenario == "*" || item.scenario == scenarioName) && (item.method == "*" || item.method == method) && matchPath(item.path, path) {
			if item.reason == "" {
				return "", true
			}
			return item.reason, true
		}
	}
	return "", false
}

// matchPath matches a contract path against a pattern where a trailing
// "/*" covers everything below.
func matchPath(pattern, path string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "/*"); ok {
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	return pattern == path
}
