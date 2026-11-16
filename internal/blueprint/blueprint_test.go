package blueprint

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// fakePanel answers the routes the steps call and keeps what exists.
type fakePanel struct {
	mu      sync.Mutex
	calls   []string
	objects map[string]bool // "site:x", "db:x", "user:x", "policy:p1", "probe:c1", "cred:k1", "cert:c1", "app:x", "market:x"
	fail    map[string]string
	seq     int
	probeOn bool // a probe was auto-added for a new site
}

func newFake() *fakePanel {
	return &fakePanel{objects: map[string]bool{}, fail: map[string]string{}}
}

func (f *fakePanel) id(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s%d", prefix, f.seq)
}

func (f *fakePanel) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objects[key]
}

func (f *fakePanel) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for key, present := range f.objects {
		if present {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

func (f *fakePanel) call(_ context.Context, method, path string, body any) (Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	input, _ := body.(map[string]any)
	key := method + " " + path
	if action, ok := input["action"].(string); ok {
		key += " " + action
	}
	f.calls = append(f.calls, method+" "+path)
	for prefix, message := range f.fail {
		if strings.HasPrefix(key, prefix) {
			return Response{Status: 400, Body: map[string]any{"success": false, "message": message}}, nil
		}
	}
	ok := func(extra map[string]any) (Response, error) {
		out := map[string]any{"success": true}
		for name, value := range extra {
			out[name] = value
		}
		return Response{Status: 200, Body: out}, nil
	}
	str := func(name string) string { value, _ := input[name].(string); return value }
	switch {
	case strings.HasSuffix(path, "/operations/website"):
		domain := str("domain")
		switch str("action") {
		case "create":
			f.objects["site:"+domain] = true
			f.probeOn = true
		case "delete":
			delete(f.objects, "site:"+domain)
		case "list":
			lines := []string{}
			for name := range f.objects {
				if strings.HasPrefix(name, "site:") {
					lines = append(lines, "site\t"+strings.TrimPrefix(name, "site:")+"\t1\t80")
				}
			}
			return ok(map[string]any{"result": map[string]any{"status": "completed", "output": strings.Join(lines, "\n")}})
		}
		return ok(map[string]any{"result": map[string]any{"status": "completed", "output": ""}})
	case path == "/api/v8/software/tasks" && method == "POST":
		return ok(map[string]any{"task": map[string]any{"id": f.id("sw")}})
	case strings.HasPrefix(path, "/api/v8/software/tasks/") || strings.HasPrefix(path, "/api/v8/tasks/"):
		return ok(map[string]any{"task": map[string]any{"status": "success"}})
	case path == "/api/v8/backups/policies" && method == "POST":
		id := f.id("p")
		f.objects["policy:"+id] = true
		return ok(map[string]any{"policy": map[string]any{"id": id}})
	case strings.HasPrefix(path, "/api/v8/backups/policies/") && method == "DELETE":
		delete(f.objects, "policy:"+strings.TrimPrefix(path, "/api/v8/backups/policies/"))
		return ok(nil)
	case path == "/api/v8/backups/artifacts":
		return ok(map[string]any{"task": map[string]any{"id": f.id("t")}})
	case path == "/api/v8/probe/checks" && method == "GET":
		checks := []any{}
		for name := range f.objects {
			if strings.HasPrefix(name, "probe:") {
				checks = append(checks, map[string]any{"id": strings.TrimPrefix(name, "probe:"), "site": "auto"})
			}
		}
		return ok(map[string]any{"checks": checks})
	case path == "/api/v8/probe/checks" && method == "POST":
		id := f.id("c")
		f.objects["probe:"+id] = true
		return ok(map[string]any{"check": map[string]any{"id": id}})
	case strings.HasPrefix(path, "/api/v8/probe/checks/") && method == "DELETE":
		delete(f.objects, "probe:"+strings.TrimPrefix(path, "/api/v8/probe/checks/"))
		return ok(nil)
	case path == "/api/v8/site-ssl/request":
		id := f.id("cert")
		f.objects["cert:"+id] = true
		return ok(map[string]any{"cert": map[string]any{"id": id, "notAfter": "2027-02-14"}})
	case path == "/api/v8/site-ssl/remove":
		delete(f.objects, "cert:"+str("id"))
		return ok(nil)
	case path == "/api/v8/site-ssl/settings/save":
		return ok(nil)
	case strings.HasSuffix(path, "/database/databases") && method == "POST":
		f.objects["db:"+str("database")] = true
		return ok(nil)
	case strings.Contains(path, "/database/databases/") && method == "DELETE":
		name := path[strings.LastIndex(path, "/")+1:]
		if !f.objects["db:"+name] {
			return Response{Status: 404, Body: map[string]any{"success": false, "message": "database not found"}}, nil
		}
		delete(f.objects, "db:"+name)
		return ok(nil)
	case strings.HasSuffix(path, "/database/users") && method == "POST":
		if _, has := input["password"]; !has {
			return Response{Status: 400, Body: map[string]any{"success": false, "message": "no password"}}, nil
		}
		f.objects["user:"+str("user")] = true
		return ok(nil)
	case strings.Contains(path, "/database/users/") && method == "DELETE":
		delete(f.objects, "user:"+path[strings.LastIndex(path, "/")+1:])
		return ok(nil)
	case path == "/api/v8/credentials" && method == "POST":
		id := f.id("k")
		f.objects["cred:"+id] = true
		return ok(map[string]any{"credential": map[string]any{"id": id}})
	case strings.HasPrefix(path, "/api/v8/credentials/") && method == "DELETE":
		delete(f.objects, "cred:"+strings.TrimPrefix(path, "/api/v8/credentials/"))
		return ok(nil)
	case strings.HasSuffix(path, "/market/install"):
		f.objects["market:"+str("appId")] = true
		return ok(map[string]any{"task": map[string]any{"id": f.id("t")}})
	case strings.HasSuffix(path, "/market/uninstall"):
		delete(f.objects, "market:"+str("appId"))
		return ok(nil)
	case strings.HasSuffix(path, "/managed-apps") && method == "POST":
		f.objects["app:"+str("name")] = true
		return ok(nil)
	case strings.Contains(path, "/managed-apps/") && strings.HasSuffix(path, "/delete"):
		parts := strings.Split(path, "/")
		delete(f.objects, "app:"+parts[len(parts)-2])
		return ok(nil)
	}
	return Response{Status: 404, Body: map[string]any{"success": false, "message": "no route " + key}}, nil
}

func goodFacts() Facts {
	return Facts{Online: true, AccessFull: true, Admin: true, Linux: true, Supported: true, Nginx: "installed", Installed: map[string]bool{"nginx": true}, DBConnected: true, DBCred: "admin-cred", DBEngine: "mysql", DiskFreeMB: 50000, Resolves: true, PortOwners: map[int]string{80: "nginx", 443: "nginx", 3000: "node"}}
}

func newRunner(t *testing.T, fake *fakePanel, facts Facts) (*Runner, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	runner := &Runner{
		Catalog: Builtin(), Store: store, Wait: time.Millisecond,
		Facts:  func(context.Context, string, string, Values) (Facts, error) { return facts, nil },
		Caller: func(string, string) Caller { return fake.call },
	}
	return runner, store
}

var admin = Actor{ID: "u1", Admin: true}

func values(id string) Values {
	switch id {
	case "reverse-proxy":
		return Values{"domain": "app.example.com", "port": "3000"}
	case "project-app":
		return Values{"domain": "api.example.com", "name": "api", "runtime": "node", "dir": "/srv/api", "entry": "server.js", "port": "4000"}
	case "market-app":
		return Values{"domain": "gitea.example.com", "app": "gitea", "port": "3001"}
	case "database":
		return Values{"database": "shop"}
	}
	return Values{"domain": "blog.example.com"}
}

func finish(t *testing.T, runner *Runner, id string) Run {
	t.Helper()
	runner.Drain()
	run, err := runner.Store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestEveryBlueprintLintsAndResolves(t *testing.T) {
	all := Builtin().All()
	if len(all) != 7 {
		t.Fatalf("want exactly seven blueprints, got %d", len(all))
	}
	for _, blueprint := range all {
		if err := blueprint.Lint(); err != nil {
			t.Fatal(err)
		}
		if _, err := blueprint.Resolve(values(blueprint.ID)); err != nil {
			t.Fatalf("%s: %v", blueprint.ID, err)
		}
	}
	wp, _ := Builtin().Get("wordpress")
	resolved, _ := wp.Resolve(Values{"domain": "Blog.Example.com"})
	if resolved["root"] != "/var/www/blog.example.com" || resolved["database"] != "blog_example_com" || resolved["dbuser"] != "blog_example_com" {
		t.Fatalf("defaults: %+v", resolved)
	}
	if missing := wp.Missing(Values{}); len(missing) != 1 || missing[0].Name != "domain" {
		t.Fatalf("missing: %+v", missing)
	}
	for _, bad := range []Values{{"domain": "not a domain"}, {"domain": "a.com", "root": "/home/me/site"}, {"domain": "a.com", "root": "/var/www/../etc"}, {"domain": "a.com", "database": "drop table"}} {
		if _, err := wp.Resolve(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

// Every route a step calls is a route of the API contract, so the
// blueprints cannot drift from the code they drive.
func TestStepsCallContractRoutes(t *testing.T) {
	patterns := []*regexp.Regexp{}
	methods := []string{}
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, route := range generated.Routes() {
		parts := param.Split(route.Path, -1)
		for index := range parts {
			parts[index] = regexp.QuoteMeta(parts[index])
		}
		patterns = append(patterns, regexp.MustCompile("^"+strings.Join(parts, "[^/]+")+"$"))
		methods = append(methods, route.Method)
	}
	for _, blueprint := range Builtin().All() {
		fake := newFake()
		facts := goodFacts()
		facts.Installed = map[string]bool{}
		facts.Nginx = "missing"
		facts.Resolves = false
		runner, _ := newRunner(t, fake, facts)
		run, err := runner.Start(context.Background(), admin, blueprint.ID, "h1", values(blueprint.ID))
		if err != nil {
			t.Fatalf("%s: %v", blueprint.ID, err)
		}
		if got := finish(t, runner, run.ID); got.Status != RunSucceeded {
			t.Fatalf("%s: %s %s", blueprint.ID, got.Status, got.Error)
		}
		undone, _ := runner.Undo(context.Background(), admin, run.ID)
		finish(t, runner, undone.ID)
		for _, call := range fake.calls {
			parts := strings.SplitN(call, " ", 2)
			found := false
			for index, pattern := range patterns {
				if methods[index] == parts[0] && pattern.MatchString(parts[1]) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s calls %s, which is not in the API contract", blueprint.ID, call)
			}
		}
	}
}

func TestWordPressRunsAndDeliversWithoutThePassword(t *testing.T) {
	fake := newFake()
	runner, _ := newRunner(t, fake, goodFacts())
	run, err := runner.Start(context.Background(), admin, "wordpress", "h1", Values{"domain": "blog.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	run = finish(t, runner, run.ID)
	if run.Status != RunSucceeded || run.Progress() != 100 {
		t.Fatalf("%s %s %+v", run.Status, run.Error, run.Steps)
	}
	for _, want := range []string{"site:blog.example.com", "db:blog_example_com", "user:blog_example_com"} {
		if !fake.has(want) {
			t.Fatalf("missing %s in %v", want, fake.keys())
		}
	}
	sheet := fmt.Sprint(run.Sheet)
	for _, want := range []string{"https://blog.example.com/", "wp-admin", "blog_example_com", "/settings?tab=credentials", "/backups?policy="} {
		if !strings.Contains(sheet, want) {
			t.Fatalf("sheet lacks %q: %s", want, sheet)
		}
	}
	for key, value := range run.Out {
		if len(value) == 24 && !strings.Contains(key, ".") {
			t.Fatalf("output %s looks like a password", key)
		}
	}
	// The software that was there stays a skipped step.
	if run.Steps[0].Status != StepSkipped || run.Steps[0].Why == nil {
		t.Fatalf("nginx step: %+v", run.Steps[0])
	}
}

func TestFailureStopsAndUndoRemovesOnlyThisRunsObjects(t *testing.T) {
	fake := newFake()
	fake.objects["site:other.example.com"] = true
	fake.objects["db:legacy"] = true
	fake.fail["POST /api/v8/hosts/h1/operations/website app_wordpress"] = "the folder is not empty"
	runner, _ := newRunner(t, fake, goodFacts())
	run, _ := runner.Start(context.Background(), admin, "wordpress", "h1", Values{"domain": "blog.example.com"})
	run = finish(t, runner, run.ID)
	if run.Status != RunFailed || !strings.Contains(run.Error, "the folder is not empty") {
		t.Fatalf("%s %s", run.Status, run.Error)
	}
	for _, step := range run.Steps {
		if step.ID == "rewrite" && step.Status != StepPending {
			t.Fatalf("a step after the failure ran: %+v", step)
		}
	}
	undone, err := runner.Undo(context.Background(), admin, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	undone = finish(t, runner, undone.ID)
	if undone.Status != RunUndone {
		t.Fatalf("%s %s", undone.Status, undone.Error)
	}
	if got := fake.keys(); fmt.Sprint(got) != "[db:legacy site:other.example.com]" {
		t.Fatalf("left behind or removed too much: %v", got)
	}
	if _, err := runner.Undo(context.Background(), admin, run.ID); !errors.Is(err, ErrRunState) {
		t.Fatalf("second undo: %v", err)
	}
}

func TestRetryContinuesFromTheFailedStep(t *testing.T) {
	fake := newFake()
	fake.fail["POST /api/v8/backups/policies"] = "storage full"
	runner, _ := newRunner(t, fake, goodFacts())
	run, _ := runner.Start(context.Background(), admin, "static-site", "h1", Values{"domain": "www.example.com"})
	run = finish(t, runner, run.ID)
	if run.Status != RunFailed {
		t.Fatalf("%s", run.Status)
	}
	sites := strings.Count(strings.Join(fake.calls, "\n"), "operations/website")
	delete(fake.fail, "POST /api/v8/backups/policies")
	if _, err := runner.Retry(context.Background(), Actor{ID: "u2"}, run.ID); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("someone else retried: %v", err)
	}
	if _, err := runner.Retry(context.Background(), admin, run.ID); err != nil {
		t.Fatal(err)
	}
	run = finish(t, runner, run.ID)
	if run.Status != RunSucceeded {
		t.Fatalf("%s %s", run.Status, run.Error)
	}
	if again := strings.Count(strings.Join(fake.calls, "\n"), "operations/website"); again != sites {
		t.Fatalf("retry created the site again (%d → %d)", sites, again)
	}
	if _, err := runner.Retry(context.Background(), admin, run.ID); !errors.Is(err, ErrRunState) {
		t.Fatalf("retried a finished run: %v", err)
	}
}

func TestCertificateWaitsAndIsIssuedLater(t *testing.T) {
	fake := newFake()
	fake.fail["POST /api/v8/site-ssl/request"] = "domain does not resolve here"
	facts := goodFacts()
	facts.Resolves = false
	runner, _ := newRunner(t, fake, facts)
	plan, _ := runner.Plan(context.Background(), admin, "static-site", "h1", Values{"domain": "www.example.com"})
	warned := false
	for _, check := range plan.Checks {
		warned = warned || check.ID == "dns" && check.Level == Warn
	}
	if !warned || plan.Blocked {
		t.Fatalf("an unresolved domain should warn, not block: %+v", plan.Checks)
	}
	run, _ := runner.Start(context.Background(), admin, "static-site", "h1", Values{"domain": "www.example.com"})
	run = finish(t, runner, run.ID)
	if run.Status != RunSucceeded || run.Pending() != 1 || !fake.has("site:www.example.com") {
		t.Fatalf("%s pending=%d", run.Status, run.Pending())
	}
	if !strings.Contains(fmt.Sprint(run.Sheet), "http://www.example.com/") {
		t.Fatalf("the site is not on HTTP: %v", run.Sheet)
	}
	runner.Later(context.Background())
	if again, _ := runner.Store.Get(context.Background(), run.ID); again.Pending() != 1 {
		t.Fatal("issued while still failing")
	}
	delete(fake.fail, "POST /api/v8/site-ssl/request")
	runner.Later(context.Background())
	run, _ = runner.Store.Get(context.Background(), run.ID)
	if run.Pending() != 0 || !strings.Contains(fmt.Sprint(run.Sheet), "https://www.example.com/") {
		t.Fatalf("pending=%d sheet=%v", run.Pending(), run.Sheet)
	}
}

func TestChecksBlock(t *testing.T) {
	cases := map[string]func(*Facts){
		"offline":     func(f *Facts) { f.Online = false },
		"access":      func(f *Facts) { f.AccessFull = false },
		"windows":     func(f *Facts) { f.Linux = false },
		"foreign":     func(f *Facts) { f.Nginx = "foreign" },
		"port":        func(f *Facts) { f.PortOwners = map[int]string{80: "apache2"} },
		"site exists": func(f *Facts) { f.Sites = map[string]bool{"blog.example.com": true} },
		"no db":       func(f *Facts) { f.DBConnected = false },
		"db exists":   func(f *Facts) { f.Databases = map[string]bool{"blog_example_com": true} },
		"user exists": func(f *Facts) { f.DBUsers = map[string]bool{"blog_example_com": true} },
		"member":      func(f *Facts) { f.Admin = false },
		"disk":        func(f *Facts) { f.DiskFreeMB = 100 },
	}
	for name, change := range cases {
		facts := goodFacts()
		change(&facts)
		fake := newFake()
		runner, store := newRunner(t, fake, facts)
		_, err := runner.Start(context.Background(), admin, "wordpress", "h1", Values{"domain": "blog.example.com"})
		var blocked BlockedError
		if !errors.As(err, &blocked) {
			t.Fatalf("%s: not blocked: %v", name, err)
		}
		if runs, _ := store.List(context.Background(), Filter{}); len(runs) != 0 || len(fake.calls) != 0 {
			t.Fatalf("%s: a blocked run changed something", name)
		}
	}
	// A member may launch a static site; the admin-only steps are skipped.
	facts := goodFacts()
	facts.Admin = false
	runner, _ := newRunner(t, newFake(), facts)
	run, err := runner.Start(context.Background(), Actor{ID: "m1"}, "static-site", "h1", Values{"domain": "m.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	run = finish(t, runner, run.ID)
	skipped := []string{}
	for _, step := range run.Steps {
		if step.Status == StepSkipped {
			skipped = append(skipped, step.ID)
		}
	}
	if run.Status != RunSucceeded || fmt.Sprint(skipped) != "[nginx cert probe]" {
		t.Fatalf("%s %v", run.Status, skipped)
	}
}

func TestSameDomainRunsDoNotOverlap(t *testing.T) {
	store := NewMemoryStore()
	_ = store.Save(context.Background(), Run{ID: "bp_old", HostID: "h1", Status: RunRunning, Values: Values{"domain": "a.example.com"}, CreatedAt: time.Now()})
	runner := &Runner{Catalog: Builtin(), Store: store, Facts: func(context.Context, string, string, Values) (Facts, error) { return goodFacts(), nil }, Caller: func(string, string) Caller { return newFake().call }}
	if _, err := runner.Start(context.Background(), admin, "static-site", "h1", Values{"domain": "a.example.com"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestRestartInsideAStepWaitsForAPerson(t *testing.T) {
	fake := newFake()
	runner, store := newRunner(t, fake, goodFacts())
	between := Run{ID: "bp_between", Blueprint: "static-site", HostID: "h1", UserID: "u1", Status: RunRunning, Values: Values{"domain": "b.example.com", "root": "/var/www/b.example.com"}, Out: map[string]string{}, CreatedAt: time.Now(),
		Steps: []StepState{{ID: "nginx", Status: StepSkipped}, {ID: "site", Status: StepPending}, {ID: "cert", Status: StepPending}, {ID: "backup", Status: StepPending}, {ID: "probe", Status: StepPending}}}
	inside := between
	inside.ID, inside.Values = "bp_inside", Values{"domain": "c.example.com", "root": "/var/www/c.example.com"}
	inside.Steps = []StepState{{ID: "nginx", Status: StepSkipped}, {ID: "site", Status: StepRunning}, {ID: "cert", Status: StepPending}, {ID: "backup", Status: StepPending}, {ID: "probe", Status: StepPending}}
	_ = store.Save(context.Background(), between)
	_ = store.Save(context.Background(), inside)
	if err := runner.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if run := finish(t, runner, "bp_between"); run.Status != RunSucceeded {
		t.Fatalf("between: %s %s", run.Status, run.Error)
	}
	run := finish(t, runner, "bp_inside")
	if run.Status != RunDecide || fake.has("site:c.example.com") {
		t.Fatalf("inside: %s", run.Status)
	}
	if _, err := runner.Retry(context.Background(), admin, "bp_inside"); err != nil {
		t.Fatal(err)
	}
	if run := finish(t, runner, "bp_inside"); run.Status != RunSucceeded {
		t.Fatalf("after retry: %s %s", run.Status, run.Error)
	}
}

func TestDatabaseUserPasswordGoesToCredentialsOnly(t *testing.T) {
	fake := newFake()
	runner, _ := newRunner(t, fake, goodFacts())
	run, _ := runner.Start(context.Background(), admin, "database", "h1", Values{"database": "shop"})
	run = finish(t, runner, run.ID)
	if run.Status != RunSucceeded || run.Out["credential"] == "" || !fake.has("user:shop") {
		t.Fatalf("%s %+v", run.Status, run.Out)
	}
	undone, _ := runner.Undo(context.Background(), admin, run.ID)
	finish(t, runner, undone.ID)
	if len(fake.keys()) != 0 {
		t.Fatalf("left behind: %v", fake.keys())
	}
}
