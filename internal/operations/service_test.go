package operations

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestValidationRejectsArbitraryCommandsAndUnconfirmedMutations(t *testing.T) {
	if err := validate(protocol.OperationRequest{Area: "services", Action: "status", Name: "nginx; rm -rf /"}); err != ErrInvalidRequest {
		t.Fatalf("unsafe service name = %v", err)
	}
	if err := validate(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 42}); err != ErrConfirmation {
		t.Fatalf("unconfirmed process termination = %v", err)
	}
	if err := validate(protocol.OperationRequest{Area: "services", Action: "restart", Name: "nginx", Confirm: true}); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsReloadMapsToFixedRestartService(t *testing.T) {
	command, err := commandFor("windows", protocol.OperationRequest{Area: "services", Action: "reload", Name: "Spooler", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, "restart-Service -Name 'Spooler'") {
		t.Fatalf("windows reload command = %q", command)
	}
}

func TestCommandVocabularyUsesFixedPlatformCommands(t *testing.T) {
	unix, err := commandFor("linux", protocol.OperationRequest{Area: "ports", Action: "list"})
	if err != nil || unix != "ss -tulpen" {
		t.Fatalf("unix ports command = %q, %v", unix, err)
	}
	windows, err := commandFor("windows", protocol.OperationRequest{Area: "services", Action: "status", Name: "Spooler"})
	if err != nil || windows == "" || windows == "Spooler" {
		t.Fatalf("windows service command = %q, %v", windows, err)
	}
}

func TestLinuxMutatingOperationsUseNonInteractiveSudo(t *testing.T) {
	for _, request := range []protocol.OperationRequest{
		{Area: "services", Action: "restart", Name: "sshd", Confirm: true},
		{Area: "processes", Action: "terminate", PID: 42, Confirm: true},
	} {
		command, err := commandFor("linux", request)
		if err != nil || !strings.Contains(command, "sudo -n") {
			t.Fatalf("request %#v command=%q err=%v", request, command, err)
		}
	}
}

func TestCronValidationRejectsShellSyntaxAndAcceptsSafeSchedule(t *testing.T) {
	if err := validate(protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok; touch /tmp/pwned", Confirm: true}); err != ErrInvalidRequest {
		t.Fatalf("unsafe cron command = %v", err)
	}
	request := protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok", Confirm: true}
	if err := validate(request); err != nil {
		t.Fatal(err)
	}
	if err := validate(protocol.OperationRequest{Area: "cron", Action: "run", Name: "nightly", Command: "curl https://example.invalid", Confirm: true}); err != ErrInvalidRequest {
		t.Fatalf("network cron command accepted = %v", err)
	}
	command, err := commandFor("linux", request)
	if err != nil || !strings.Contains(command, "crontab -") || !strings.Contains(command, "panel:nightly") {
		t.Fatalf("cron command = %q, %v", command, err)
	}
}

func TestLinuxReadOnlyNetworkSecurityAndDatabaseCommandsAreFixed(t *testing.T) {
	for _, request := range []protocol.OperationRequest{
		{Area: "network", Action: "status"},
		{Area: "network", Action: "ports"},
		{Area: "security", Action: "scan"},
		{Area: "database", Action: "status"},
	} {
		command, err := commandFor("linux", request)
		if err != nil || command == "" {
			t.Fatalf("request %#v command=%q err=%v", request, command, err)
		}
		if strings.Contains(command, request.Name) && request.Name != "" {
			t.Fatalf("unexpected dynamic command data in %#v", request)
		}
	}
}

func TestWebsiteCommandsUseValidatedNginxFields(t *testing.T) {
	request := protocol.OperationRequest{Area: "website", Action: "create", Domain: "example.test", Root: "/var/www/example", Confirm: true}
	if err := validate(request); err != nil {
		t.Fatal(err)
	}
	command, err := commandFor("linux", request)
	if err != nil || !strings.Contains(command, "nginx -t") || !strings.Contains(command, "systemctl reload nginx") || !strings.Contains(command, "had=0") || !strings.Contains(command, "backup") || !strings.Contains(command, "/etc/nginx/conf.d/server-panel-example-test.conf") || !strings.Contains(command, "example.test") {
		t.Fatalf("website command=%q err=%v", command, err)
	}
	listCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil || !strings.Contains(listCommand, "/etc/nginx/conf.d") {
		t.Fatalf("website list command=%q err=%v", listCommand, err)
	}
	statusCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "status"})
	if err != nil || !strings.Contains(statusCommand, "sudo -n nginx -t") {
		t.Fatalf("website status command=%q err=%v", statusCommand, err)
	}
	sslCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "ssl_status", Domain: "example.test"})
	if err != nil || !strings.Contains(sslCommand, "openssl x509") || !strings.Contains(sslCommand, "/etc/letsencrypt/live/example.test/fullchain.pem") {
		t.Fatalf("website ssl command=%q err=%v", sslCommand, err)
	}
	for _, action := range []string{"enable", "disable", "access_logs", "error_logs"} {
		request := protocol.OperationRequest{Area: "website", Action: action, Domain: "example.test", Confirm: action == "enable" || action == "disable"}
		command, commandErr := commandFor("linux", request)
		if commandErr != nil || command == "" {
			t.Fatalf("website %s command=%q err=%v", action, command, commandErr)
		}
	}
	if err := validate(protocol.OperationRequest{Area: "website", Action: "create", Domain: "example.test;rm", Root: "/var/www/example", Confirm: true}); err != ErrInvalidRequest {
		t.Fatalf("unsafe website domain=%v", err)
	}
}
