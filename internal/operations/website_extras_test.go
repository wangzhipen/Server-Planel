package operations

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

const testHash = "$apr1$abcdefgh$0123456789abcdefghijkl"

func TestWebsiteAccessValidation(t *testing.T) {
	valid := []protocol.OperationRequest{
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, Allow: []string{"10.0.0.0/8", "203.0.113.7", "2001:db8::/32"}},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthUser: "admin", AuthHash: testHash},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthUser: "admin", RateLimit: 20},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true},
		{Area: "website", Action: "access_stats", Domain: "a.example.com"},
		{Area: "website", Action: "create", Domain: "a.example.com", Root: "/var/www/a", Kind: "php", Confirm: true},
	}
	for index, request := range valid {
		if err := ValidateRequest(request); err != nil {
			t.Fatalf("valid %d: %v", index, err)
		}
	}
	invalid := []protocol.OperationRequest{
		{Area: "website", Action: "access", Domain: "a.example.com", Allow: []string{"10.0.0.0/8"}},                        // not confirmed
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, Allow: []string{"10.0.0.1; deny all"}}, // not an address
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthUser: "a b"},                       // bad user
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthHash: testHash},                    // hash without user
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthUser: "u", AuthHash: "plain"},      // not apr1
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, RateLimit: 10001},                      // too high
		{Area: "website", Action: "create", Domain: "a.example.com", Root: "/var/www/a", Kind: "php", Proxy: "http://127.0.0.1:8080", Confirm: true},
		{Area: "website", Action: "create", Domain: "a.example.com", Root: "/var/www/a", Kind: "cgi", Confirm: true},
		{Area: "website", Action: "config", Domain: "a.example.com", RateLimit: 5},
		{Area: "services", Action: "list", Kind: "php"},
	}
	for index, request := range invalid {
		if err := ValidateRequest(request); err == nil {
			t.Fatalf("invalid %d was accepted", index)
		}
	}
}

func TestWebsiteScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not available")
	}
	requests := []protocol.OperationRequest{
		{Area: "website", Action: "create", Domain: "a.example.com", Root: "/var/www/a", Kind: "php", Confirm: true},
		{Area: "website", Action: "create", Domain: "a.example.com", Proxy: "http://127.0.0.1:8080", Root: "/var/www/a", Confirm: true},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, Allow: []string{"10.0.0.0/8"}, AuthUser: "admin", AuthHash: testHash, RateLimit: 20},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true, AuthUser: "admin"},
		{Area: "website", Action: "access", Domain: "a.example.com", Confirm: true},
		{Area: "website", Action: "access_stats", Domain: "a.example.com"},
		{Area: "website", Action: "list"},
	}
	for _, request := range requests {
		command, err := websiteCommand(request)
		if err != nil {
			t.Fatalf("%s: %v", request.Action, err)
		}
		if output, err := exec.Command(bash, "-n", "-c", command).CombinedOutput(); err != nil {
			t.Fatalf("%s does not parse: %v\n%s", request.Action, err, output)
		}
	}
	command, _ := websiteCommand(requests[0])
	if !strings.Contains(command, "fastcgi_pass "+phpSocketPlaceholder) || !strings.Contains(command, "a-example-com.access.log") {
		t.Fatal("PHP site config is incomplete")
	}
	command, _ = websiteCommand(requests[2])
	for _, want := range []string{"allow 10.0.0.0/8;", "deny all;", "auth_basic_user_file", "limit_req zone=sp_a_example_com burst=40", "rate=20r/s"} {
		if !strings.Contains(command, want) {
			t.Fatalf("access rules miss %q", want)
		}
	}
}
