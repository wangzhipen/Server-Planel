package security

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

var rootPayload = regexp.MustCompile(`printf '%s' '([A-Za-z0-9+/=]+)' \| base64 -d`)

// rootScript is the script asRoot wrapped, or the script itself.
func rootScript(script string) string {
	if match := rootPayload.FindStringSubmatch(script); match != nil {
		if raw, err := base64.StdEncoding.DecodeString(match[1]); err == nil {
			return string(raw)
		}
	}
	return script
}

func TestIsolationKeepAcceptsIPv4Only(t *testing.T) {
	got, err := isolationKeep([]string{" 198.51.100.7 ", "", "198.51.100.7", "10.0.0.1"})
	if err != nil || strings.Join(got, ",") != "10.0.0.1,198.51.100.7" {
		t.Fatalf("got %v %v", got, err)
	}
	for _, bad := range []string{"127.0.0.1", "::1", "2001:db8::1", "example.com", "0.0.0.0", "10.0.0.0/8"} {
		if _, err := isolationKeep([]string{bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s accepted", bad)
		}
	}
	many := make([]string, MaxIsolationKeep+1)
	for i := range many {
		many[i] = "10.0.0." + string(rune('1'+i%9)) + string(rune('0'+i/9))
	}
	if _, err := isolationKeep(many); !errors.Is(err, ErrInvalid) {
		t.Fatal("too many addresses accepted")
	}
}

func TestIsolateConfirmsThroughTheNewRulesAndRecordsTheState(t *testing.T) {
	ctx := context.Background()
	isolationSettle = 0
	service, _ := newBatchService(t)
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "web01", Name: "web01", OS: "Ubuntu 24.04", Enabled: true}, {ID: "win", Name: "win", OS: "Windows Server 2022", Enabled: true}}
	}
	confirmReachable := true
	var onArgs string
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		body := rootScript(script)
		switch {
		case strings.Contains(body, "__SC__"):
			return "__SC__ 203.0.113.9\n", 0, nil
		case strings.Contains(body, iso+" on "):
			onArgs = body[strings.Index(body, iso+" on ")+len(iso)+4:]
			return "__PENDING__ 113.44.208.126,203.0.113.9\n", 0, nil
		case strings.Contains(body, iso+" confirm "):
			if !confirmReachable {
				return "", -1, errors.New("timeout")
			}
			return "__CONFIRMED__\n", 0, nil
		case strings.Contains(body, iso+" status"):
			return "OFF\n", 0, nil
		case strings.Contains(body, iso+" off"):
			return "__OFF__\n", 0, nil
		}
		return "", 0, nil
	}
	if _, err := service.Isolate(ctx, "win", nil, "", "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("windows: %v", err)
	}
	state, err := service.Isolate(ctx, "web01", []string{"198.51.100.7"}, "investigating", "admin")
	if err != nil || !state.Active || strings.Join(state.Allowed, ",") != "113.44.208.126,203.0.113.9" {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if !strings.Contains(onArgs, "198.51.100.7,203.0.113.9") {
		t.Fatalf("kept addresses not passed: %q", onArgs)
	}
	if list := service.Isolations(ctx); len(list) != 1 || list[0].HostID != "web01" {
		t.Fatalf("isolations=%+v", list)
	}
	// The host reports it is no longer isolated (rebooted): the panel follows.
	if status, err := service.IsolationStatus(ctx, "web01"); err != nil || status.Active {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if list := service.Isolations(ctx); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
	confirmReachable = false
	if _, err := service.Isolate(ctx, "web01", nil, "", "admin"); err == nil || !strings.Contains(err.Error(), "2 minutes") {
		t.Fatalf("unconfirmed: %v", err)
	}
	if list := service.Isolations(ctx); len(list) != 0 {
		t.Fatal("an unconfirmed isolation must not be recorded")
	}
	if state, err := service.Unisolate(ctx, "web01", "admin"); err != nil || state.Active {
		t.Fatalf("unisolate=%+v %v", state, err)
	}
}

const iso = "sh " + isoHelperPath
