package probe

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A redirect to the metadata address must not be followed by the panel node,
// even when the first address was allowed.
func TestPanelNodeGuardsRedirectsAndDialTime(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer server.Close()
	service := newTestService(t)
	spec, err := Spec{Kind: KindHTTP, Target: server.URL + "/", AllowPrivate: true, Timeout: 3}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	result := service.runPanel(ctx, spec)
	if result.OK || !strings.Contains(result.Error, "元数据") || !strings.Contains(result.Error, "169.254.169.254") {
		t.Fatalf("redirect to metadata must be refused: %+v", result)
	}
	// Without "allow private" a dial to loopback is refused when it happens,
	// whatever an earlier lookup said.
	dialer := newDialer(withAddressGuard(ctx, false), time.Second)
	if _, err := dialer.DialContext(ctx, "tcp", server.Listener.Addr().String()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("dial-time guard: %v", err)
	}
	// Host nodes (no guard) reach their own networks.
	if conn, err := newDialer(ctx, time.Second).DialContext(ctx, "tcp", server.Listener.Addr().String()); err != nil {
		t.Fatalf("unguarded dial: %v", err)
	} else {
		conn.Close()
	}
}

// Hosts without the native Agent probe through curl; the request must be
// the one the check describes.
func TestLegacyHTTPScriptSendsTheConfiguredRequest(t *testing.T) {
	spec, err := Spec{Kind: KindHTTP, Target: "https://example.com/api", Method: "POST", Body: `{"a":"it's"}`, Headers: []string{"Authorization: Bearer x'y", "Host: api.example.com"}, NoRedirect: true}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	script := legacyScript(spec)
	for _, want := range []string{"-X POST", `--data-binary @"$B.body"`, `-H 'Authorization: Bearer x'\''y'`, "-H 'Host: api.example.com'", "Content-Type: application/json"} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %q in\n%s", want, script)
		}
	}
	if strings.Contains(script, " -L") {
		t.Fatal("no-redirect checks must not follow redirects")
	}
	get, _ := Spec{Kind: KindHTTP, Target: "https://example.com/", Headers: []string{"Content-Type: text/plain"}}.Normalize()
	if s := legacyScript(get); !strings.Contains(s, " -L --max-redirs 5") || strings.Contains(s, "-X POST") {
		t.Fatalf("GET script:\n%s", s)
	}
	if path, err := exec.LookPath("sh"); err == nil {
		command := exec.Command(path, "-n")
		command.Stdin = strings.NewReader(script)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("syntax: %v %s", err, output)
		}
	}
}

// Pausing a check ends its incidents; it must not show as an ongoing outage.
func TestPausingEndsIncidents(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	check, err := service.Save(ctx, Check{Name: "t", Spec: Spec{Kind: KindTCP, Target: "example.com", Port: 443}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	check.State, check.FailRuns = "down", 3
	_ = service.Store.SaveCheck(ctx, check)
	_ = service.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "down", StartedAt: service.now(), Reason: "x"})
	check.Enabled = false
	paused, err := service.Save(ctx, check)
	if err != nil || paused.State != "unknown" || paused.FailRuns != 0 {
		t.Fatalf("paused=%+v err=%v", paused, err)
	}
	incidents, _ := service.Store.Incidents(ctx, check.ID, 10)
	if len(incidents) != 1 || incidents[0].ResolvedAt == nil {
		t.Fatalf("incidents=%+v", incidents)
	}
}

func TestPollutionSeesALocalProxyInsteadOfPoisoning(t *testing.T) {
	fake := []*pollutionRow{{Kind: "silent", Replies: []dnsAnswer{{Ms: 46, Answers: []string{"198.18.0.77"}}}}}
	if intercepted(fake) == "" {
		t.Fatal("a fake-ip answer was taken for poisoning")
	}
	hijacked := []*pollutionRow{{Kind: "silent", Replies: []dnsAnswer{{Ms: 1.2, Answers: []string{"110.242.69.21"}}}}, {Kind: "silent", Replies: []dnsAnswer{{Ms: 1.3, Answers: []string{"110.242.69.21"}}}}}
	if intercepted(hijacked) == "" {
		t.Fatal("answers within a millisecond from addresses without DNS are the local network")
	}
	injected := []*pollutionRow{{Kind: "silent", Replies: []dnsAnswer{{Ms: 38, Answers: []string{"31.13.94.37"}}}}, {Kind: "foreign", Replies: []dnsAnswer{{Ms: 40, Answers: []string{"157.240.1.1"}}, {Ms: 180, Answers: []string{"142.250.1.1"}}}}}
	if reason := intercepted(injected); reason != "" {
		t.Fatalf("real poisoning was explained away: %s", reason)
	}
}

// Editing the target ends the old target's outages, and outages a probe
// outlived (it is up again) are closed on start.
func TestOutagesDoNotOutliveTheirProbe(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	check, err := service.Save(ctx, Check{Name: "t", Spec: Spec{Kind: KindTCP, Target: "example.com", Port: 443}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	check.State = "down"
	_ = service.Store.SaveCheck(ctx, check)
	_ = service.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "down", StartedAt: service.now(), Reason: "x"})
	check.Spec.Target = "example.org"
	if _, err := service.Save(ctx, check); err != nil {
		t.Fatal(err)
	}
	if incidents, _ := service.Store.Incidents(ctx, check.ID, 10); len(incidents) != 1 || incidents[0].ResolvedAt == nil {
		t.Fatalf("the old target's outage stayed open: %+v", incidents)
	}
	saved, _ := service.Store.Check(ctx, check.ID)
	saved.State = "up"
	_ = service.Store.SaveCheck(ctx, saved)
	_ = service.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "down", StartedAt: service.now(), Reason: "left open"})
	service.closeOrphanIncidents(ctx)
	incidents, _ := service.Store.Incidents(ctx, check.ID, 10)
	for _, incident := range incidents {
		if incident.ResolvedAt == nil {
			t.Fatalf("an up probe still has an open outage: %+v", incident)
		}
	}
}
