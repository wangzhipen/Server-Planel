package panelmigrate

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]string{}
	}
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func newService(store *memoryStore, machine string) *Service {
	return &Service{Store: store, MachineID: func() string { return machine }, RequestBackup: func() error { return nil }}
}

func TestNormalizeURL(t *testing.T) {
	good := map[string]string{"http://203.0.113.10:8080/": "http://203.0.113.10:8080", " https://panel.example.com ": "https://panel.example.com"}
	for in, want := range good {
		if got, err := NormalizeURL(in); err != nil || got != want {
			t.Fatalf("%q -> %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "ftp://x", "http://x/path", "http://user@x", "http://127.0.0.1:8080", "http://localhost", "http://x:8080/#", "http://a b", "http://x'y"} {
		if _, err := NormalizeURL(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestOnlyAPanelOnAnotherMachineAnswers(t *testing.T) {
	store := &memoryStore{}
	old := newService(store, "machine-old")
	requested := false
	old.RequestBackup = func() error { requested = true; return nil }
	view, err := old.Start(context.Background(), "http://203.0.113.10:8080", "admin")
	if err != nil || !view.Active || !view.OnSource || !requested {
		t.Fatalf("%+v %v requested=%v", view, err, requested)
	}
	if strings.Contains(store.values[settingKey], "tag") == false {
		t.Fatal("the secret was not stored")
	}
	nonce := "0123456789abcdef0123456789abcdef"
	if _, ok := old.Answer(context.Background(), nonce); ok {
		t.Fatal("the old panel vouched for itself")
	}
	restored := newService(store, "machine-new")
	proof, ok := restored.Answer(context.Background(), nonce)
	if !ok || len(proof) != 64 {
		t.Fatalf("restored panel did not answer: %q", proof)
	}
	if _, ok := restored.Answer(context.Background(), "NOT-HEX"); ok {
		t.Fatal("a malformed nonce was answered")
	}
	if _, ok := newService(&memoryStore{}, "machine-new").Answer(context.Background(), nonce); ok {
		t.Fatal("a panel without a migration answered")
	}
	if _, ok := newService(store, "").Answer(context.Background(), nonce); ok {
		t.Fatal("a panel without a machine ID answered")
	}
}

func TestCheckNewNeedsTheProof(t *testing.T) {
	allowLoopback = true
	defer func() { allowLoopback = false }()
	store := &memoryStore{}
	old := newService(store, "machine-old")
	restored := newService(store, "machine-new")
	impostor := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ready":
			_, _ = w.Write([]byte(`{"status":"ready","version":"v1.1.0-r341"}`))
		case "/migration-proof":
			if impostor {
				_, _ = w.Write([]byte(strings.Repeat("0", 64)))
				return
			}
			if proof, ok := restored.Answer(r.Context(), r.URL.Query().Get("nonce")); ok {
				_, _ = w.Write([]byte(proof))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	if _, err := old.Start(context.Background(), server.URL, "admin"); err != nil {
		t.Fatal(err)
	}
	check, err := old.CheckNew(context.Background())
	if err != nil || !check.Reachable || !check.Ready || !check.Proven || check.Version != "v1.1.0-r341" {
		t.Fatalf("%+v %v", check, err)
	}
	impostor = true
	if check, _ := old.CheckNew(context.Background()); check.Proven || !check.Ready {
		t.Fatalf("an impostor passed: %+v", check)
	}
	server.Close()
	if check, _ := old.CheckNew(context.Background()); check.Reachable || check.Message == "" {
		t.Fatalf("closed server: %+v", check)
	}
}

func decodeRoot(t *testing.T, wrapped string) string {
	t.Helper()
	start := strings.Index(wrapped, "printf '%s' '") + len("printf '%s' '")
	end := strings.Index(wrapped[start:], "'")
	raw, err := base64.StdEncoding.DecodeString(wrapped[start : start+end])
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHandoverStagesEveryAgentHost(t *testing.T) {
	store := &memoryStore{}
	service := newService(store, "machine-old")
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{
			{ID: "h1", Name: "web01", Mode: "agent", Enabled: true},
			{ID: "h2", Name: "win", OS: "Windows 10", Mode: "agent", Enabled: true},
			{ID: "h3", Name: "ssh-box", Mode: "ssh", Enabled: true},
			{ID: "h4", Name: "off", Mode: "agent"},
			{ID: "h5", Name: "panel", Mode: "agent", Enabled: true},
			{ID: "h6", Name: "broken", Mode: "agent", Enabled: true},
		}
	}
	var linuxScript, windowsScript string
	var mu sync.Mutex
	service.Linux = func(_ context.Context, hostID, script string, _ time.Duration) (string, int, error) {
		mu.Lock()
		defer mu.Unlock()
		switch hostID {
		case "h5":
			return "__RESULT__ local\n", 0, nil
		case "h6":
			return "", -1, errors.New("agent offline")
		}
		linuxScript = script
		return "noise\n__RESULT__ staged\n", 0, nil
	}
	service.Windows = func(_ context.Context, _ string, script string, _ time.Duration) (string, error) {
		windowsScript = script
		return "__RESULT__ failed cannot read the Agent service command line", nil
	}
	if _, err := service.Handover(context.Background()); !errors.Is(err, ErrNone) {
		t.Fatalf("handover without a migration: %v", err)
	}
	if _, err := service.Start(context.Background(), "http://203.0.113.10:8080", "admin"); err != nil {
		t.Fatal(err)
	}
	view, err := service.Handover(context.Background())
	if err != nil || view.HandoverAt == nil {
		t.Fatal(err)
	}
	states := map[string]HostState{}
	for _, host := range view.Hosts {
		states[host.HostName] = host
	}
	want := map[string]string{"web01": StateStaged, "win": StateFailed, "ssh-box": StateSSH, "off": StateSkipped, "panel": StateLocal, "broken": StateFailed}
	for name, state := range want {
		if states[name].State != state {
			t.Fatalf("%s = %+v, want %s", name, states[name], state)
		}
	}
	if states["win"].Platform != "windows" || states["win"].Message != "cannot read the Agent service command line" {
		t.Fatalf("windows state %+v", states["win"])
	}
	script := decodeRoot(t, linuxScript)
	if strings.Contains(script, "\t") || !strings.Contains(script, "NEW='http://203.0.113.10:8080'") || !strings.Contains(script, "NEWHOST='203.0.113.10'") {
		t.Fatalf("linux script:\n%s", script)
	}
	if !strings.Contains(windowsScript, "$New = 'http://203.0.113.10:8080'") || strings.Contains(windowsScript, "@TAG@") {
		t.Fatal("windows script was not filled in")
	}
	if _, err := service.Start(context.Background(), "http://198.51.100.1", "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("restart during hand-over: %v", err)
	}

	// Status: one host reports it switched, the offline one stays offline.
	service.Linux = func(_ context.Context, hostID, _ string, _ time.Duration) (string, int, error) {
		if hostID == "h1" {
			return "__RESULT__ switched http://203.0.113.10:8080", 0, nil
		}
		return "", -1, errors.New("offline")
	}
	view, err = service.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range view.Hosts {
		if host.HostName == "web01" && host.State != StateSwitched {
			t.Fatalf("refresh: %+v", host)
		}
	}
	cancelled := []string{}
	service.Linux = func(_ context.Context, hostID, _ string, _ time.Duration) (string, int, error) {
		cancelled = append(cancelled, hostID)
		return "__RESULT__ cancelled", 0, nil
	}
	if view, err := service.Cancel(context.Background()); err != nil || view.Active {
		t.Fatalf("%+v %v", view, err)
	}
	if len(cancelled) != 0 {
		t.Fatalf("switched or failed hosts must not be touched: %v", cancelled)
	}
	if view, _ := service.Get(context.Background()); view.Active {
		t.Fatal("the migration was not forgotten")
	}
}

// The Linux watcher, run for real against a fake new panel, with stubs for
// systemctl and the Agent binary.
func TestLinuxWatcherSwitchesOnlyAfterTheProof(t *testing.T) {
	for _, tool := range []string{"sh", "curl", "sha256sum", "od", "sed"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not available")
		}
	}
	tag := strings.Repeat("ab", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(Proof(tag, r.URL.Query().Get("nonce"))))
	}))
	defer server.Close()
	newHost := strings.Split(strings.TrimPrefix(server.URL, "http://"), ":")[0]
	run := func(checkExit int) (string, string) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$@\" >> \""+filepath.ToSlash(dir)+"/systemctl.log\"\n"), 0o755)
		agent := filepath.Join(dir, "agent")
		_ = os.WriteFile(agent, []byte("#!/bin/sh\nexit "+map[bool]string{true: "0", false: "1"}[checkExit == 0]+"\n"), 0o755)
		config := filepath.Join(dir, "config.json")
		before := "{\n  \"panelUrl\": \"http://10.9.8.7:8080\",\n  \"relayEndpoints\": [\n    \"https://10.9.8.7\",\n    \"https://10.9.8.70\"\n  ]\n}\n"
		_ = os.WriteFile(config, []byte(before), 0o600)
		script := strings.NewReplacer("@NEW@", server.URL, "@NEWHOST@", newHost, "@TAG@", tag, "M=/var/lib/server-panel-migration", "M="+filepath.ToSlash(dir)).Replace(linuxWatch)
		watch := filepath.Join(dir, "watch.sh")
		_ = os.WriteFile(watch, []byte(script), 0o700)
		command := exec.Command("sh", filepath.ToSlash(watch), filepath.ToSlash(config), filepath.ToSlash(agent), "agent.service", "10.9.8.7")
		command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		done := make(chan error, 1)
		go func() { done <- command.Run() }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = command.Process.Kill()
			t.Fatal("the watcher did not finish")
		}
		after, _ := os.ReadFile(config)
		status, _ := os.ReadFile(filepath.Join(dir, "status"))
		return string(after), string(status)
	}
	after, status := run(0)
	if !strings.HasPrefix(status, "switched") || !strings.Contains(after, `"panelUrl": "`+server.URL+`"`) || !strings.Contains(after, `"https://`+newHost+`"`) || !strings.Contains(after, `"https://10.9.8.70"`) {
		t.Fatalf("status %q config:\n%s", status, after)
	}
	after, status = run(1)
	if !strings.HasPrefix(status, "failed") || !strings.Contains(after, `"panelUrl": "http://10.9.8.7:8080"`) {
		t.Fatalf("a rejected config was kept: %q\n%s", status, after)
	}
}

func TestScriptsParse(t *testing.T) {
	dir := t.TempDir()
	if _, err := exec.LookPath("sh"); err == nil {
		for name, script := range map[string]string{"stage": linuxStage("http://203.0.113.10:8080", "203.0.113.10", strings.Repeat("a", 64)), "status": linuxStatus, "cancel": linuxCancel, "watch": linuxWatch} {
			path := filepath.Join(dir, name+".sh")
			_ = os.WriteFile(path, []byte(script), 0o600)
			if output, err := exec.Command("sh", "-n", filepath.ToSlash(path)).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", name, err, output)
			}
		}
	}
	powershell, err := exec.LookPath("powershell")
	if err != nil {
		return
	}
	for name, script := range map[string]string{"stage": windowsStage("http://203.0.113.10:8080", "203.0.113.10", strings.Repeat("a", 64)), "status": windowsStatus, "cancel": windowsCancel, "watch": strings.NewReplacer("@NEW@", "http://x", "@NEWHOST@", "x", "@TAG@", "t").Replace(windowsWatch)} {
		path := filepath.Join(dir, name+".ps1")
		_ = os.WriteFile(path, []byte(script), 0o600)
		check := `$e = $null; [void][System.Management.Automation.Language.Parser]::ParseFile('` + path + `', [ref]$null, [ref]$e); if ($e.Count) { $e | ForEach-Object { $_.Message }; exit 1 }`
		if output, err := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command", check).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, output)
		}
	}
}
