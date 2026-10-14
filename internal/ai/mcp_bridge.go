package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MCP access tokens let an external MCP client (Claude Desktop, Cursor,
// another agent) use the panel's tools as a given user. Only a hash is
// stored; the token is shown once when it is created.

type MCPToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	UserID     string     `json:"userId"`
	Username   string     `json:"username,omitempty"`
	Scope      string     `json:"scope"` // read | operate
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

var ErrTokenInvalid = errorText("MCP access token is invalid or expired")

func (s *Service) CreateMCPToken(ctx context.Context, userID, username, name, scope string, ttl time.Duration) (MCPToken, string, error) {
	if !s.extensions() {
		return MCPToken{}, "", ErrUnavailable
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 || strings.TrimSpace(userID) == "" {
		return MCPToken{}, "", ErrInvalid
	}
	if scope != "operate" {
		scope = "read"
	}
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return MCPToken{}, "", err
	}
	secret := "spm_" + hex.EncodeToString(buffer)
	token := MCPToken{ID: uuidString(), Name: name, UserID: userID, Username: username, Scope: scope, Prefix: secret[:10], CreatedAt: s.cfg.Now().UTC()}
	if ttl > 0 {
		expires := token.CreatedAt.Add(ttl)
		token.ExpiresAt = &expires
	}
	data, _ := json.Marshal(token)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_mcp_tokens (id,token_hash,user_id,data) VALUES (?,?,?,?)`, token.ID, hashToken(secret), userID, string(data)); err != nil {
		return MCPToken{}, "", err
	}
	return token, secret, nil
}

func (s *Service) MCPTokens(ctx context.Context) ([]MCPToken, error) {
	if !s.extensions() {
		return []MCPToken{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM ai_mcp_tokens`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []MCPToken{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var item MCPToken
		if json.Unmarshal([]byte(data), &item) == nil {
			items = append(items, item)
		}
	}
	return items, rows.Err()
}

func (s *Service) DeleteMCPToken(ctx context.Context, id string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_mcp_tokens WHERE id=?`, id)
	return err
}

// MCPTokenUser resolves a presented token. It also stamps the last use.
func (s *Service) MCPTokenUser(ctx context.Context, secret string) (MCPToken, error) {
	if !s.extensions() || !strings.HasPrefix(strings.TrimSpace(secret), "spm_") {
		return MCPToken{}, ErrTokenInvalid
	}
	var data string
	if err := s.db.QueryRowContext(ctx, `SELECT data FROM ai_mcp_tokens WHERE token_hash=?`, hashToken(secret)).Scan(&data); err != nil {
		return MCPToken{}, ErrTokenInvalid
	}
	var token MCPToken
	if json.Unmarshal([]byte(data), &token) != nil {
		return MCPToken{}, ErrTokenInvalid
	}
	now := s.cfg.Now().UTC()
	if token.ExpiresAt != nil && now.After(*token.ExpiresAt) {
		return MCPToken{}, ErrTokenInvalid
	}
	if token.LastUsedAt == nil || now.Sub(*token.LastUsedAt) > time.Minute {
		token.LastUsedAt = &now
		if updated, err := json.Marshal(token); err == nil {
			_, _ = s.db.ExecContext(ctx, `UPDATE ai_mcp_tokens SET data=? WHERE id=?`, string(updated), token.ID)
		}
	}
	return token, nil
}

// ExposedTool is one panel tool as an MCP server lists it.
type ExposedTool struct {
	Name        string
	Description string
	Parameters  any
	ReadOnly    bool
	Risk        string
}

// ServerTools lists the tools an external MCP client may call for this user:
// read-only tools always, changing tools only with an "operate" token.
// External MCP tools are never re-exported.
func (s *Service) ServerTools(ctx context.Context, userID, role string, operate bool) []ExposedTool {
	if s == nil || s.local == nil {
		return nil
	}
	out := []ExposedTool{}
	for _, tool := range s.local(ctx, userID, role, "", "mcp-server") {
		if strings.HasPrefix(tool.Name, ExternalToolPrefix) || tool.Name == "memory_save" {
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
	return out
}

var (
	ErrToolNotExposed = errors.New("tool is not available to this token")
	ErrToolNeedsScope = errors.New("this call changes the host; it needs a token with the operate scope")
	ErrToolTooRisky   = errors.New("L3 destructive actions are never run through MCP; use the panel and confirm them there")
)

// CallServerTool runs a panel tool for an external MCP client. The client
// is responsible for asking its own user; the panel still refuses changes
// without the operate scope and never runs an L3 action this way.
func (s *Service) CallServerTool(ctx context.Context, userID, role, name string, arguments map[string]any, operate bool) (any, error) {
	if s == nil || s.local == nil {
		return nil, ErrUnavailable
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	for _, tool := range s.local(ctx, userID, role, "", "mcp-server") {
		if tool.Name != name || strings.HasPrefix(tool.Name, ExternalToolPrefix) || tool.Name == "memory_save" {
			continue
		}
		needsConfirm := !tool.ReadOnly
		if tool.NeedsConfirm != nil {
			needsConfirm = tool.NeedsConfirm(arguments)
		}
		if err := s.CheckHostAccess(ctx, toolHosts(arguments, "", true), needsConfirm); err != nil {
			return nil, err
		}
		if needsConfirm {
			if !operate || !strings.EqualFold(role, "admin") {
				return nil, ErrToolNeedsScope
			}
			risk := tool.Risk
			if tool.RiskFor != nil {
				risk = tool.RiskFor(arguments)
			}
			if risk == "L3" {
				return nil, ErrToolTooRisky
			}
		}
		return tool.Run(ctx, LocalCall{UserID: userID, Role: role, HostID: stringArgument(arguments, "hostId"), Arguments: arguments})
	}
	return nil, ErrToolNotExposed
}

// ExternalToolPrefix marks tools that come from an external MCP server.
const ExternalToolPrefix = "ext_"
