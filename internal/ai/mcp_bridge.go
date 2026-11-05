package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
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
	MCPTokenPolicy
}

// MCPTokenPolicy narrows what a token may do beyond its scope. Empty lists
// mean no restriction of that kind.
type MCPTokenPolicy struct {
	// Hosts the token may touch; with any set, tools that are not about one
	// host (fleet-wide views) are hidden too.
	Hosts []string `json:"hosts,omitempty"`
	// Clusters and Projects (namespaces) bind the token to K8s: with any
	// set, only the K8s tools are listed, for those clusters and projects.
	Clusters []string `json:"clusters,omitempty"`
	Projects []string `json:"projects,omitempty"`
	// Tools the token may list and call.
	Tools []string `json:"tools,omitempty"`
	// AllowedIPs are addresses or CIDR ranges the token may be used from.
	AllowedIPs []string `json:"allowedIps,omitempty"`
	// RatePerMinute caps calls; zero means the default.
	RatePerMinute int `json:"ratePerMinute,omitempty"`
	// Approval holds every change for an administrator to approve in the
	// panel instead of running it when the client asks.
	Approval bool `json:"approval,omitempty"`
}

// DefaultMCPRate is the per-token call limit when a token sets none.
const DefaultMCPRate = 60

var ErrTokenInvalid = errorText("MCP access token is invalid or expired")

func cleanList(values []string, limit int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] || len(value) > 200 {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// normalizePolicy validates a policy; an unparseable address is an error
// rather than silently dropped, since dropping it would widen access.
func normalizePolicy(policy MCPTokenPolicy) (MCPTokenPolicy, error) {
	policy.Hosts = cleanList(policy.Hosts, 200)
	policy.Tools = cleanList(policy.Tools, 200)
	policy.Clusters = cleanList(policy.Clusters, 50)
	policy.Projects = cleanList(policy.Projects, 200)
	policy.AllowedIPs = cleanList(policy.AllowedIPs, 50)
	for _, entry := range policy.AllowedIPs {
		if _, _, err := net.ParseCIDR(entry); err != nil && net.ParseIP(entry) == nil {
			return MCPTokenPolicy{}, ErrInvalid
		}
	}
	if policy.RatePerMinute < 0 || policy.RatePerMinute > 1000 {
		return MCPTokenPolicy{}, ErrInvalid
	}
	return policy, nil
}

// AllowsIP reports whether the token may be used from this address.
func (p MCPTokenPolicy) AllowsIP(address string) bool {
	if len(p.AllowedIPs) == 0 {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(address))
	if ip == nil {
		return false
	}
	for _, entry := range p.AllowedIPs {
		if _, network, err := net.ParseCIDR(entry); err == nil && network.Contains(ip) {
			return true
		}
		if allowed := net.ParseIP(entry); allowed != nil && allowed.Equal(ip) {
			return true
		}
	}
	return false
}

// Rate is the token's calls per minute.
func (p MCPTokenPolicy) Rate() int {
	if p.RatePerMinute > 0 {
		return p.RatePerMinute
	}
	return DefaultMCPRate
}

func (p MCPTokenPolicy) allowsTool(name string) bool {
	if len(p.Tools) == 0 {
		return true
	}
	for _, tool := range p.Tools {
		if tool == name {
			return true
		}
	}
	return false
}

func (p MCPTokenPolicy) allowsHosts(hostIDs []string) bool {
	if len(p.Hosts) == 0 {
		return true
	}
	if len(hostIDs) == 0 {
		return false
	}
	for _, id := range hostIDs {
		found := false
		for _, allowed := range p.Hosts {
			if allowed == id {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// hostParameter reports whether a tool takes a hostId argument.
func hostParameter(parameters any) bool {
	schema, _ := parameters.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	_, ok := properties["hostId"]
	return ok
}

// UpdateMCPTokenPolicy replaces a token's restrictions.
func (s *Service) UpdateMCPTokenPolicy(ctx context.Context, id string, policy MCPTokenPolicy) (MCPToken, error) {
	if !s.extensions() {
		return MCPToken{}, ErrUnavailable
	}
	policy, err := normalizePolicy(policy)
	if err != nil {
		return MCPToken{}, err
	}
	var data string
	if err := s.db.QueryRowContext(ctx, `SELECT data FROM ai_mcp_tokens WHERE id=?`, id).Scan(&data); err != nil {
		return MCPToken{}, ErrNotFound
	}
	var token MCPToken
	if json.Unmarshal([]byte(data), &token) != nil {
		return MCPToken{}, ErrNotFound
	}
	token.MCPTokenPolicy = policy
	updated, _ := json.Marshal(token)
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_mcp_tokens SET data=? WHERE id=?`, string(updated), id); err != nil {
		return MCPToken{}, err
	}
	return token, nil
}

func (s *Service) CreateMCPToken(ctx context.Context, userID, username, name, scope string, ttl time.Duration, policies ...MCPTokenPolicy) (MCPToken, string, error) {
	if !s.extensions() {
		return MCPToken{}, "", ErrUnavailable
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 || strings.TrimSpace(userID) == "" {
		return MCPToken{}, "", ErrInvalid
	}
	var policy MCPTokenPolicy
	if len(policies) > 0 {
		var err error
		if policy, err = normalizePolicy(policies[0]); err != nil {
			return MCPToken{}, "", err
		}
	}
	if scope != "operate" {
		scope = "read"
	}
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return MCPToken{}, "", err
	}
	secret := "spm_" + hex.EncodeToString(buffer)
	token := MCPToken{ID: uuidString(), Name: name, UserID: userID, Username: username, Scope: scope, Prefix: secret[:10], CreatedAt: s.cfg.Now().UTC(), MCPTokenPolicy: policy}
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
			_, _ = s.db.ExecContext(ctx, `UPDATE ai_mcp_tokens SET data=? WHERE id=? AND data=?`, string(updated), token.ID, data)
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

// ExternalToolPrefix marks tools that come from an external MCP server.
const ExternalToolPrefix = "ext_"

// AllowsGlobalResource refuses unscoped resources for a token confined to
// hosts, clusters, projects or an unrelated tool catalogue.
func (p MCPTokenPolicy) AllowsGlobalResource(tool string) bool {
	return len(p.Hosts) == 0 && len(p.Clusters) == 0 && len(p.Projects) == 0 && p.allowsTool(tool)
}

func (s *Service) approvalIdentity(ctx context.Context, id string) (MCPToken, string, error) {
	var data string
	if err := s.db.QueryRowContext(ctx, `SELECT data FROM ai_mcp_tokens WHERE id=?`, id).Scan(&data); err != nil {
		return MCPToken{}, "", ErrTokenInvalid
	}
	var token MCPToken
	if json.Unmarshal([]byte(data), &token) != nil || token.Scope != "operate" || (token.ExpiresAt != nil && !token.ExpiresAt.After(s.cfg.Now())) {
		return MCPToken{}, "", ErrTokenInvalid
	}
	if s.cfg.ResolveUser == nil {
		return MCPToken{}, "", ErrUnavailable
	}
	role, err := s.cfg.ResolveUser(ctx, token.UserID)
	if err != nil || (role != "admin" && role != "member") {
		return MCPToken{}, "", ErrActionDenied
	}
	return token, role, nil
}
