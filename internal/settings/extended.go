package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// Structured settings are stored as one JSON document per key in the same
// key/value table as the panel settings.

const securityKey = "security.policy"

func (s *Service) getJSON(ctx context.Context, key string, target any) (bool, error) {
	if s == nil || s.Store == nil {
		return false, ErrUnavailable
	}
	raw, exists, err := s.Store.Get(ctx, key)
	if err != nil || !exists || raw == "" {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return false, fmt.Errorf("%w: %s", ErrInvalid, key)
	}
	return true, nil
}

func (s *Service) setJSON(ctx context.Context, key string, value any) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{key: string(raw)})
}

// SecurityPolicy returns the saved sign-in policy or the defaults.
func (s *Service) SecurityPolicy(ctx context.Context) (auth.Policy, error) {
	policy := auth.DefaultPolicy()
	if _, err := s.getJSON(ctx, securityKey, &policy); err != nil {
		return auth.DefaultPolicy(), err
	}
	return policy.Normalize(), nil
}

// SaveSecurityPolicy validates and stores the sign-in policy.
func (s *Service) SaveSecurityPolicy(ctx context.Context, policy auth.Policy) (auth.Policy, error) {
	if err := auth.ValidateNetworks(policy.AllowedNetworks); err != nil {
		return auth.Policy{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := auth.ValidateEntrance(policy.EntrancePath); err != nil {
		return auth.Policy{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	policy = policy.Normalize()
	if err := s.setJSON(ctx, securityKey, policy); err != nil {
		return auth.Policy{}, err
	}
	return policy, nil
}

const (
	systemKey = "system.settings"
	aiKey     = "ai.settings"
)

// System holds deployment-level settings editable from the UI.
type System struct {
	PanelName         string `json:"panelName"`
	PublicURL         string `json:"publicUrl"`
	PortRangeMin      int    `json:"portRangeMin"`
	PortRangeMax      int    `json:"portRangeMax"`
	UpdateManifestURL string `json:"updateManifestUrl"`
}

// AI holds assistant defaults shared by every user.
type AI struct {
	DefaultProviderID string `json:"defaultProviderId"`
	DefaultModel      string `json:"defaultModel"`
	ToolRounds        int    `json:"toolRounds"`
	// LightProviderID and LightModel take light work (conversation summaries,
	// wizard and field drafts) when set; empty means the work's own model (plan A10).
	LightProviderID string `json:"lightProviderId"`
	LightModel      string `json:"lightModel"`
	// LightChat sends short read-only questions to the light model too.
	LightChat bool `json:"lightChat,omitempty"`
	// AgentProviderID and AgentModel take sub-agents that name no model of
	// their own (DA11); empty means the conversation's model.
	AgentProviderID string `json:"agentProviderId,omitempty"`
	AgentModel      string `json:"agentModel,omitempty"`
	// MaxRuns is how many conversations one user may have running at once
	// (1-8; 0 means the default of 3, DA5).
	MaxRuns int `json:"maxRuns"`
	// DisableAutoMode hides the assistant's auto permission mode (DA6, D7).
	DisableAutoMode bool `json:"disableAutoMode"`
	// PermissionRules is the system layer of the rule table, e.g.
	// "run_command(rm -rf *)" deny; it applies to every user (DA6).
	PermissionRules []AIPermissionRule `json:"permissionRules"`
}

// AIPermissionRule is one system rule: tool(pattern) and allow, ask or deny.
type AIPermissionRule struct {
	Rule   string `json:"rule"`
	Action string `json:"action"`
}

var aiRuleText = regexp.MustCompile(`^[A-Za-z0-9_*?]{1,64}(\(.{0,300}\))?$`)

func validHTTPURL(raw string, requireHTTPS bool) bool {
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || len(raw) > 512 {
		return false
	}
	if requireHTTPS {
		return parsed.Scheme == "https"
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

// SystemSettings returns the saved system settings (zero values = defaults).
func (s *Service) SystemSettings(ctx context.Context) (System, error) {
	value := System{}
	_, err := s.getJSON(ctx, systemKey, &value)
	return value, err
}

// SaveSystemSettings validates and stores the system settings.
func (s *Service) SaveSystemSettings(ctx context.Context, value System) (System, error) {
	value, err := normalizeSystem(value)
	if err != nil {
		return System{}, err
	}
	return value, s.setJSON(ctx, systemKey, value)
}

func normalizeSystem(value System) (System, error) {
	value.PanelName = strings.TrimSpace(value.PanelName)
	value.PublicURL = strings.TrimRight(strings.TrimSpace(value.PublicURL), "/")
	value.UpdateManifestURL = strings.TrimSpace(value.UpdateManifestURL)
	if len([]rune(value.PanelName)) > 40 || strings.ContainsAny(value.PanelName, "<>\x00\r\n") {
		return System{}, fmt.Errorf("%w: panel name", ErrInvalid)
	}
	if !validHTTPURL(value.PublicURL, false) {
		return System{}, fmt.Errorf("%w: public address must be an http(s) URL", ErrInvalid)
	}
	if !validHTTPURL(value.UpdateManifestURL, true) {
		return System{}, fmt.Errorf("%w: update source must be an https URL", ErrInvalid)
	}
	if value.PortRangeMin != 0 || value.PortRangeMax != 0 {
		if value.PortRangeMin < 1024 || value.PortRangeMax > 65535 || value.PortRangeMin > value.PortRangeMax || value.PortRangeMax-value.PortRangeMin > 20000 {
			return System{}, fmt.Errorf("%w: port range must be within 1024-65535 and span at most 20000 ports", ErrInvalid)
		}
	}
	return value, nil
}

// AISettings returns the assistant defaults.
func (s *Service) AISettings(ctx context.Context) (AI, error) {
	value := AI{}
	_, err := s.getJSON(ctx, aiKey, &value)
	return value, err
}

// SaveAISettings validates and stores the assistant defaults.
func (s *Service) SaveAISettings(ctx context.Context, value AI) (AI, error) {
	value, err := normalizeAI(value)
	if err != nil {
		return AI{}, err
	}
	return value, s.setJSON(ctx, aiKey, value)
}

func normalizeAI(value AI) (AI, error) {
	value.DefaultProviderID = strings.TrimSpace(value.DefaultProviderID)
	value.DefaultModel = strings.TrimSpace(value.DefaultModel)
	value.LightProviderID = strings.TrimSpace(value.LightProviderID)
	value.LightModel = strings.TrimSpace(value.LightModel)
	if len(value.DefaultProviderID) > 128 || len(value.DefaultModel) > 128 || len(value.LightProviderID) > 128 || len(value.LightModel) > 128 {
		return AI{}, fmt.Errorf("%w: provider or model too long", ErrInvalid)
	}
	if value.ToolRounds != 0 && (value.ToolRounds < 1 || value.ToolRounds > 20) {
		return AI{}, fmt.Errorf("%w: tool rounds must be 1-20", ErrInvalid)
	}
	if value.MaxRuns != 0 && (value.MaxRuns < 1 || value.MaxRuns > 8) {
		return AI{}, fmt.Errorf("%w: running conversations must be 1-8", ErrInvalid)
	}
	if len(value.PermissionRules) > 100 {
		return AI{}, fmt.Errorf("%w: at most 100 permission rules", ErrInvalid)
	}
	rules := make([]AIPermissionRule, 0, len(value.PermissionRules))
	for _, rule := range value.PermissionRules {
		rule.Rule = strings.TrimSpace(rule.Rule)
		rule.Action = strings.ToLower(strings.TrimSpace(rule.Action))
		if rule.Rule == "" {
			continue
		}
		if !aiRuleText.MatchString(rule.Rule) || strings.ContainsAny(rule.Rule, "\r\n") {
			return AI{}, fmt.Errorf("%w: permission rule %q must look like tool(pattern)", ErrInvalid, rule.Rule)
		}
		if rule.Action != "allow" && rule.Action != "ask" && rule.Action != "deny" {
			return AI{}, fmt.Errorf("%w: permission rule action must be allow, ask or deny", ErrInvalid)
		}
		rules = append(rules, rule)
	}
	value.PermissionRules = rules
	return value, nil
}

// Export is a portable copy of every UI-managed setting. Secrets (channel
// tokens, passwords) are never included.
type Export struct {
	Format   string         `json:"format"`
	Exported string         `json:"exportedAt"`
	Version  string         `json:"version"`
	Panel    Panel          `json:"panel"`
	Security auth.Policy    `json:"security"`
	System   System         `json:"system"`
	AI       AI             `json:"ai"`
	Login    *LoginPage     `json:"login,omitempty"`
	Modules  *Modules       `json:"modules,omitempty"`
	Extra    map[string]any `json:"extra,omitempty"`
}

const ExportFormat = "server-panel-settings/1"

// ExportAll collects the current settings.
func (s *Service) ExportAll(ctx context.Context, version string) (Export, error) {
	panel, err := s.Panel(ctx)
	if err != nil {
		return Export{}, err
	}
	security, err := s.SecurityPolicy(ctx)
	if err != nil {
		return Export{}, err
	}
	system, err := s.SystemSettings(ctx)
	if err != nil {
		return Export{}, err
	}
	ai, err := s.AISettings(ctx)
	if err != nil {
		return Export{}, err
	}
	login, err := s.LoginPageSettings(ctx)
	if err != nil {
		return Export{}, err
	}
	modules, err := s.Modules(ctx)
	if err != nil {
		return Export{}, err
	}
	return Export{Format: ExportFormat, Exported: time.Now().UTC().Format(time.RFC3339), Version: version, Panel: panel, Security: security, System: system, AI: ai, Login: &login, Modules: &modules}, nil
}

// ImportAll validates every section first and only then writes, so a bad
// document changes nothing. Security is applied only when includeSecurity.
func (s *Service) ImportAll(ctx context.Context, document Export, includeSecurity bool, dryRun bool) ([]string, error) {
	if document.Format != ExportFormat {
		return nil, fmt.Errorf("%w: not a %s document", ErrInvalid, ExportFormat)
	}
	if err := validate(document.Panel); err != nil {
		return nil, fmt.Errorf("%w: panel section", err)
	}
	if _, err := normalizeSystem(document.System); err != nil {
		return nil, err
	}
	if _, err := normalizeAI(document.AI); err != nil {
		return nil, err
	}
	if document.Login != nil {
		if _, err := normalizeLoginPage(*document.Login); err != nil {
			return nil, err
		}
	}
	if includeSecurity {
		if err := auth.ValidateNetworks(document.Security.AllowedNetworks); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	applied := []string{"panel", "system", "ai"}
	if document.Login != nil {
		applied = append(applied, "login")
	}
	if document.Modules != nil {
		applied = append(applied, "modules")
	}
	if includeSecurity {
		applied = append(applied, "security")
	}
	if dryRun {
		return applied, nil
	}
	if _, err := s.SavePanel(ctx, document.Panel); err != nil {
		return nil, err
	}
	if _, err := s.SaveSystemSettings(ctx, document.System); err != nil {
		return nil, err
	}
	if _, err := s.SaveAISettings(ctx, document.AI); err != nil {
		return nil, err
	}
	if document.Login != nil {
		if _, err := s.SaveLoginPageSettings(ctx, *document.Login); err != nil {
			return nil, err
		}
	}
	if document.Modules != nil {
		if _, err := s.SaveModules(ctx, *document.Modules); err != nil {
			return nil, err
		}
	}
	if includeSecurity {
		if _, err := s.SaveSecurityPolicy(ctx, document.Security); err != nil {
			return nil, err
		}
	}
	return applied, nil
}

// GetJSON reads a setting stored as JSON into target; found is false when
// it was never saved.
func (s *Service) GetJSON(ctx context.Context, key string, target any) (bool, error) {
	return s.getJSON(ctx, key, target)
}

// SetJSON stores a setting as JSON.
func (s *Service) SetJSON(ctx context.Context, key string, value any) error {
	return s.setJSON(ctx, key, value)
}
