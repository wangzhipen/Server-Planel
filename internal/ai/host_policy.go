package ai

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Host AI access levels. "full" (the default) lets the AI read the host and
// propose confirmed changes; "readonly" allows reads only; "off" keeps the
// AI away from the host entirely. The levels are enforced on every tool
// call, on confirmation, for external MCP clients and for automation.
const (
	HostAIFull     = "full"
	HostAIReadOnly = "readonly"
	HostAIOff      = "off"
)

const hostPolicyKey = "host.policy"

var (
	ErrHostAIOff      = errorText("AI access to this host is turned off (an administrator can change it under AI 助手 → AI 运维中心 → 主机权限)")
	ErrHostAIReadOnly = errorText("AI is read-only on this host; changes are not allowed (an administrator can change it under AI 助手 → AI 运维中心 → 主机权限)")
)

type hostPolicyCache struct {
	mu     sync.Mutex
	values map[string]string
	loaded time.Time
	failed bool
}

// HostPolicies returns the hosts whose AI access is not "full".
func (s *Service) HostPolicies(ctx context.Context) map[string]string {
	if s == nil {
		return map[string]string{}
	}
	s.hostPolicy.mu.Lock()
	defer s.hostPolicy.mu.Unlock()
	if s.hostPolicy.values != nil && time.Since(s.hostPolicy.loaded) < 15*time.Second {
		return copyPolicies(s.hostPolicy.values)
	}
	values := map[string]string{}
	if err := s.Setting(ctx, hostPolicyKey, &values); err != nil || !validPolicies(values) {
		// Retain the last known configuration for display/recovery, but deny
		// access until the persisted policy can be read and validated again.
		s.hostPolicy.failed = true
		s.hostPolicy.loaded = time.Now()
		if s.hostPolicy.values == nil {
			s.hostPolicy.values = map[string]string{}
		}
		return copyPolicies(s.hostPolicy.values)
	}
	s.hostPolicy.failed = false
	s.hostPolicy.values, s.hostPolicy.loaded = cleanPolicies(values), time.Now()
	return copyPolicies(s.hostPolicy.values)
}

// SetHostPolicies replaces the host access table.
func (s *Service) SetHostPolicies(ctx context.Context, values map[string]string) (map[string]string, error) {
	cleaned := cleanPolicies(values)
	if err := s.SetSetting(ctx, hostPolicyKey, cleaned); err != nil {
		return nil, err
	}
	s.hostPolicy.mu.Lock()
	s.hostPolicy.values, s.hostPolicy.loaded = cleaned, time.Now()
	s.hostPolicy.failed = false
	s.hostPolicy.mu.Unlock()
	return copyPolicies(cleaned), nil
}

// HostAIAccess is the access level for one host.
func (s *Service) HostAIAccess(ctx context.Context, hostID string) string {
	if s == nil {
		return HostAIOff
	}
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return HostAIFull
	}
	policies := s.HostPolicies(ctx)
	s.hostPolicy.mu.Lock()
	failed := s.hostPolicy.failed
	s.hostPolicy.mu.Unlock()
	if failed {
		return HostAIOff
	}
	if value, ok := policies[hostID]; ok {
		return value
	}
	return HostAIFull
}

func validPolicies(values map[string]string) bool {
	if values == nil {
		return false
	}
	for host, value := range values {
		if strings.TrimSpace(host) == "" {
			return false
		}
		switch value {
		case HostAIFull, HostAIReadOnly, HostAIOff:
		default:
			return false
		}
	}
	return true
}

// CheckHostAccess refuses a tool call that reaches a host the AI may not
// use: any call on an "off" host, a change on a "readonly" host.
func (s *Service) CheckHostAccess(ctx context.Context, hostIDs []string, change bool) error {
	for _, hostID := range hostIDs {
		switch s.HostAIAccess(ctx, hostID) {
		case HostAIOff:
			return ErrHostAIOff
		case HostAIReadOnly:
			if change {
				return ErrHostAIReadOnly
			}
		}
	}
	return nil
}

// toolHosts lists the hosts one call reaches: hostId / hostIds arguments,
// or the conversation's host for a host-bound tool that names none.
func toolHosts(arguments map[string]any, fallback string, hostBound bool) []string {
	var out []string
	if value := stringArgument(arguments, "hostId"); value != "" {
		out = append(out, value)
	}
	if values, ok := arguments["hostIds"].([]any); ok {
		for _, value := range values {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, strings.TrimSpace(text))
			}
		}
	}
	if len(out) == 0 && hostBound && strings.TrimSpace(fallback) != "" {
		out = append(out, strings.TrimSpace(fallback))
	}
	return out
}

// hostBound reports whether a tool's schema takes a hostId.
func hostBound(parameters any) bool {
	schema, _ := parameters.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	_, ok := properties["hostId"]
	_, many := properties["hostIds"]
	return ok || many
}

func cleanPolicies(values map[string]string) map[string]string {
	out := map[string]string{}
	for hostID, value := range values {
		hostID, value = strings.TrimSpace(hostID), strings.ToLower(strings.TrimSpace(value))
		if hostID != "" && (value == HostAIReadOnly || value == HostAIOff) {
			out[hostID] = value
		}
	}
	return out
}

func copyPolicies(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}
