package directfile

import (
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestConfiguredRootsAreAbsoluteAndHostScoped(t *testing.T) {
	handler := &Handler{Roots: map[string][]string{
		"linux": {"/srv/panel", "relative", " /var/www "},
		"empty": {"relative"},
	}}
	if !handler.Available("linux") || handler.Available("empty") || handler.Available("unknown") {
		t.Fatal("Direct SFTP availability must be derived only from absolute server roots")
	}
	roots := normalizedRoots(handler.Roots["linux"])
	if len(roots) != 2 || roots[0] != "/srv/panel" || roots[1] != "/var/www" {
		t.Fatalf("normalized roots = %#v", roots)
	}
}

func TestExplicitWildcardRootsAreFallbackAndHostRulesWin(t *testing.T) {
	handler := &Handler{Roots: map[string][]string{
		"*":        {"/tmp/server-panel-acceptance"},
		"specific": {"/srv/panel"},
		"disabled": {"relative"},
	}}
	if !handler.Available("new-host") {
		t.Fatal("explicit wildcard root should make a new Direct host available")
	}
	if handler.Available("disabled") {
		t.Fatal("an explicit host entry must override the wildcard, including an invalid/empty policy")
	}
	if got := handler.rootsForHost("new-host"); len(got) != 1 || got[0] != "/tmp/server-panel-acceptance" {
		t.Fatalf("wildcard roots = %#v", got)
	}
	if got := handler.rootsForHost("specific"); len(got) != 1 || got[0] != "/srv/panel" {
		t.Fatalf("host-specific roots = %#v", got)
	}
}

type testHostRootProvider struct {
	roots   []string
	managed bool
}

func (p testHostRootProvider) RootsForHost(hostID string) ([]string, bool) {
	return p.roots, p.managed && strings.HasPrefix(hostID, "host-vm-")
}

func TestManagedHostRootsDoNotFallThroughToWildcard(t *testing.T) {
	handler := &Handler{
		Roots:        map[string][]string{"*": {"/srv/shared"}},
		RootProvider: testHostRootProvider{managed: true},
	}
	if handler.Available("host-vm-00000000-0000-4000-8000-000000000001") {
		t.Fatal("recognized managed host with no ready root inherited wildcard access")
	}
	handler.RootProvider = testHostRootProvider{roots: []string{"/home/ubuntu"}, managed: true}
	if got := handler.rootsForHost("host-vm-00000000-0000-4000-8000-000000000001"); len(got) != 1 || got[0] != "/home/ubuntu" {
		t.Fatalf("managed host roots = %#v", got)
	}
	if got := handler.rootsForHost("ordinary-host"); len(got) != 1 || got[0] != "/srv/shared" {
		t.Fatalf("ordinary host wildcard roots = %#v", got)
	}
}

func TestManagedHostPolicyPrecedesExplicitRoots(t *testing.T) {
	const hostID = "host-vm-00000000-0000-4000-8000-000000000001"
	handler := &Handler{
		Roots: map[string][]string{
			"*":    {"/srv/shared"},
			hostID: {"/"},
		},
		RootProvider: testHostRootProvider{managed: true},
	}
	if got := handler.rootsForHost(hostID); len(got) != 0 {
		t.Fatalf("not-ready managed VM inherited configured root: %#v", got)
	}
	handler.RootProvider = testHostRootProvider{roots: []string{"/home/ubuntu"}, managed: true}
	if got := handler.rootsForHost(hostID); len(got) != 1 || got[0] != "/home/ubuntu" {
		t.Fatalf("managed VM root policy was overridden by exact-host config: %#v", got)
	}
}

func TestRemotePathContainmentRejectsPrefixAndTraversalEscapes(t *testing.T) {
	for _, test := range []struct {
		root, candidate string
		want            bool
	}{
		{"/srv/panel", "/srv/panel", true},
		{"/srv/panel", "/srv/panel/data/file.txt", true},
		{"/srv/panel", "/srv/panel-other/file.txt", false},
		{"/srv/panel", "/srv/panel/../secret", false},
		{"C:/panel", "C:/panel/data/file.txt", true},
		{"C:/panel", "C:/panel-other/file.txt", false},
	} {
		if got := within(test.root, test.candidate); got != test.want {
			t.Fatalf("within(%q, %q) = %v, want %v", test.root, test.candidate, got, test.want)
		}
	}
}

func TestRemoteAbsoluteAcceptsSFTPWindowsVolumePaths(t *testing.T) {
	for _, value := range []string{"/srv/panel", "C:/panel"} {
		if !remoteAbsolute(value) {
			t.Fatalf("remote absolute path %q was rejected", value)
		}
	}
	if remoteAbsolute("relative/panel") {
		t.Fatal("relative remote path was accepted")
	}
}

func TestDirectFileErrorsDoNotExposeRemoteDetails(t *testing.T) {
	if got := clientMessage(errPathDenied); got != "file path is denied" {
		t.Fatalf("denied message = %q", got)
	}
	if got := clientMessage(errFileAction); got != "file operation is unsupported" {
		t.Fatalf("action message = %q", got)
	}
	if got := clientMessage(assertionError("/srv/panel/private")); got != "direct file operation failed" {
		t.Fatalf("remote error leaked as %q", got)
	}
}

func TestDirectFailureStageKeepsTransportDiagnosticsSafe(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "host key", err: remote.ErrSSHHostKey, want: "host-key"},
		{name: "auth", err: remote.ErrSSHAuth, want: "authentication"},
		{name: "timeout", err: remote.ErrTimeout, want: "timeout"},
		{name: "ssh", err: remote.ErrSSHConnect, want: "ssh"},
		{name: "unknown", err: errors.New("remote secret details"), want: "roots"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := directFailureStage(test.err, "roots"); got != test.want {
				t.Fatalf("stage = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSelectHostIDUsesAuthorizedWebSocketContext(t *testing.T) {
	if got, err := selectHostID("", "host-from-query"); err != nil || got != "host-from-query" {
		t.Fatalf("query host selection = %q, %v", got, err)
	}
	if got, err := selectHostID("host-from-session", "host-from-query"); err == nil || got != "" {
		t.Fatalf("mismatched host selection = %q, %v", got, err)
	}
	if got, err := selectHostID("host-from-session", ""); err != nil || got != "host-from-session" {
		t.Fatalf("session host selection = %q, %v", got, err)
	}
}

type assertionError string

func (e assertionError) Error() string { return string(e) }
