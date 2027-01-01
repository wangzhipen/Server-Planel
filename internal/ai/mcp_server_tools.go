package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

// The panel's tools as an external MCP client sees them, narrowed by the
// token: its scope (read or operate), and its policy (hosts, tools, and
// whether changes wait for an administrator's approval in the panel).

var (
	ErrToolNotExposed = errors.New("tool is not available to this token")
	ErrToolNeedsScope = errors.New("this call changes the host; it needs a token with the operate scope")
	// ErrToolTooRisky is kept for callers that still name it; L3 calls are
	// now held for an administrator's approval instead of refused.
	ErrToolTooRisky   = errors.New("L3 destructive actions need an administrator's approval in the panel")
	ErrHostNotAllowed = errors.New("this token is not allowed to use that host")
)

// ServerTools lists the tools for a token without a policy (kept for
// callers that only know the scope).
func (s *Service) ServerTools(ctx context.Context, userID, role string, operate bool) []ExposedTool {
	scope := map[bool]string{true: "operate", false: "read"}[operate]
	return s.ServerToolsFor(ctx, MCPToken{UserID: userID, Scope: scope}, role)
}

// ServerToolsFor lists the tools an external MCP client may call with this
// token: read-only tools always, changing tools only with the operate scope,
// and only those its policy admits. External MCP tools are never re-exported.
func (s *Service) ServerToolsFor(ctx context.Context, token MCPToken, role string) []ExposedTool {
	if s == nil || s.local == nil {
		return nil
	}
	return exposedTools(s.local(ctx, token.UserID, role, "", "mcp-server"), token)
}

func exposedTools(tools []LocalTool, token MCPToken) []ExposedTool {
	operate := token.Scope == "operate"
	out := []ExposedTool{}
	for _, tool := range tools {
		if strings.HasPrefix(tool.Name, ExternalToolPrefix) || tool.Name == "memory_save" || !token.allowsTool(tool.Name) {
			continue
		}
		// A host-bound token sees only tools about one host.
		if len(token.Hosts) > 0 && !hostParameter(tool.Parameters) {
			continue
		}
		if token.k8sScope(operate).bound() && !clusterParameter(tool.Parameters) {
			continue
		}
		readOnly := tool.ReadOnly
		if !readOnly && !operate && tool.NeedsConfirm == nil {
			continue
		}
		risk := tool.Risk
		if risk == "" {
			risk = map[bool]string{true: "L1", false: "L2"}[readOnly]
		}
		out = append(out, ExposedTool{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters, ReadOnly: readOnly, Risk: risk})
	}
	if agentRunExposed(token) {
		out = append(out, agentRunDefinition())
	}
	return out
}

// CallServerTool runs a tool for a token without a policy.
func (s *Service) CallServerTool(ctx context.Context, userID, role, name string, arguments map[string]any, operate bool) (any, error) {
	scope := map[bool]string{true: "operate", false: "read"}[operate]
	return s.CallServerToolFor(ctx, MCPToken{UserID: userID, Scope: scope}, "", role, name, arguments)
}

// CallServerToolFor runs a panel tool for an external MCP client. The panel
// refuses changes without the operate scope or outside the token's hosts.
// An L3 (destructive) action always waits for an administrator's approval
// in the panel, and with an approval policy every change does.
func (s *Service) CallServerToolFor(ctx context.Context, token MCPToken, username, role, name string, arguments map[string]any) (any, error) {
	if s == nil || s.local == nil {
		return nil, ErrUnavailable
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	if !token.allowsTool(name) {
		return nil, ErrToolNotExposed
	}
	if name == agentRunTool {
		return s.runAgentForToken(ctx, token, role, arguments)
	}
	tools := s.local(ctx, token.UserID, role, "", "mcp-server")
	for _, tool := range tools {
		if tool.Name != name || strings.HasPrefix(tool.Name, ExternalToolPrefix) || tool.Name == "memory_save" {
			continue
		}
		hosts := toolHosts(arguments, "", true)
		if len(token.Hosts) > 0 && (!hostParameter(tool.Parameters) || !token.allowsHosts(hosts)) {
			return nil, ErrHostNotAllowed
		}
		scope := token.k8sScope(token.Scope == "operate")
		if scope.bound() && (!clusterParameter(tool.Parameters) || !scope.AllowsCluster(stringArgument(arguments, "clusterId"))) {
			return nil, ErrClusterNotAllowed
		}
		ctx = WithK8sScope(ctx, scope)
		needsConfirm := !tool.ReadOnly
		if tool.NeedsConfirm != nil {
			needsConfirm = tool.NeedsConfirm(arguments)
		}
		if err := s.CheckHostAccess(ctx, hosts, needsConfirm); err != nil {
			return nil, err
		}
		call := LocalCall{UserID: token.UserID, Role: role, HostID: stringArgument(arguments, "hostId"), Arguments: arguments}
		if !needsConfirm {
			if needsPanelInventory(name) {
				inventory := map[string]PanelToolInfo{}
				allowed := map[string]bool{}
				for _, exposed := range exposedTools(tools, token) {
					allowed[exposed.Name] = exposed.ReadOnly || token.Scope == "operate"
				}
				for _, candidate := range tools {
					if allowed[candidate.Name] {
						inventory[candidate.Name] = DescribePanelTool(candidate)
					}
				}
				ctx = context.WithValue(ctx, panelInventoryKey{}, inventory)
			}
			return tool.Run(ctx, call)
		}
		if token.Scope != "operate" || strings.EqualFold(role, "readonly") {
			return nil, ErrToolNeedsScope
		}
		risk := tool.Risk
		if tool.RiskFor != nil {
			risk = tool.RiskFor(arguments)
		}
		if !isL3(risk) && !token.Approval && !tool.AlwaysAsk && (tool.Pinned == nil || !tool.Pinned(arguments)) {
			value, err, change := s.applyChange(ctx, tool, call, "", risk, "mcp")
			return withChange(value, change), err
		}
		summary := ""
		if tool.Prepare != nil {
			prepared, normalized, err := tool.Prepare(ctx, call)
			if err != nil {
				return nil, err
			}
			summary = prepared
			if normalized != nil {
				arguments = normalized
			}
		}
		approval, err := s.queueMCPApproval(ctx, MCPApproval{TokenID: token.ID, TokenName: token.Name, UserID: token.UserID, Username: username, Role: role, Tool: name, Arguments: arguments, Summary: summary, Risk: firstNonEmpty(risk, "L2"), HostIDs: hosts, K8sScope: &scope})
		if err != nil {
			return nil, err
		}
		s.announceMCPApproval(approval)
		message := "这个修改已提交到面板，等管理员在「AI 与扩展 → 待批准」中批准后才会执行。用 mcp_approval_status 查询结果。"
		if risk == "L3" {
			message = "这是高危（L3）操作，已提交到面板等待管理员授权（「AI 与扩展 → 待批准」），批准后才会执行。用 mcp_approval_status 查询结果。"
		}
		return map[string]any{"status": "pending_approval", "risk": risk, "approvalId": approval.ID, "expiresAt": approval.CreatedAt.Add(mcpApprovalTTL), "message": message}, nil
	}
	return nil, ErrToolNotExposed
}

// MCPApproval is a change an external MCP client asked for under a token
// whose policy holds changes for approval.
type MCPApproval struct {
	ID         string         `json:"id"`
	TokenID    string         `json:"tokenId"`
	TokenName  string         `json:"tokenName"`
	UserID     string         `json:"userId"`
	Username   string         `json:"username,omitempty"`
	Role       string         `json:"role"`
	Tool       string         `json:"tool"`
	Arguments  map[string]any `json:"arguments"`
	Summary    string         `json:"summary,omitempty"`
	Risk       string         `json:"risk"`
	HostIDs    []string       `json:"hostIds,omitempty"`
	K8sScope   *K8sScope      `json:"k8sScope,omitempty"`
	Status     string         `json:"status"` // pending | running | done | failed | rejected | expired
	Result     any            `json:"result,omitempty"`
	Error      string         `json:"error,omitempty"`
	CreatedAt  time.Time      `json:"createdAt"`
	DecidedAt  *time.Time     `json:"decidedAt,omitempty"`
	DecidedBy  string         `json:"decidedBy,omitempty"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
}

const (
	mcpApprovalTTL       = 30 * time.Minute
	mcpApprovalRetention = 7 * 24 * time.Hour
	mcpApprovalPrefix    = "mcp-approval:"
)

var ErrApprovalClosed = errorText("这个请求已经处理过或已过期")

func (s *Service) saveMCPApproval(ctx context.Context, approval MCPApproval) error {
	return s.SetSetting(ctx, mcpApprovalPrefix+approval.ID, approval)
}

func (s *Service) queueMCPApproval(ctx context.Context, approval MCPApproval) (MCPApproval, error) {
	if !s.extensions() {
		return MCPApproval{}, ErrUnavailable
	}
	approval.ID = uuidString()
	approval.Status = "pending"
	approval.CreatedAt = s.cfg.Now().UTC()
	return approval, s.saveMCPApproval(ctx, approval)
}

// announceMCPApproval tells the notification channels (a phone with push
// on included) that a change waits for an administrator. Like the
// assistant's own waiting changes, the message only links to the panel's
// list; it carries no way to approve.
func (s *Service) announceMCPApproval(approval MCPApproval) {
	notify := s.confirmHooks.Notify
	if notify == nil {
		return
	}
	title := "MCP 修改等待批准 / An MCP change waits for approval"
	text := fmt.Sprintf("%s\n风险 %s · %s · 令牌 %s\n请在面板「AI 与扩展 → 待批准」中批准或拒绝，30 分钟内不处理会过期。\nApprove or reject it in the panel; it expires in 30 minutes.", clipRunes(firstNonEmpty(strings.TrimSpace(approval.Summary), approval.Tool), 300), approval.Risk, approval.Tool, approval.TokenName)
	notify(approval.UserID, title, text, "/mcp?tab=approvals")
}

// expire marks a pending approval past its window as expired.
func (s *Service) expire(ctx context.Context, approval *MCPApproval) {
	if approval.Status == "pending" && s.cfg.Now().Sub(approval.CreatedAt) > mcpApprovalTTL {
		approval.Status = "expired"
		_ = s.saveMCPApproval(ctx, *approval)
	}
}

// MCPApprovals lists approvals, newest first, dropping week-old ones.
func (s *Service) MCPApprovals(ctx context.Context) ([]MCPApproval, error) {
	if !s.extensions() {
		return []MCPApproval{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM ai_settings WHERE key LIKE ?`, mcpApprovalPrefix+"%")
	if err != nil {
		return nil, err
	}
	var items []MCPApproval
	var stale []string
	for rows.Next() {
		var key, value string
		if rows.Scan(&key, &value) != nil {
			continue
		}
		var item MCPApproval
		if json.Unmarshal([]byte(value), &item) != nil {
			continue
		}
		if s.cfg.Now().Sub(item.CreatedAt) > mcpApprovalRetention {
			stale = append(stale, key)
			continue
		}
		items = append(items, item)
	}
	rows.Close()
	for _, key := range stale {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_settings WHERE key=?`, key)
	}
	for i := range items {
		s.expire(ctx, &items[i])
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	if items == nil {
		items = []MCPApproval{}
	}
	return items, nil
}

// RecoverMCPApprovals closes the approved calls a restart cut off: they run in
// memory, so they would otherwise show "running" for good.
func (s *Service) RecoverMCPApprovals(ctx context.Context) {
	items, err := s.MCPApprovals(ctx)
	if err != nil {
		log.Printf("ai: recover MCP approvals: %v", err)
		return
	}
	for _, item := range items {
		if item.Status != "running" {
			continue
		}
		finished := s.cfg.Now().UTC()
		item.Status, item.Error, item.FinishedAt = "failed", "面板重启时中断，执行结果未知，请确认后重新发起 / interrupted by a panel restart; the outcome is unknown", &finished
		if err := s.saveMCPApproval(ctx, item); err != nil {
			log.Printf("ai: recover MCP approval %s: %v", item.ID, err)
		}
	}
}

// MCPApprovalFor returns one approval to the token that asked for it.
func (s *Service) MCPApprovalFor(ctx context.Context, tokenID, id string) (MCPApproval, error) {
	var approval MCPApproval
	if err := s.Setting(ctx, mcpApprovalPrefix+strings.TrimSpace(id), &approval); err != nil || approval.ID == "" || approval.TokenID != tokenID {
		return MCPApproval{}, ErrNotFound
	}
	s.expire(ctx, &approval)
	return approval, nil
}

// DecideMCPApproval approves (and runs, in the background) or rejects a
// held change. The call runs as the token's owner, with host access and
// risk checked again at that moment.
func (s *Service) DecideMCPApproval(ctx context.Context, id string, approve bool, decidedBy string) (MCPApproval, error) {
	var approval MCPApproval
	var original string
	if !s.extensions() {
		return MCPApproval{}, ErrUnavailable
	}
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM ai_settings WHERE key=?`, mcpApprovalPrefix+strings.TrimSpace(id)).Scan(&original); err != nil {
		return MCPApproval{}, ErrNotFound
	}
	if err := json.Unmarshal([]byte(original), &approval); err != nil || approval.ID == "" {
		return MCPApproval{}, ErrNotFound
	}
	s.expire(ctx, &approval)
	if approval.Status != "pending" {
		return approval, ErrApprovalClosed
	}
	now := s.cfg.Now().UTC()
	approval.DecidedAt, approval.DecidedBy = &now, decidedBy
	if !approve {
		approval.Status = "rejected"
		return approval, s.claimMCPApproval(ctx, approval, original)
	}
	approval.Status = "running"
	if err := s.claimMCPApproval(ctx, approval, original); err != nil {
		return MCPApproval{}, err
	}
	go s.runMCPApproval(approval)
	return approval, nil
}

func (s *Service) runMCPApproval(approval MCPApproval) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	finish := func(result any, err error) {
		finished := s.cfg.Now().UTC()
		approval.FinishedAt = &finished
		if err != nil {
			approval.Status, approval.Error = "failed", truncate(redact(err.Error()), 500)
		} else {
			approval.Status, approval.Result = "done", boundedToolResult(mcp.FilterSensitive(result), 20000)
		}
		_ = s.saveMCPApproval(context.Background(), approval)
	}
	token, role, err := s.approvalIdentity(ctx, approval.TokenID)
	if err != nil || token.UserID != approval.UserID || role != approval.Role {
		if err == nil {
			err = ErrActionDenied
		}
		finish(nil, err)
		return
	}
	if !token.allowsTool(approval.Tool) || !token.allowsHosts(approval.HostIDs) {
		finish(nil, ErrToolNotExposed)
		return
	}
	// Re-evaluate the current token scope, never the approval-time snapshot.
	scope := token.k8sScope(true)
	if scope.bound() && !scope.AllowsCluster(stringArgument(approval.Arguments, "clusterId")) {
		finish(nil, ErrClusterNotAllowed)
		return
	}
	if len(scope.Projects) > 0 && !scope.AllowsNamespace(stringArgument(approval.Arguments, "namespace")) {
		finish(nil, ErrClusterNotAllowed)
		return
	}
	approval.Role = role
	approval.K8sScope = &scope
	if s.local == nil {
		finish(nil, ErrUnavailable)
		return
	}
	for _, tool := range s.local(ctx, approval.UserID, approval.Role, "", "mcp-server") {
		if tool.Name != approval.Tool {
			continue
		}
		if err := s.CheckHostAccess(ctx, approval.HostIDs, true); err != nil {
			finish(nil, err)
			return
		}
		if approval.K8sScope != nil {
			ctx = WithK8sScope(ctx, *approval.K8sScope)
		}
		value, err, change := s.applyChange(ctx, tool, LocalCall{UserID: approval.UserID, Role: approval.Role, HostID: stringArgument(approval.Arguments, "hostId"), Arguments: approval.Arguments}, approval.Summary, approval.Risk, "mcp")
		finish(withChange(value, change), err)
		return
	}
	finish(nil, ErrToolNotExposed)
}

func (s *Service) claimMCPApproval(ctx context.Context, approval MCPApproval, original string) error {
	updated, err := json.Marshal(approval)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE ai_settings SET value=? WHERE key=? AND value=?`, string(updated), mcpApprovalPrefix+approval.ID, original)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrApprovalClosed
	}
	return nil
}
