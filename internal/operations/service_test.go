package operations

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type operationAuditRecorder struct{ events []audit.Event }

func (r *operationAuditRecorder) Record(_ context.Context, event audit.Event) error {
	r.events = append(r.events, event)
	return nil
}

func TestMutationAuditRecordsDomainActionWithoutSensitiveConfiguration(t *testing.T) {
	recorder := &operationAuditRecorder{}
	service := &Service{Audit: recorder}
	request := protocol.OperationRequest{
		Area: "website", Action: "create", Domain: "site.acceptance.invalid",
		Root: "/home/ubuntu/www/site", Proxy: "http://127.0.0.1:9090", Confirm: true,
	}
	service.recordMutation(context.Background(), hosts.User{ID: "user-1", Role: "admin"}, "host-1", request, nil)
	service.recordMutation(context.Background(), hosts.User{ID: "user-1", Role: "admin"}, "host-1", request, errors.New("private execution detail"))
	service.recordMutation(context.Background(), hosts.User{ID: "user-1", Role: "admin"}, "host-1", protocol.OperationRequest{Area: "website", Action: "list"}, nil)
	if len(recorder.events) != 2 {
		t.Fatalf("audit event count = %d, want 2 mutation records", len(recorder.events))
	}
	if got := recorder.events[0]; got.Action != "host_operation.website.create" || got.HostID != "host-1" || got.Target != request.Domain || got.Outcome != "success" || strings.Contains(got.Message, request.Proxy) {
		t.Fatalf("success event contains incomplete or sensitive data: %#v", got)
	}
	if got := recorder.events[1]; got.Action != recorder.events[0].Action || got.Target != request.Domain || got.Outcome != "failed" || strings.Contains(got.Message, "private execution detail") {
		t.Fatalf("failure event contains incomplete or sensitive data: %#v", got)
	}
}

// Only a website that was created is handed on to be watched: a failed
// create, an update or a list is not.
func TestOnlyACreatedWebsiteIsHandedOnToBeWatched(t *testing.T) {
	seen := make(chan string, 4)
	service := &Service{SiteCreated: func(_ context.Context, user hosts.User, hostID string, request protocol.OperationRequest) {
		seen <- user.ID + " " + hostID + " " + request.Domain
	}}
	ctx, cancel := context.WithCancel(context.Background())
	user := hosts.User{ID: "user-1", Role: "admin"}
	service.afterSiteCreate(ctx, user, "host-1", protocol.OperationRequest{Area: "website", Action: "create", Domain: "failed.example.com"}, errors.New("nginx -t failed"))
	service.afterSiteCreate(ctx, user, "host-1", protocol.OperationRequest{Area: "website", Action: "update", Domain: "updated.example.com"}, nil)
	service.afterSiteCreate(ctx, user, "host-1", protocol.OperationRequest{Area: "cron", Action: "create", Domain: "cron.example.com"}, nil)
	// The request that created the site may end at once: the hook still runs.
	cancel()
	service.afterSiteCreate(ctx, user, "host-1", protocol.OperationRequest{Area: "website", Action: "create", Domain: "new.example.com"}, nil)
	if got := <-seen; got != "user-1 host-1 new.example.com" {
		t.Fatalf("handed on: %q", got)
	}
	if len(seen) != 0 {
		t.Fatalf("more than the created site was handed on")
	}
	(&Service{}).afterSiteCreate(context.Background(), user, "host-1", protocol.OperationRequest{Area: "website", Action: "create"}, nil)
}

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

func TestMutationPredicateMatchesConfirmationAndAuthorizationSurface(t *testing.T) {
	for _, action := range []string{"create", "update", "delete", "enable", "disable"} {
		request := protocol.OperationRequest{Area: "website", Action: action, Domain: "example.test", Root: "/var/www/example"}
		if !IsMutatingOperation(request) {
			t.Fatalf("website %s was not classified as mutating", action)
		}
		if err := validate(request); err != ErrConfirmation {
			t.Fatalf("website %s confirmation error=%v", action, err)
		}
		request.Confirm = true
		if err := validate(request); err != nil {
			t.Fatalf("website %s confirmed validation=%v", action, err)
		}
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

func TestStructuredProcessOutputIncludesStartTimeAndUptime(t *testing.T) {
	rows := ParseProcessOutput("  PID USER COMMAND %CPU %MEM ELAPSED STARTED\n  42 root nginx 1.2 0.4 3600 Mon Aug 25 12:34:56 2026\n")
	if len(rows) != 1 || rows[0].PID != 42 || rows[0].ElapsedSeconds != 3600 || rows[0].StartTime != "Mon Aug 25 12:34:56 2026" {
		t.Fatalf("process rows=%#v", rows)
	}
}

func TestStructuredWindowsJSONAdapters(t *testing.T) {
	processes := ParseProcessOutput(`[{"pid":42,"user":"","name":"worker","command":"worker","cpuPercent":12.5,"memoryPercent":1.25,"startTime":"2026-08-28T08:00:00Z","elapsedSeconds":3600}]`)
	if len(processes) != 1 || processes[0].PID != 42 || processes[0].Name != "worker" || processes[0].CPUPercent != 12.5 || processes[0].ElapsedSeconds != 3600 {
		t.Fatalf("windows process rows=%#v", processes)
	}
	ports := ParsePortOutput(`{"protocol":"TCP","localAddress":"127.0.0.1","localPort":8080,"remoteAddress":"0.0.0.0","remotePort":0,"state":"Listen","pid":42}`)
	if len(ports) != 1 || ports[0].Protocol != "TCP" || ports[0].LocalAddress != "127.0.0.1" || ports[0].LocalPort != 8080 || ports[0].PID != 42 {
		t.Fatalf("windows port rows=%#v", ports)
	}
}

func TestWindowsStructuredCommandsEmitJSON(t *testing.T) {
	processCommand, err := commandFor("windows", protocol.OperationRequest{Area: "processes", Action: "list"})
	if err != nil || !strings.Contains(processCommand, "ConvertTo-Json") || !strings.Contains(processCommand, "cpuPercent") || strings.Contains(processCommand, "Format-Table") {
		t.Fatalf("windows process command=%q err=%v", processCommand, err)
	}
	portCommand, err := commandFor("windows", protocol.OperationRequest{Area: "ports", Action: "list"})
	if err != nil || !strings.Contains(portCommand, "ConvertTo-Json") || !strings.Contains(portCommand, "localAddress") || strings.Contains(portCommand, "Format-Table") {
		t.Fatalf("windows port command=%q err=%v", portCommand, err)
	}
}

func TestStructuredPortOutputNormalizesEndpointsAndProcess(t *testing.T) {
	rows := ParsePortOutput("tcp LISTEN 0 128 0.0.0.0:8080 0.0.0.0:* users:((\"server\",pid=99,fd=7))\nudp UNCONN 0 0 [::1]:5353 *:* users:((\"dns\",pid=10,fd=2))\n")
	if len(rows) != 2 || rows[0].Protocol != "TCP" || rows[0].LocalAddress != "0.0.0.0" || rows[0].LocalPort != 8080 || rows[0].PID != 99 || rows[0].Process != "server" {
		t.Fatalf("port rows=%#v", rows)
	}
	if rows[1].LocalAddress != "::1" || rows[1].LocalPort != 5353 {
		t.Fatalf("ipv6 row=%#v", rows[1])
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

// Ending a process failed on Ubuntu with "kill: Illegal number: -": dash's
// built-in kill does not take "--" (found in acceptance, r390).
func TestTerminateUsesPOSIXKillThatDashAccepts(t *testing.T) {
	command, err := commandFor("linux", protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 4242, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if command != "sudo -n kill -s TERM 4242" || strings.Contains(command, " -- ") {
		t.Fatalf("terminate command %q", command)
	}
}

func TestCronAcceptsRealOneLineCommandsAndRejectsMultiline(t *testing.T) {
	for _, command := range []string{"echo ok\ntouch /tmp/pwned", "", "echo ok\rdate"} {
		if err := validate(protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: command, Confirm: true}); err != ErrInvalidRequest {
			t.Fatalf("cron command %q accepted: %v", command, err)
		}
	}
	if err := validate(protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * * *", Command: "date", Confirm: true}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("six-field schedule accepted: %v", err)
	}
	request := protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "tar czf /backup/www-$(date +%F).tgz /var/www >> /var/log/www-backup.log 2>&1", Confirm: true}
	if err := validate(request); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"enable", "disable"} {
		request := protocol.OperationRequest{Area: "cron", Action: action, Name: "nightly", Scope: "user", Confirm: true}
		if err := validate(request); err != nil {
			t.Fatalf("cron %s validation=%v", action, err)
		}
		command, commandErr := commandFor("linux", request)
		if commandErr != nil || !strings.Contains(command, "awk") {
			t.Fatalf("cron %s command=%q err=%v", action, command, commandErr)
		}
	}
	command, err := commandFor("linux", request)
	if err != nil || !strings.Contains(command, "crontab -") || !strings.Contains(command, "panel:nightly") {
		t.Fatalf("cron command = %q, %v", command, err)
	}
	// cron turns a bare % into a newline; the stored line must escape it.
	if !strings.Contains(command, `+\%F`) {
		t.Fatalf("percent not escaped for crontab: %q", command)
	}
}

func TestLinuxReadOnlyNetworkSecurityAndDatabaseCommandsAreFixed(t *testing.T) {
	for _, request := range []protocol.OperationRequest{
		{Area: "network", Action: "status"},
		{Area: "network", Action: "ports"},
		{Area: "security", Action: "scan"},
		{Area: "database", Action: "status"},
		{Area: "database", Action: "redis_status"},
		{Area: "database", Action: "postgres_status"},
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

func TestDatabaseReadOnlyProbesNeverAcceptCredentialsOrMutations(t *testing.T) {
	redis, err := commandFor("linux", protocol.OperationRequest{Area: "database", Action: "redis_status"})
	if err != nil || !strings.Contains(redis, "redis-cli") || strings.Contains(redis, "FLUSH") || strings.Contains(redis, "AUTH") {
		t.Fatalf("redis probe=%q err=%v", redis, err)
	}
	postgres, err := commandFor("linux", protocol.OperationRequest{Area: "database", Action: "postgres_status"})
	if err != nil || !strings.Contains(postgres, "pg_isready") || strings.Contains(postgres, "PGPASSWORD") {
		t.Fatalf("postgres probe=%q err=%v", postgres, err)
	}
}

func TestWebsiteCommandsUseValidatedNginxFields(t *testing.T) {
	request := protocol.OperationRequest{Area: "website", Action: "create", Domain: "example.test", Root: "/var/www/example", Confirm: true}
	if err := validate(request); err != nil {
		t.Fatal(err)
	}
	command, err := commandFor("linux", request)
	if err != nil || !strings.Contains(command, "nginx -t") || !strings.Contains(command, "systemctl reload-or-restart nginx") || !strings.Contains(command, "had=0") || !strings.Contains(command, "backup") || !strings.Contains(command, "/etc/nginx/conf.d/server-panel-example-test.conf") || !strings.Contains(command, "example.test") {
		t.Fatalf("website command=%q err=%v", command, err)
	}
	for _, required := range []string{
		`if ! sudo -n systemctl reload-or-restart nginx; then`,
		`else sudo -n rm -f -- "$target"; fi`,
		`rm -f -- "$tmp" "$backup"; exit 1; fi`,
	} {
		if !strings.Contains(command, required) {
			t.Fatalf("website reload failure does not restore staged state; missing %q in %q", required, command)
		}
	}
	listCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil || !strings.Contains(listCommand, "/etc/nginx/conf.d") || !strings.Contains(listCommand, "server-panel-*.conf.disabled") {
		t.Fatalf("website list command=%q err=%v", listCommand, err)
	}
	enableCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "enable", Domain: "example.test", Confirm: true})
	if err != nil || !strings.Contains(enableCommand, `sudo -n mv -- "$disabled" "$target"`) || !strings.Contains(enableCommand, `sudo -n mv -- "$target" "$disabled"`) || !strings.Contains(enableCommand, "website enable rollback reload failed") {
		t.Fatalf("website enable must restore the disabled config transactionally: command=%q err=%v", enableCommand, err)
	}
	disableCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "disable", Domain: "example.test", Confirm: true})
	if err != nil || !strings.Contains(disableCommand, `sudo -n mv -- "$target" "$disabled"`) || !strings.Contains(disableCommand, `sudo -n mv -- "$disabled" "$target"`) || !strings.Contains(disableCommand, "website disable rollback reload failed") {
		t.Fatalf("website disable must restore the active config on failure: command=%q err=%v", disableCommand, err)
	}
	deleteCommand, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "delete", Domain: "example.test", Confirm: true})
	if err != nil || !strings.Contains(deleteCommand, `sudo -n test -e "$target"`) || !strings.Contains(deleteCommand, `sudo -n test -e "$disabled"`) || !strings.Contains(deleteCommand, "website") || !strings.Contains(deleteCommand, ".delete.XXXXXX") || !strings.Contains(deleteCommand, "committed=1") {
		t.Fatalf("website delete must cover either state and retain rollback config: command=%q err=%v", deleteCommand, err)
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
	customPort := protocol.OperationRequest{Area: "website", Action: "create", Domain: "acceptance.example.test", Root: "/var/www/acceptance", Port: 43127, Confirm: true}
	if err := validate(customPort); err != nil {
		t.Fatalf("isolated website port rejected: %v", err)
	}
	customCommand, err := commandFor("linux", customPort)
	if err != nil || !strings.Contains(customCommand, "listen 43127;") || strings.Contains(customCommand, "listen 80;") {
		t.Fatalf("custom website port command=%q err=%v", customCommand, err)
	}
	for _, invalidPort := range []int{-1, 65536} {
		invalid := customPort
		invalid.Port = invalidPort
		if err := validate(invalid); err != ErrInvalidRequest {
			t.Fatalf("unsafe isolated website port %d accepted: %v", invalidPort, err)
		}
	}
	if err := validate(protocol.OperationRequest{Area: "website", Action: "delete", Domain: "acceptance.example.test", Port: 43127, Confirm: true}); err != ErrInvalidRequest {
		t.Fatalf("delete unexpectedly accepted a listener port: %v", err)
	}
	if err := validate(protocol.OperationRequest{Area: "services", Action: "status", Name: "nginx", Port: 43127}); err != ErrInvalidRequest {
		t.Fatalf("non-website operation accepted a port: %v", err)
	}
	standardTLS := customPort
	standardTLS.Port = 443
	if err := validate(standardTLS); err != nil {
		t.Fatalf("standard TLS port rejected: %v", err)
	}
	defaultPort, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "create", Domain: "default.example.test", Root: "/var/www/default", Confirm: true})
	if err != nil || !strings.Contains(defaultPort, "listen 80;") {
		t.Fatalf("omitted website port did not preserve port 80: %q err=%v", defaultPort, err)
	}
}

func TestWebsiteCreateRefusesAnExistingSite(t *testing.T) {
	create, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "create", Domain: "dup.example.com", Root: "/var/www/dup", Confirm: true})
	if err != nil || !strings.Contains(create, websiteExistsMessage) || !strings.Contains(create, "server-panel-dup-example-com.conf.disabled") {
		t.Fatalf("create must stop on an existing site: %v", err)
	}
	update, err := commandFor("linux", protocol.OperationRequest{Area: "website", Action: "update", Domain: "dup.example.com", Root: "/var/www/dup", Confirm: true})
	if err != nil || strings.Contains(update, websiteExistsMessage) {
		t.Fatalf("update must keep replacing the site: %v", err)
	}
	if !errors.Is(agentOperationError("operation failed", "x\n"+websiteExistsMessage+"\n"), ErrWebsiteExists) {
		t.Fatal("the Agent's output must map to ErrWebsiteExists")
	}
}

// CR-01: out-of-range schedule fields are refused before crontab sees them.
func TestCronScheduleRanges(t *testing.T) {
	for _, good := range []string{"* * * * *", "*/5 0-23 1,15 1-12/2 0-7", "0 3 * * 7", "59 23 31 12 6"} {
		if !safeCronSchedule(good) {
			t.Fatalf("%q refused", good)
		}
	}
	for _, bad := range []string{"61 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "5-2 * * * *", "1- * * * *"} {
		if safeCronSchedule(bad) {
			t.Fatalf("%q accepted", bad)
		}
	}
	err := validate(protocol.OperationRequest{Area: "cron", Action: "create", Name: "job", Schedule: "61 * * * *", Command: "true", Confirm: true})
	if !errors.Is(err, ErrCronSchedule) || !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err=%v", err)
	}
}
