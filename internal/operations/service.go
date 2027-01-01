// Package operations exposes the closed Host Operations vocabulary through
// either an authorized Direct SSH connection or an authenticated Agent tunnel.
package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"net"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

var (
	ErrInvalidRequest = errors.New("operation request is invalid")
	ErrConfirmation   = errors.New("operation confirmation is required")
	ErrUnavailable    = errors.New("host operation is unavailable")
	ErrWebsiteACL     = errors.New("home website requires POSIX ACL software")
	ErrWebsiteExists  = errors.New("a website with this domain already exists")
	// ErrCronSchedule is an invalid request whose schedule is the problem.
	ErrCronSchedule = fmt.Errorf("%w: cron schedule", ErrInvalidRequest)
)

type Service struct {
	Hosts    *hosts.AccessResolver
	Direct   *remote.DirectResolver
	SSH      remote.Connector
	HostKey  ssh.HostKeyCallback
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
	Audit    audit.Recorder
	// SiteCreated runs after a website was created on a host, in the
	// background (it may resolve the domain): the panel starts watching
	// the new site with a probe (delivery plan 2.3).
	SiteCreated func(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest)
	// Guard keeps a recovery point before a delete (log-audit design LA7);
	// done is told the delete's outcome. An error refuses the delete.
	Guard func(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (done func(error), err error)
}

// ProtectedDelete reports the operations that delete something the
// recycle bin can give back: a website, a cron job, an open firewall port.
func ProtectedDelete(request protocol.OperationRequest) bool {
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	return (area == "website" || area == "cron") && action == "delete" || area == "firewall" && action == "close"
}

type Result struct {
	Area      string                  `json:"area"`
	Action    string                  `json:"action"`
	Output    string                  `json:"output,omitempty"`
	Source    string                  `json:"source"`
	Processes []protocol.ProcessEntry `json:"processes,omitempty"`
	Ports     []protocol.PortEntry    `json:"ports,omitempty"`
	ExitCode  int                     `json:"exitCode,omitempty"`
}

func (s *Service) Run(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (Result, error) {
	if s == nil || s.Hosts == nil {
		return Result{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Result{}, hosts.ErrDenied
	}
	if err := validate(request); err != nil {
		return Result{}, err
	}
	if IsMutatingOperation(request) {
		if err := hosts.RequireLevel(s.Hosts, user, hostID, OperationLevel(request)); err != nil {
			return Result{}, err
		}
	}
	var done func(error)
	if s.Guard != nil && ProtectedDelete(request) {
		if done, err = s.Guard(ctx, user, hostID, request); err != nil {
			s.recordMutation(ctx, user, hostID, request, err)
			return Result{}, err
		}
	}
	var result Result
	if host.ConnectionMode == "agent" {
		result, err = s.runAgent(ctx, user, host, request)
	} else {
		result, err = s.runDirect(ctx, user, host, request)
	}
	if done != nil {
		done(err)
	}
	s.recordMutation(ctx, user, hostID, request, err)
	s.afterSiteCreate(ctx, user, hostID, request, err)
	return result, err
}

// afterSiteCreate hands a website that was created to SiteCreated, in the
// background: the operation's answer never waits for it.
func (s *Service) afterSiteCreate(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest, operationErr error) {
	if operationErr != nil || s.SiteCreated == nil || !strings.EqualFold(strings.TrimSpace(request.Area), "website") || !strings.EqualFold(strings.TrimSpace(request.Action), "create") {
		return
	}
	go s.SiteCreated(context.WithoutCancel(ctx), user, hostID, request)
}

func (s *Service) recordMutation(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest, operationErr error) {
	if s == nil || s.Audit == nil || !IsMutatingOperation(request) {
		return
	}
	area := strings.ToLower(strings.TrimSpace(request.Area))
	action := strings.ToLower(strings.TrimSpace(request.Action))
	target := ""
	switch area {
	case "website", "cron", "services", "firewall":
		target = strings.TrimSpace(request.Domain)
		if area != "website" {
			target = strings.TrimSpace(request.Name)
		}
	case "processes":
		target = strconv.Itoa(request.PID)
	case "market":
		target = strings.TrimSpace(request.Name + " " + request.Version + " " + request.Job)
	case "desktop":
		target = strings.TrimSpace(request.Name)
	}
	outcome := "success"
	message := area + " " + action + " completed"
	if operationErr != nil {
		outcome = "failed"
		message = area + " " + action + " failed"
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{
		UserID: user.ID, Role: user.Role, Action: "host_operation." + area + "." + action,
		HostID: hostID, Target: target, Outcome: outcome, Message: message,
	})
}

// IsMutatingOperation is the single mutation predicate shared by validation,
// role enforcement, confirmation requirements, and audit/UI callers.
func IsMutatingOperation(request protocol.OperationRequest) bool {
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	if area == "services" {
		return action == "start" || action == "stop" || action == "restart" || action == "reload" || action == "enable" || action == "disable" || action == "manual" || action == "delayed"
	}
	if area == "processes" {
		return action == "terminate"
	}
	if area == "cron" {
		return action == "create" || action == "update" || action == "adopt" || action == "delete" || action == "run" || action == "enable" || action == "disable"
	}
	if area == "website" {
		return action == "create" || action == "update" || action == "delete" || action == "enable" || action == "disable" || action == "install" || action == "access" || action == "app_wordpress"
	}
	if area == "firewall" {
		return action == "open" || action == "close" || action == "block" || action == "toggle"
	}
	if area == "market" {
		return marketMutations[action]
	}
	if area == "desktop" {
		return isDesktopMutation(action)
	}
	if area == "agent" {
		return action == "upgrade"
	}
	if area == "exec" {
		return true
	}
	return false
}

func mutatingRequest(request protocol.OperationRequest) bool { return IsMutatingOperation(request) }

// OperationLevel is the host permission a change needs: deleting a site or
// task, killing a process, closing a port, uninstalling software, desktop
// accounts, Agent upgrades and arbitrary scripts need manage; other changes
// operate.
func OperationLevel(request protocol.OperationRequest) hosts.Level {
	if !IsMutatingOperation(request) {
		return hosts.LevelView
	}
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	switch {
	case area == "exec", area == "agent", area == "desktop", area == "cron":
		return hosts.LevelManage
	case action == "delete", action == "terminate", action == "uninstall", area == "firewall" && action == "close":
		return hosts.LevelManage
	case area == "market" && strings.Contains(action, "uninstall"):
		return hosts.LevelManage
	}
	return hosts.LevelOperate
}

func validate(request protocol.OperationRequest) error {
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	if area == "" || action == "" {
		return ErrInvalidRequest
	}
	if area != "website" && area != "network" && request.Port != 0 {
		return ErrInvalidRequest
	}
	if area != "website" && (request.Kind != "" || len(request.Allow) > 0 || request.AuthUser != "" || request.AuthHash != "" || request.RateLimit != 0) {
		return ErrInvalidRequest
	}
	if area == "network" {
		if err := validateNetworkRequest(request); err != nil {
			return err
		}
	}
	if area == "firewall" {
		if err := validateFirewallRequest(request); err != nil {
			return err
		}
	}
	if area == "market" {
		if err := validateMarketRequest(request); err != nil {
			return err
		}
	} else if request.Version != "" || request.Job != "" || request.Offset != 0 {
		return ErrInvalidRequest
	}
	if request.Name != "" {
		if area == "firewall" && action == "toggle" {
			if !safeFirewallRuleName(strings.TrimSpace(request.Name)) {
				return ErrInvalidRequest
			}
		} else if !safeName(request.Name) {
			return ErrInvalidRequest
		}
	}
	if request.User != "" && !safeName(request.User) {
		return ErrInvalidRequest
	}
	if request.PID < 0 {
		return ErrInvalidRequest
	}
	mutating := IsMutatingOperation(request)
	if area == "cron" {
		if err := validateCronRequest(request); err != nil {
			return err
		}
	}
	if area == "website" {
		if err := validateWebsiteRequest(request); err != nil {
			return err
		}
	}
	if area == "logs" && action != "read" {
		return ErrInvalidRequest
	}
	if area == "agent" {
		if err := validateAgentRequest(request); err != nil {
			return err
		}
	}
	if area == "exec" {
		if err := validateExecRequest(request); err != nil {
			return err
		}
	} else if request.TimeoutSeconds != 0 {
		return ErrInvalidRequest
	}
	if area == "desktop" {
		if err := validateDesktopRequest(request); err != nil {
			return err
		}
	} else if request.Secret != "" {
		return ErrInvalidRequest
	}
	if mutating && !request.Confirm {
		return ErrConfirmation
	}
	if area == "processes" && action == "terminate" && request.PID < 2 {
		return ErrInvalidRequest
	}
	return nil
}

// ValidateRequest exposes the shared closed-vocabulary validation to other
// transports (notably the Linux Agent helper) without exposing shell commands.
func ValidateRequest(request protocol.OperationRequest) error { return validate(request) }

// CommandFor returns a fixed platform command for tests and transport
// adapters. Callers still receive a closed command generated from validated
// structured fields; arbitrary shell text is never accepted.
func CommandFor(osName string, request protocol.OperationRequest) (string, error) {
	return commandFor(osName, request)
}

func validateCronRequest(request protocol.OperationRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	scope := strings.ToLower(strings.TrimSpace(request.Scope))
	if scope == "" {
		scope = "user"
	}
	if scope != "user" && scope != "system" {
		return ErrInvalidRequest
	}
	switch action {
	case "list":
		return nil
	case "logs":
		if strings.TrimSpace(request.Name) != "" && !safeCronName(request.Name) {
			return ErrInvalidRequest
		}
		return nil
	case "create", "update", "adopt":
		if action == "adopt" && scope == "system" {
			return ErrInvalidRequest
		}
		if scope == "system" && !safeCronUser(request.User) {
			return ErrInvalidRequest
		}
		if !safeCronSchedule(request.Schedule) {
			return ErrCronSchedule
		}
		if !safeCronName(request.Name) || !safeCronCommand(request.Command) {
			return ErrInvalidRequest
		}
	case "delete":
		if !safeCronName(request.Name) {
			return ErrInvalidRequest
		}
	case "enable", "disable":
		if !safeCronName(request.Name) {
			return ErrInvalidRequest
		}
	case "run":
		if !safeCronName(request.Name) || !safeCronCommand(request.Command) {
			return ErrInvalidRequest
		}
	default:
		return ErrInvalidRequest
	}
	return nil
}

func safeCronUser(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 32 {
		return false
	}
	for i, r := range value {
		if i == 0 {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_') {
				return false
			}
			continue
		}
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func safeCronName(value string) bool {
	return safeName(value) && len(value) <= 64
}

func safeCronSchedule(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return false
	}
	fields := strings.Fields(value)
	if len(fields) != 5 {
		return false
	}
	for index, field := range fields {
		for _, char := range field {
			if !(char == '*' || char == '/' || char == ',' || char == '-' || char >= '0' && char <= '9') {
				return false
			}
		}
		if !cronFieldInRange(field, cronRanges[index][0], cronRanges[index][1]) {
			return false
		}
	}
	return true
}

// cronRanges are the allowed values of minute, hour, day, month and weekday
// (0 and 7 are both Sunday).
var cronRanges = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}

// cronFieldInRange checks one field ("*", "*/5", "1-10/2", "3,7") against its
// range, so crontab never has to reject it (CR-01).
func cronFieldInRange(field string, low, high int) bool {
	for _, item := range strings.Split(field, ",") {
		base, step, stepped := strings.Cut(item, "/")
		if stepped {
			n, err := strconv.Atoi(step)
			if err != nil || n < 1 || n > high {
				return false
			}
		}
		if base == "*" {
			continue
		}
		from, to, ranged := strings.Cut(base, "-")
		a, err := strconv.Atoi(from)
		if err != nil || a < low || a > high {
			return false
		}
		if ranged {
			b, err := strconv.Atoi(to)
			if err != nil || b < a || b > high {
				return false
			}
		}
	}
	return true
}

// safeCronCommand accepts any single-line shell command. Creating, changing
// and running tasks are administrator-only and audited, and administrators
// already have a root terminal, so restricting tasks to echo/date only made
// the module unusable for real jobs (backups, cleanups) without adding any
// protection. One line is required because a crontab entry is one line.
func safeCronCommand(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && len(value) <= 1024 && !strings.ContainsAny(value, "\r\n\x00")
}

// crontabCommand escapes "%", which cron otherwise turns into a newline and
// feeds to the command as stdin.
func crontabCommand(command string) string {
	return strings.ReplaceAll(strings.TrimSpace(command), "%", `\%`)
}

// withoutCronEntry filters out exactly the entry tagged "# panel:<name>"
// (enabled or disabled); a prefix match would also drop "<name>2".
func withoutCronEntry(name string) string {
	return "awk -v m=" + shellQuote("# panel:"+name) + " '{ s = $0; sub(/ disabled$/, \"\", s); if (length(s) >= length(m) && substr(s, length(s) - length(m) + 1) == m) next; print }'"
}

func (s *Service) runDirect(ctx context.Context, user hosts.User, host hosts.Host, request protocol.OperationRequest) (Result, error) {
	if s.Direct == nil || s.SSH == nil || s.HostKey == nil {
		return Result{}, ErrUnavailable
	}
	connection, err := s.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return Result{}, err
	}
	client, err := s.SSH.Connect(ctx, connection, s.HostKey)
	if err != nil {
		return Result{}, err
	}
	defer client.Close()
	command, err := commandFor(host.OS, request)
	if err != nil {
		return Result{}, err
	}
	output, err := client.RunScript(ctx, command, MaxShellArgument)
	processes, ports := structuredOperation(request.Area, request.Action, output)
	result := Result{Area: request.Area, Action: request.Action, Output: output, Source: "direct", Processes: processes, Ports: ports}
	if err != nil {
		if request.Area == "website" && strings.Contains(output, "install POSIX ACL through Software before using a home website") {
			return result, ErrWebsiteACL
		}
		if request.Area == "website" && strings.Contains(output, websiteExistsMessage) {
			return result, ErrWebsiteExists
		}
		// `systemctl status` deliberately exits non-zero for an inactive or
		// failed unit. Preserve that diagnostic as a successful read so callers
		// can render the real service state instead of misclassifying it as an
		// unavailable host operation.
		if request.Area == "services" && request.Action == "status" && strings.TrimSpace(output) != "" {
			return result, nil
		}
		return result, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return result, nil
}

func (s *Service) runAgent(ctx context.Context, user hosts.User, host hosts.Host, request protocol.OperationRequest) (Result, error) {
	if s.Sessions == nil || s.Tunnel == nil {
		return Result{}, ErrUnavailable
	}
	session, err := s.Sessions.Open(ctx, user, host.ID, agentsession.Operations)
	if err != nil {
		return Result{}, err
	}
	defer s.Sessions.Close(session.ID)
	channel, err := s.Tunnel.Open(session)
	if err != nil {
		return Result{}, err
	}
	defer s.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(request)
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Operations), Payload: payload}); err != nil {
		return Result{}, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return Result{}, receiveErr
		}
		if frame.Type == "error" {
			return Result{}, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.OperationResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return Result{}, ErrUnavailable
		}
		if !response.Success && !serviceStatusAnswered(request, response.Output) {
			if response.Error == "" {
				return Result{}, ErrUnavailable
			}
			return Result{Area: response.Area, Action: response.Action, Output: response.Output, Source: "agent", Processes: response.Processes, Ports: response.Ports, ExitCode: response.ExitCode}, agentOperationError(response.Error, response.Output)
		}
		return Result{Area: response.Area, Action: response.Action, Output: response.Output, Source: "agent", Processes: response.Processes, Ports: response.Ports, ExitCode: response.ExitCode}, nil
	}
}

// serviceStatusAnswered reports a status query that produced a report:
// systemctl exits 3 for a stopped service, which is an answer and not a failure.
func serviceStatusAnswered(request protocol.OperationRequest, output string) bool {
	return strings.EqualFold(request.Area, "services") && strings.EqualFold(request.Action, "status") && strings.TrimSpace(output) != ""
}

// agentOperationError prefers what the command printed: the Agent's own error
// only says that the operation failed.
func agentOperationError(reason, output string) error {
	if strings.Contains(output, websiteExistsMessage) || strings.Contains(reason, websiteExistsMessage) {
		return ErrWebsiteExists
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	if tail := strings.TrimSpace(strings.Join(lines, " ")); tail != "" {
		return errors.New(tail)
	}
	return errors.New(reason)
}

func validateWebsiteRequest(request protocol.OperationRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if request.Port < 0 || request.Port > 65535 {
		return ErrInvalidRequest
	}
	if action == "list" || action == "status" || action == "access_logs" || action == "error_logs" || action == "install" {
		if request.Port != 0 {
			return ErrInvalidRequest
		}
		return nil
	}
	if !safeWebsiteDomain(request.Domain) {
		return ErrInvalidRequest
	}
	if action != "access" && (len(request.Allow) > 0 || request.AuthUser != "" || request.AuthHash != "" || request.RateLimit != 0) {
		return ErrInvalidRequest
	}
	if action != "create" && action != "update" && request.Kind != "" {
		return ErrInvalidRequest
	}
	if action == "config" || action == "delete" || action == "enable" || action == "disable" || action == "ssl_status" || action == "access_stats" {
		if request.Port != 0 {
			return ErrInvalidRequest
		}
		return nil
	}
	if action == "access" {
		return validateWebsiteAccess(request)
	}
	// app_wordpress puts the WordPress program files into a new site's
	// folder (a blueprint step, design B); never under a login user's home.
	if action == "app_wordpress" {
		if request.Port != 0 || !safeWebsiteRoot(request.Root) || strings.HasPrefix(request.Root, "/home/") || request.Proxy != "" {
			return ErrInvalidRequest
		}
		return nil
	}
	if action == "create" || action == "update" {
		if !safeWebsiteRoot(request.Root) && !safeWindowsWebsiteRoot(request.Root) || (request.Proxy != "" && !safeProxyTarget(request.Proxy)) {
			return ErrInvalidRequest
		}
		switch request.Kind {
		case "", "static", "proxy":
		case "php":
			if request.Proxy != "" || !safeWebsiteRoot(request.Root) {
				return ErrInvalidRequest
			}
		default:
			return ErrInvalidRequest
		}
		return nil
	}
	return ErrInvalidRequest
}

var (
	websiteAuthUser = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	websiteAuthHash = regexp.MustCompile(`^\$apr1\$[./0-9A-Za-z]{1,8}\$[./0-9A-Za-z]{22}$`)
)

// validateWebsiteAccess checks the access rules: at most 50 addresses or
// networks, a Basic Auth user (the hash is optional: without one the
// existing password stays) and a rate of at most 10000 requests a second.
func validateWebsiteAccess(request protocol.OperationRequest) error {
	if request.Port != 0 || request.Root != "" || request.Proxy != "" || len(request.Allow) > 50 || request.RateLimit < 0 || request.RateLimit > 10000 {
		return ErrInvalidRequest
	}
	for _, entry := range request.Allow {
		if _, _, err := net.ParseCIDR(entry); err != nil && net.ParseIP(entry) == nil {
			return ErrInvalidRequest
		}
	}
	if request.AuthUser != "" && !websiteAuthUser.MatchString(request.AuthUser) {
		return ErrInvalidRequest
	}
	if request.AuthHash != "" && (request.AuthUser == "" || !websiteAuthHash.MatchString(request.AuthHash)) {
		return ErrInvalidRequest
	}
	return nil
}

func safeWebsiteDomain(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 253 || strings.Contains(value, "..") {
		return false
	}
	for _, char := range value {
		if !(char == '.' || char == '-' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func safeWebsiteRoot(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || path.Clean(value) != value || len(value) > 512 {
		return false
	}
	for _, char := range value {
		if !(char == '/' || char == '.' || char == '-' || char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	if strings.HasPrefix(value, "/home/") {
		parts := strings.Split(value, "/")
		return len(parts) >= 5 && parts[2] != "" && parts[3] == "www"
	}
	return strings.HasPrefix(value, "/var/www/") || strings.HasPrefix(value, "/opt/server-panel/www/")
}

// safeWindowsWebsiteRoot accepts a drive path such as C:/www/example.com
// (forward slashes, as nginx for Windows reads them).
func safeWindowsWebsiteRoot(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) < 4 || len(value) > 512 || value[1] != ':' || value[2] != '/' || strings.Contains(value, "..") || strings.Contains(value, "//") || strings.HasSuffix(value, "/") {
		return false
	}
	if letter := value[0] | 0x20; letter < 'a' || letter > 'z' {
		return false
	}
	for _, char := range value[3:] {
		if !(char == '/' || char == '.' || char == '-' || char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func safeProxyTarget(value string) bool {
	value = strings.TrimSpace(value)
	if !(strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://")) || strings.ContainsAny(value, "\r\n;&|`$'\"") {
		return false
	}
	for _, char := range value {
		if !(char == ':' || char == '/' || char == '.' || char == '-' || char == '_' || char == '?' || char == '=' || char == '&' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func safeName(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char == '@' || char == ':' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func commandFor(osName string, request protocol.OperationRequest) (string, error) {
	if err := validate(request); err != nil {
		return "", err
	}
	if strings.Contains(strings.ToLower(osName), "windows") {
		return windowsCommand(request)
	}
	return unixCommand(request)
}

func unixCommand(request protocol.OperationRequest) (string, error) {
	if request.Area == "market" {
		return marketCommand(request)
	}
	name, pid := shellQuote(request.Name), fmt.Sprintf("%d", request.PID)
	var command string
	switch request.Area {
	case "overview":
		if request.Action != "get" {
			return "", ErrInvalidRequest
		}
		command = "uname -a; uptime; nproc; free -b; df -P; ss -s"
	case "services":
		switch request.Action {
		case "list":
			command = "systemctl list-units --type=service --all --no-legend --no-pager"
		case "status":
			command = "systemctl status --no-pager --full " + name
		case "start", "stop", "restart", "reload", "enable", "disable":
			command = "sudo -n systemctl " + request.Action + " " + name
		case "logs":
			command = "journalctl -u " + name + " -n 100 --no-pager"
		default:
			return "", ErrInvalidRequest
		}
	case "processes":
		switch request.Action {
		case "list":
			command = "ps -e -o pid= -o user:32= -o comm= -o %cpu= -o %mem= -o etimes= -o lstart= -o args= --sort=-%cpu | head -1000 | cut -c1-600"
		case "terminate":
			// POSIX form: dash's built-in kill (Ubuntu's /bin/sh) rejects "--".
			// When a process name is supplied, verify the PID still belongs to
			// that process before signaling so PID reuse during approval cannot
			// hit an unrelated process.
			if strings.TrimSpace(request.Name) != "" {
				command = `current=$(ps -p ` + pid + ` -o comm= 2>/dev/null | tr -d ' \t\r\n'); [ -n "$current" ] && [ "$current" = ` + name + ` ] || { echo "process name mismatch for PID ` + pid + `" >&2; exit 3; }; sudo -n kill -s TERM ` + pid
			} else {
				command = "sudo -n kill -s TERM " + pid
			}
		default:
			return "", ErrInvalidRequest
		}
	case "ports":
		switch request.Action {
		case "list":
			command = "ss -tulpen"
		case "connections":
			command = "ss -tunap"
		default:
			return "", ErrInvalidRequest
		}
	case "firewall":
		return firewallCommand(request)
	case "network":
		if IsNetworkTool(request.Action) {
			return networkToolCommand(request)
		}
		switch request.Action {
		case "status":
			command = "ip -brief address; ip route; (resolvectl status 2>/dev/null || cat /etc/resolv.conf)"
		case "interfaces":
			command = "ip -details address"
		case "routes":
			command = "ip route"
		case "dns":
			command = "(resolvectl status 2>/dev/null || cat /etc/resolv.conf)"
		case "ports":
			command = "ss -lntup"
		case "connections":
			command = "ss -tunap"
		default:
			return "", ErrInvalidRequest
		}
	case "security":
		if request.Action != "scan" {
			return "", ErrInvalidRequest
		}
		command = "printf '%s\\n' '[ssh]' ; (sshd -T 2>/dev/null | grep -E '^(permitrootlogin|passwordauthentication|pubkeyauthentication) ' || true); printf '%s\\n' '[failed-services]' ; (systemctl --failed --no-legend --no-pager || true); printf '%s\\n' '[listening]' ; ss -lntup; printf '%s\\n' '[failed-logins]' ; (lastb -n 20 2>/dev/null || true)"
	case "database":
		switch request.Action {
		case "status":
			// One "service <unit> <state>" row per known unit and one
			// "version <engine> <text>" row per installed client.
			// Tarball and hosting-panel (BaoTa) installs keep their binaries off
			// PATH, and the server version comes from the running mysqld, not
			// the client ("mysql Ver 15.1" is a client protocol number).
			command = databaseSearchPath + databaseServiceStatusScript +
				"v=$( { b=$(readlink -f /proc/$(pgrep -xo 'mysqld|mariadbd')/exe 2>/dev/null) && [ -x \"$b\" ] && \"$b\" --version; } 2>/dev/null || mysqld --version 2>/dev/null || mariadbd --version 2>/dev/null || mysql --version 2>/dev/null) && printf 'version mysql %s\\n' \"$v\"; v=$(psql --version 2>/dev/null) && printf 'version postgresql %s\\n' \"$v\"; v=$(redis-server --version 2>/dev/null) && printf 'version redis %s\\n' \"$v\"; true"
		case "redis_status":
			// Read-only, unauthenticated probes only. Redis instances that require
			// authentication report their availability without exposing a secret.
			command = databaseSearchPath + "printf '%s\\n' '[redis-service]' ; (systemctl is-active redis-server 2>/dev/null || true); printf '%s\\n' '[redis-version]' ; (redis-server --version 2>/dev/null || true); printf '%s\\n' '[redis-info]' ; (redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning INFO server 2>/dev/null || true); (redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning INFO memory 2>/dev/null || true); (redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning INFO clients 2>/dev/null || true); (redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning INFO persistence 2>/dev/null || true)"
		case "postgres_status":
			// Do not attempt a password-bearing connection in the generic
			// operations surface; this is an installation/readiness probe.
			command = databaseSearchPath + "printf '%s\\n' '[postgres-service]' ; (systemctl is-active postgresql 2>/dev/null || true); printf '%s\\n' '[postgres-version]' ; (psql --version 2>/dev/null || true); printf '%s\\n' '[postgres-readiness]' ; (pg_isready -h 127.0.0.1 -p 5432 2>/dev/null || true)"
		default:
			return "", ErrInvalidRequest
		}
	case "logs":
		if request.Action != "read" {
			return "", ErrInvalidRequest
		}
		if request.Name != "" {
			command = "journalctl -u " + name + " -n 100 --no-pager"
		} else {
			command = "journalctl -n 100 --no-pager"
		}
	case "cron":
		return cronCommand(request)
	case "website":
		return websiteCommand(request)
	default:
		return "", ErrInvalidRequest
	}
	return command, nil
}

// websiteListScript prints one tab-separated "site" row per panel-managed
// nginx config (domain, enabled, port, root, proxy, file), one "nginx" row
// (installed|missing|foreign, systemd state) and, when Apache is running, an
// "apache" row (unit, state, name-based virtual hosts).
const websiteListScript = `for f in /etc/nginx/conf.d/server-panel-*.conf /etc/nginx/conf.d/server-panel-*.conf.disabled; do
  [ -f "$f" ] || continue
  name=${f##*/}; enabled=1; case "$name" in *.disabled) enabled=0 ;; esac
  domain=$(sed -n 's/^[[:space:]]*server_name[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$f" | head -n 1)
  port=$(sed -n 's/^[[:space:]]*listen[[:space:]][[:space:]]*\([0-9][0-9]*\).*/\1/p' "$f" | head -n 1)
  root=$(sed -n 's/^[[:space:]]*root[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$f" | head -n 1)
  proxy=$(sed -n 's/.*proxy_pass[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$f" | head -n 1)
  k8s=$(sed -n 's/^# server-panel-k8s: *//p' "$f" | head -n 1)
  kind=; grep -q fastcgi_pass "$f" && kind=php
  slug=${name#server-panel-}; slug=${slug%.disabled}; slug=${slug%.conf}; rules=/etc/nginx/server-panel.d/$slug/access.conf
  auth=; allow=; rate=
  if [ -r "$rules" ]; then auth=$(sed -n 's/^# auth-user: *//p' "$rules" | head -n 1); allow=$(sed -n 's/^allow \(.*\);$/\1/p' "$rules" | tr '\n' ',' | sed 's/,$//'); rate=$(sed -n 's/^# rate: *//p' "$rules" | head -n 1); fi
  printf 'site\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$domain" "$enabled" "$port" "$root" "$proxy" "$name" "$k8s" "$kind" "$auth" "$allow" "$rate"
done
N=nginx; S=nginx
if command -v nginx >/dev/null 2>&1; then installed=installed
elif [ -x ` + marketNginx + `/sbin/nginx ]; then installed=installed; N=` + marketNginx + `/sbin/nginx; S=$(basename "$(ls /etc/systemd/system/sp-nginx-*.service 2>/dev/null | head -n 1)" .service)
else installed=missing; fi
state=$(systemctl is-active "$S" 2>/dev/null); [ -n "$state" ] || state=unknown
# An nginx that is running but not on PATH belongs to another tool (BaoTa,
# a source build under /www/server, ...). The panel must neither manage nor
# reinstall it, because a second nginx would fight it for ports 80/443.
foreign=
if [ "$installed" = missing ]; then
  # A container's nginx shows up here too, but it does not hold the host's ports.
  for pid in $(pgrep -x nginx 2>/dev/null); do
    grep -qE 'docker|containerd|kubepods|libpod|lxc' "/proc/$pid/cgroup" 2>/dev/null && continue
    foreign=$(readlink "/proc/$pid/exe" 2>/dev/null); [ -n "$foreign" ] || foreign=nginx; break
  done
  [ -n "$foreign" ] || foreign=$(ls /www/server/nginx/sbin/nginx 2>/dev/null)
  [ -z "$foreign" ] || installed=foreign
fi
printf 'nginx\t%s\t%s\t%s\n' "$installed" "$state" "$foreign"
# Apache serving the host's sites holds ports 80/443. The panel's sites run
# on nginx, so say so instead of offering to install a second web server.
apache=
for u in apache2 httpd; do
  if [ "$(systemctl is-active "$u" 2>/dev/null)" = active ]; then apache=$u; break; fi
  for pid in $(pgrep -x "$u" 2>/dev/null); do
    grep -qE 'docker|containerd|kubepods|libpod|lxc' "/proc/$pid/cgroup" 2>/dev/null && continue
    apache=$u; break
  done
  [ -z "$apache" ] || break
done
if [ -n "$apache" ]; then
  vhosts=$({ apache2ctl -S 2>/dev/null || apachectl -S 2>/dev/null || httpd -S 2>/dev/null; } | grep -c namevhost)
  printf 'apache\t%s\tactive\t%s\n' "$apache" "${vhosts:-0}"
fi
# The whole effective configuration, so sites that existed before the panel
# (or were written by hand) are visible too; each line is tagged "T<TAB>".
if [ "$installed" = installed ]; then "$N" -T 2>/dev/null | head -n 5000 | sed 's/^/T\t/'; fi`

// marketNginx is where the software market keeps its Nginx.
const marketNginx = market.AppsRoot + "/nginx/current"

// adoptMarketNginx lets the website module, which works with the system layout
// (nginx on PATH, the nginx unit, /etc/nginx/conf.d), run sites on the market
// Nginx when the host has no other one. Uninstalling the market Nginx removes
// the two links again.
const adoptMarketNginx = `if ! command -v nginx >/dev/null 2>&1 && sudo -n test -x ` + marketNginx + `/sbin/nginx; then printf '%s' ` + "'" + `conf=` + marketNginx + `/conf/nginx.conf; grep -q /etc/nginx/conf.d/server-panel- "$conf" || sed -i "/^http *{/a\\    include /etc/nginx/conf.d/server-panel-*.conf;" "$conf"; mkdir -p /etc/nginx/conf.d /var/log/nginx; ln -sf ` + marketNginx + `/sbin/nginx /usr/sbin/nginx; unit=$(ls /etc/systemd/system/sp-nginx-*.service 2>/dev/null | head -n 1); if [ -n "$unit" ] && [ ! -e /etc/systemd/system/nginx.service ]; then ln -s "$unit" /etc/systemd/system/nginx.service; systemctl daemon-reload; fi` + "'" + ` | sudo -n sh; fi; `

// WebsitePaths are the files a website delete removes: its Nginx config
// (enabled or disabled), its access rules and its certificates.
func WebsitePaths(domain string) []string {
	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(domain)), ".", "-")
	config := "/etc/nginx/conf.d/server-panel-" + slug + ".conf"
	return []string{config, config + ".disabled", "/etc/nginx/server-panel.d/" + slug, "/etc/nginx/server-panel-ssl/" + slug}
}

// CronPath is a system-scope cron job's file.
func CronPath(name string) string { return "/etc/cron.d/server-panel-" + name }

const websiteExistsMessage = "website already exists; edit it instead"

func websiteCommand(request protocol.OperationRequest) (string, error) {
	if err := validateWebsiteRequest(request); err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	domain := strings.ToLower(strings.TrimSpace(request.Domain))
	slug := strings.ReplaceAll(domain, ".", "-")
	// conf.d is the portable nginx include root used by RPM-based systems
	// (including OpenCloudOS). Debian-style sites-available/sites-enabled
	// directories are not guaranteed to exist on a Direct SSH target.
	fileName := "/etc/nginx/conf.d/server-panel-" + slug + ".conf"
	switch action {
	case "list":
		return websiteListScript, nil
	case "status":
		return "sudo -n nginx -t", nil
	case "access_logs":
		return "for file in /var/log/nginx/" + slug + ".access.log /var/log/nginx/access.log; do if sudo -n test -r \"$file\"; then sudo -n tail -n 100 -- \"$file\"; break; fi; done", nil
	case "error_logs":
		return "for file in /var/log/nginx/" + slug + ".error.log /var/log/nginx/error.log; do if sudo -n test -r \"$file\"; then sudo -n tail -n 100 -- \"$file\"; break; fi; done", nil
	case "config":
		return "sudo -n cat -- " + shellQuote(fileName), nil
	case "access_stats":
		return websiteStatsCommand(slug), nil
	case "access":
		return websiteAccessCommand(request, slug), nil
	case "ssl_status":
		certFile := "/etc/letsencrypt/live/" + domain + "/fullchain.pem"
		return "if sudo -n test -r " + shellQuote(certFile) + "; then sudo -n openssl x509 -in " + shellQuote(certFile) + " -noout -subject -issuer -dates; else printf '%s\\n' 'certificate is not configured'; fi", nil
	case "create", "update":
		port := request.Port
		if port == 0 {
			port = 80
		}
		content := websiteSiteContent(request, domain, slug, port)
		prepareRoot := adoptMarketNginx + "command -v nginx >/dev/null 2>&1 || { echo 'nginx is not installed; install it from Software first' >&2; exit 1; }; "
		if request.Proxy == "" {
			prepareRoot += "root=" + shellQuote(request.Root) + "; if [ \"$(readlink -m -- \"$root\")\" != \"$root\" ]; then echo 'website root contains a symlink or unexpected path' >&2; exit 1; fi; "
			if strings.HasPrefix(request.Root, "/home/") {
				// Never elevate creation of paths controlled by the login user.
				prepareRoot += "home=$(getent passwd \"$(id -u)\" | cut -d: -f6); case \"$root\" in \"$home/www/\"*) ;; *) echo 'website root is outside the authenticated home' >&2; exit 1 ;; esac; mkdir -p -- \"$root\"; test -d \"$root\"; worker=$(ps -C nginx -o user= | awk '$1 != \"root\" {print $1; exit}'); case \"$worker\" in www-data|nginx) ;; *) echo 'website worker identity unavailable' >&2; exit 1 ;; esac; command -v setfacl >/dev/null || { echo 'install POSIX ACL through Software before using a home website' >&2; exit 1; }; getfacl -p -- \"$home\" > \"$aclBackup\"; if ! getfacl -cp -- \"$home\" | grep -q \"^user:$worker:\"; then setfacl -n -m \"u:$worker:--x\" -- \"$home\"; aclChanged=1; aclAfter=$(getfacl -p -- \"$home\"); fi; sudo -n -u \"$worker\" test -x \"$root\" || { echo 'website worker traversal denied by existing permissions' >&2; exit 1; }; "
			} else {
				page := "<!doctype html><meta charset=utf-8><title>" + domain + "</title><h1>" + domain + "</h1><p>Site created by Server Panel.</p>\n"
				// umask 022 and root:root: the broker's own umask and group would
				// otherwise leave the new root unreadable to the nginx workers.
				prepareRoot += "umask 022; if ! sudo -n test -d \"$root\"; then sudo -n mkdir -p -- \"$root\" && sudo -n chown root:root -- \"$root\"; fi; if ! sudo -n test -e \"$root/index.html\"; then printf '%s' " + shellQuote(page) + " | sudo -n tee -- \"$root/index.html\" >/dev/null && sudo -n chown root:root -- \"$root/index.html\"; fi; "
			}
		}
		// Create never replaces a site: a second "create" with the same
		// domain would silently overwrite its root or proxy.
		if action == "create" {
			prepareRoot = "if sudo -n test -e " + shellQuote(fileName) + " || sudo -n test -e " + shellQuote(fileName+".disabled") + "; then echo '" + websiteExistsMessage + "' >&2; exit 1; fi; " + prepareRoot
		}
		phpStep := ""
		if request.Kind == "php" && request.Proxy == "" {
			phpStep = phpSocketStep(slug)
		}
		tmp := "/tmp/server-panel-" + slug + ".XXXXXX.conf"
		backup := "/tmp/server-panel-" + slug + ".XXXXXX.bak"
		rollback := `if [ "$had" = 1 ]; then sudo -n cp -- "$backup" "$target"; else sudo -n rm -f -- "$target"; fi`
		// Stage the candidate, retain the previous file/link, validate the
		// complete nginx configuration, and reload only after validation. Any
		// validation or reload failure restores the previous site and removes
		// this operation's staging files.
		cleanup := `cleanup() { rc=$?; trap - EXIT; if [ "$rc" != 0 ] && [ "$aclChanged" = 1 ] && [ "$(getfacl -p -- "$home")" = "$aclAfter" ]; then if ! setfacl --restore="$aclBackup"; then echo 'website ACL rollback failed' >&2; rc=1; fi; fi; rm -f -- "$tmp"; if [ -n "$backup" ]; then rm -f -- "$backup"; fi; if [ -n "$aclBackup" ]; then rm -f -- "$aclBackup"; fi; exit "$rc"; }; trap cleanup EXIT; `
		command := "set -eu; backup=; aclBackup=; aclChanged=0; aclAfter=; home=; tmp=$(mktemp " + shellQuote(tmp) + "); " + cleanup + "backup=$(mktemp " + shellQuote(backup) + "); aclBackup=$(mktemp " + shellQuote(backup) + "); " + prepareRoot + "target=" + shellQuote(fileName) + "; had=0; if sudo -n test -e \"$target\"; then sudo -n cp -- \"$target\" \"$backup\"; had=1; fi; printf '%s' " + shellQuote(content) + " > \"$tmp\"; " + phpStep + "sudo -n cp -- \"$tmp\" \"$target\"; if ! sudo -n nginx -t; then " + rollback + "; rm -f -- \"$tmp\" \"$backup\"; exit 1; fi; if ! sudo -n systemctl reload-or-restart nginx; then " + rollback + "; rm -f -- \"$tmp\" \"$backup\"; exit 1; fi; sudo -n systemctl enable nginx >/dev/null 2>&1 || true; rm -f -- \"$tmp\" \"$backup\""
		return command, nil
	case "app_wordpress":
		return wordpressFilesScript(request.Root), nil
	case "enable":
		disabled := fileName + ".disabled"
		return "set -eu; target=" + shellQuote(fileName) + "; disabled=" + shellQuote(disabled) + "; if sudo -n test -f \"$disabled\"; then if sudo -n test -e \"$target\"; then echo 'conflicting enabled and disabled website configs' >&2; exit 1; fi; sudo -n mv -- \"$disabled\" \"$target\"; if ! sudo -n nginx -t; then sudo -n mv -- \"$target\" \"$disabled\"; exit 1; fi; if ! sudo -n systemctl reload nginx; then sudo -n mv -- \"$target\" \"$disabled\"; sudo -n systemctl reload nginx || echo 'website enable rollback reload failed' >&2; exit 1; fi; else if ! sudo -n test -f \"$target\"; then echo 'website config not found' >&2; exit 1; fi; sudo -n nginx -t && sudo -n systemctl reload nginx; fi", nil
	case "disable":
		disabled := fileName + ".disabled"
		return "set -eu; target=" + shellQuote(fileName) + "; disabled=" + shellQuote(disabled) + "; if sudo -n test -f \"$disabled\"; then if sudo -n test -e \"$target\"; then echo 'conflicting enabled and disabled website configs' >&2; exit 1; fi; sudo -n nginx -t && sudo -n systemctl reload nginx; exit; fi; if ! sudo -n test -f \"$target\"; then echo 'website config not found' >&2; exit 1; fi; sudo -n mv -- \"$target\" \"$disabled\"; if ! sudo -n nginx -t; then sudo -n mv -- \"$disabled\" \"$target\"; exit 1; fi; if ! sudo -n systemctl reload nginx; then sudo -n mv -- \"$disabled\" \"$target\"; sudo -n systemctl reload nginx || echo 'website disable rollback reload failed' >&2; exit 1; fi", nil
	case "delete":
		disabled := fileName + ".disabled"
		backupPattern := "/tmp/server-panel-" + slug + ".delete.XXXXXX"
		return "set -eu; target=" + shellQuote(fileName) + "; disabled=" + shellQuote(disabled) + "; backup=; state=; committed=0; cleanup() { rc=$?; trap - EXIT; if [ \"$committed\" != 1 ] && [ -n \"$backup\" ] && sudo -n test -e \"$backup\"; then if [ \"$state\" = enabled ] && ! sudo -n test -e \"$target\"; then sudo -n mv -- \"$backup\" \"$target\" || rc=1; elif [ \"$state\" = disabled ] && ! sudo -n test -e \"$disabled\"; then sudo -n mv -- \"$backup\" \"$disabled\" || rc=1; else sudo -n rm -f -- \"$backup\" || rc=1; fi; sudo -n systemctl reload nginx || rc=1; elif [ -n \"$backup\" ]; then sudo -n rm -f -- \"$backup\" || rc=1; fi; exit \"$rc\"; }; trap cleanup EXIT; if sudo -n test -e \"$target\" && sudo -n test -e \"$disabled\"; then echo 'conflicting enabled and disabled website configs' >&2; exit 1; fi; backup=$(sudo -n mktemp " + shellQuote(backupPattern) + "); if sudo -n test -e \"$target\"; then state=enabled; sudo -n mv -- \"$target\" \"$backup\"; elif sudo -n test -e \"$disabled\"; then state=disabled; sudo -n mv -- \"$disabled\" \"$backup\"; else committed=1; exit 0; fi; if ! sudo -n nginx -t; then exit 1; fi; if ! sudo -n systemctl reload nginx; then exit 1; fi; committed=1; sudo -n rm -rf -- " + shellQuote("/etc/nginx/server-panel.d/"+slug) + " " + shellQuote("/etc/nginx/server-panel-ssl/"+slug) + " || true; staging=" + shellQuote("/etc/nginx/conf.d/sp-staging-"+slug+".conf") + "; if sudo -n test -e \"$staging\"; then sudo -n rm -f -- \"$staging\" && sudo -n systemctl reload nginx || true; fi", nil
	default:
		return "", ErrInvalidRequest
	}
}

// wordpressFilesScript downloads the current WordPress release into a site
// folder that holds nothing but the panel's placeholder page, and gives it to
// the PHP-FPM user so WordPress's own setup can write wp-config.php. It never
// touches a folder with other files in it; a folder that already holds
// WordPress is left as it is. Database passwords are not passed: the setup
// page asks for them, and the panel keeps them in its credential store.
func wordpressFilesScript(root string) string {
	const source = "https://wordpress.org/latest.tar.gz"
	return "set -eu; root=" + shellQuote(root) + "; " +
		"if sudo -n test -f \"$root/wp-includes/version.php\"; then echo 'WordPress is already in this folder'; exit 0; fi; " +
		"if sudo -n test -d \"$root\" && [ -n \"$(sudo -n find \"$root\" -mindepth 1 -maxdepth 1 ! -name index.html | head -n 1)\" ]; then echo 'the site folder is not empty; WordPress was not copied into it' >&2; exit 1; fi; " +
		"tmp=$(mktemp -d); trap 'rm -rf -- \"$tmp\"' EXIT; " +
		"if command -v curl >/dev/null 2>&1; then curl -fsSL --max-time 300 -o \"$tmp/wp.tar.gz\" " + source + "; else wget -q -T 300 -O \"$tmp/wp.tar.gz\" " + source + "; fi; " +
		"tar -xzf \"$tmp/wp.tar.gz\" -C \"$tmp\"; test -f \"$tmp/wordpress/wp-includes/version.php\"; " +
		"umask 022; sudo -n mkdir -p -- \"$root\"; sudo -n rm -f -- \"$root/index.html\"; sudo -n cp -a -- \"$tmp/wordpress/.\" \"$root/\"; " +
		"owner=$(ps -eo user=,comm= | awk '$2 ~ /^php-fpm/ && $1 != \"root\" {print $1; exit}'); [ -n \"$owner\" ] || owner=www-data; id \"$owner\" >/dev/null 2>&1 || owner=nginx; " +
		"sudo -n chown -R \"$owner\":\"$owner\" -- \"$root\"; " +
		"printf 'WordPress %s copied to %s\\n' \"$(sed -n \"s/^\\$wp_version = '\\(.*\\)';/\\1/p\" \"$root/wp-includes/version.php\" 2>/dev/null)\" \"$root\""
}

func cronCommand(request protocol.OperationRequest) (string, error) {
	if err := validateCronRequest(request); err != nil {
		return "", err
	}
	action, scope := strings.ToLower(strings.TrimSpace(request.Action)), strings.ToLower(strings.TrimSpace(request.Scope))
	if scope == "" {
		scope = "user"
	}
	name := shellQuote(request.Name)
	if scope == "system" {
		path := "/etc/cron.d/server-panel-" + request.Name
		switch action {
		case "list":
			return "grep -H '' /etc/crontab /etc/cron.d/* 2>/dev/null || true", nil
		case "logs":
			return "(journalctl -u cron -n 100 --no-pager 2>/dev/null || journalctl -u crond -n 100 --no-pager 2>/dev/null || true)", nil
		case "create", "update":
			return "printf '%s %s %s # panel:%s\\n' " + shellQuote(request.Schedule) + " " + shellQuote(request.User) + " " + shellQuote(crontabCommand(request.Command)) + " " + name + " | sudo -n tee " + shellQuote(path) + " >/dev/null && sudo -n chmod 0644 " + shellQuote(path), nil
		case "delete":
			return "sudo -n rm -f -- " + shellQuote(path), nil
		case "disable":
			return "if sudo -n test -f " + shellQuote(path) + "; then sudo -n mv -- " + shellQuote(path) + " " + shellQuote(path+".disabled") + "; fi", nil
		case "enable":
			return "if sudo -n test -f " + shellQuote(path+".disabled") + "; then sudo -n mv -- " + shellQuote(path+".disabled") + " " + shellQuote(path) + "; fi", nil
		case "run":
			return request.Command, nil
		}
	}
	marker := "# panel:" + request.Name
	quotedMarker := shellQuote(marker)
	switch action {
	case "list":
		return "crontab -l 2>/dev/null || true", nil
	case "logs":
		return "(journalctl -u cron -n 100 --no-pager 2>/dev/null || journalctl -u crond -n 100 --no-pager 2>/dev/null || true)", nil
	case "create", "update":
		return "{ crontab -l 2>/dev/null | " + withoutCronEntry(request.Name) + " || true; printf '%s %s # panel:%s\\n' " + shellQuote(request.Schedule) + " " + shellQuote(crontabCommand(request.Command)) + " " + name + "; } | crontab -", nil
	case "adopt":
		// Take over a line the panel did not create: the first active line
		// equal (up to spacing) to "schedule command" is replaced by the same
		// job tagged as a panel task. Nothing changes when it is not found.
		target := strings.Join(strings.Fields(request.Schedule+" "+crontabCommand(request.Command)), " ")
		return "set -e; tmp=$(mktemp); trap 'rm -f \"$tmp\"' EXIT; " +
			"if ! crontab -l 2>/dev/null | T=" + shellQuote(target) + " awk 'BEGIN { done = 0; t = ENVIRON[\"T\"] } { s = $0; gsub(/[ \\t]+/, \" \", s); sub(/^ /, \"\", s); sub(/ $/, \"\", s); if (!done && s == t) { done = 1; next } print } END { if (!done) exit 3 }' > \"$tmp\"; then echo 'the original cron line was not found; nothing changed' >&2; exit 3; fi; " +
			"printf '%s %s # panel:%s\\n' " + shellQuote(request.Schedule) + " " + shellQuote(crontabCommand(request.Command)) + " " + name + " >> \"$tmp\"; crontab \"$tmp\"", nil
	case "delete":
		return "{ crontab -l 2>/dev/null | " + withoutCronEntry(request.Name) + " || true; } | crontab -", nil
	case "disable":
		return "{ crontab -l 2>/dev/null | awk -v marker=" + quotedMarker + " 'index($0, marker) && $0 !~ / disabled$/ { print \"# \" $0 \" disabled\"; next } { print }' || true; } | crontab -", nil
	case "enable":
		return "{ crontab -l 2>/dev/null | awk -v marker=" + shellQuote(marker+" disabled") + " 'index($0, marker) { sub(/^# /, \"\", $0); sub(/ disabled$/, \"\", $0); print; next } { print }' || true; } | crontab -", nil
	case "run":
		return request.Command, nil
	default:
		return "", ErrInvalidRequest
	}
}

func windowsCommand(request protocol.OperationRequest) (string, error) {
	name, pid := powershellQuote(request.Name), fmt.Sprintf("%d", request.PID)
	var command string
	switch request.Area {
	case "overview":
		if request.Action != "get" {
			return "", ErrInvalidRequest
		}
		command = "Get-CimInstance Win32_OperatingSystem | Select Caption,LastBootUpTime,TotalVisibleMemorySize,FreePhysicalMemory | Format-List; Get-NetTCPConnection -ErrorAction SilentlyContinue | Measure-Object"
	case "services":
		switch request.Action {
		case "list":
			command = "Get-Service | Select Name,Status,DisplayName | Format-Table -AutoSize"
		case "status":
			command = "Get-Service -Name " + name + " | Format-List Name,Status,DisplayName"
		case "start", "stop", "restart", "reload":
			serviceAction := request.Action
			// Windows has no separate service reload primitive; map the
			// capability to the fixed restart operation.
			if serviceAction == "reload" {
				serviceAction = "restart"
			}
			command = serviceAction + "-Service -Name " + name
		case "enable", "manual", "delayed", "disable":
			command = WindowsServiceActionCommand(request.Action, name)
		case "logs":
			command = "Get-WinEvent -LogName System -MaxEvents 100 | Format-List TimeCreated,Id,ProviderName,Message"
		default:
			return "", ErrInvalidRequest
		}
	case "processes":
		switch request.Action {
		case "list":
			command = WindowsProcessCommand()
		case "terminate":
			if strings.TrimSpace(request.Name) != "" {
				command = `$p = Get-Process -Id ` + pid + ` -ErrorAction Stop; if ($p.ProcessName -ne ` + name + ` -and ($p.ProcessName + '.exe') -ne ` + name + `) { throw 'process name mismatch for PID ` + pid + `' }; Stop-Process -Id ` + pid
			} else {
				command = "Stop-Process -Id " + pid
			}
		default:
			return "", ErrInvalidRequest
		}
	case "logs":
		if request.Action != "read" {
			return "", ErrInvalidRequest
		}
		command = "Get-WinEvent -LogName System -MaxEvents 100 | Format-List TimeCreated,Id,ProviderName,Message"
	case "ports":
		if request.Action != "list" && request.Action != "connections" {
			return "", ErrInvalidRequest
		}
		command = WindowsPortCommand()
	default:
		return "", ErrInvalidRequest
	}
	return command, nil
}

var shellQuote = shellquote.Quote
var powershellQuote = shellquote.PowerShell

// databaseSearchPath appends the usual off-PATH database install directories
// (upstream tarballs, BaoTa, panel-installed packages) to PATH.
const databaseSearchPath = `for d in /usr/local/mysql/bin /usr/local/mysql-*/bin /usr/local/mariadb/bin /www/server/mysql/bin /opt/server-panel/software/mysql*/bin /opt/server-panel/software/mariadb*/bin /usr/local/pgsql/bin /www/server/pgsql/bin /usr/pgsql-*/bin /www/server/redis/src; do [ -d "$d" ] && PATH="$PATH:$d"; done; export PATH; `

// Discover loaded versioned units and real database processes. A missing
// conventional unit is not evidence that a custom installation is stopped.
const databaseServiceStatusScript = `units="mysqld mysql mariadb postgresql redis redis-server mongod"
extra=$(systemctl list-unit-files --type=service --no-legend --no-pager 2>/dev/null | awk '$1 ~ /^(postgresql|mysql|mysqld|mariadb|redis|mongod)[@.-]/ {print $1}')
for service in $units $extra; do
 load=$(systemctl show "$service" -p LoadState --value 2>/dev/null)
 if [ "$load" = loaded ]; then state=$(systemctl is-active "$service" 2>/dev/null || true); else state=unknown; fi
 service=${service%.service}
 printf 'service %s %s\n' "$service" "$state"
done
pgrep -x 'mysqld|mariadbd' >/dev/null 2>&1 && printf 'service mysql active\n'
pgrep -x postgres >/dev/null 2>&1 && printf 'service postgresql active\n'
pgrep -x redis-server >/dev/null 2>&1 && printf 'service redis active\n'
pgrep -x mongod >/dev/null 2>&1 && printf 'service mongod active\n'
v=$(mongod --version 2>/dev/null | head -n 1) && [ -n "$v" ] && printf 'version mongodb %s\n' "$v"
true; `
