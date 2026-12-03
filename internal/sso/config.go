// Package sso adds single sign-on to the panel: OpenID Connect (Keycloak,
// Authentik, Azure AD / Entra ID, Okta, Google Workspace, Casdoor ...) and
// LDAP / Active Directory. Accounts, roles, two-factor and audit stay in
// the panel (internal/auth); this package only asks the provider who the
// person is and which groups they are in.
package sso

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// settingsKey holds the configuration as JSON in the settings table. The
// OIDC client secret and the LDAP bind password are sealed with the panel's
// credential key and never leave the server. It is not part of the
// settings export (a copy would carry the sealed secrets elsewhere).
const settingsKey = "auth.sso"

// ErrInvalid marks a configuration the panel refuses to save.
var ErrInvalid = errors.New("invalid single sign-on settings")

// ErrUnavailable: the settings or the credential key are missing.
var ErrUnavailable = errors.New("single sign-on is unavailable")

// Config is the whole single sign-on configuration.
type Config struct {
	OIDC    OIDCConfig `json:"oidc"`
	LDAP    LDAPConfig `json:"ldap"`
	Mapping Mapping    `json:"mapping"`
}

// OIDCConfig is one OpenID Connect provider.
type OIDCConfig struct {
	Enabled bool `json:"enabled"`
	// DisplayName labels the sign-in button ("使用 {DisplayName} 登录").
	DisplayName string `json:"displayName"`
	// Issuer is the provider's issuer URL; discovery reads
	// {Issuer}/.well-known/openid-configuration.
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	// ClientSecret is write-only: it is accepted on save and never shown
	// again (ClientSecretSet says whether one is stored). An empty value on
	// save keeps the stored secret; ClearClientSecret removes it.
	ClientSecret      string   `json:"clientSecret,omitempty"`
	ClientSecretSet   bool     `json:"clientSecretSet"`
	ClearClientSecret bool     `json:"clearClientSecret,omitempty"`
	Scopes            []string `json:"scopes"`
	// Claims the panel reads from the ID token (or the userinfo endpoint).
	UsernameClaim string `json:"usernameClaim"`
	GroupsClaim   string `json:"groupsClaim"`
	EmailClaim    string `json:"emailClaim"`
	NameClaim     string `json:"nameClaim"`
}

// LDAPConfig is one LDAP or Active Directory server. Only encrypted
// connections are allowed: ldaps:// or ldap:// with StartTLS.
type LDAPConfig struct {
	Enabled bool `json:"enabled"`
	// URL is ldaps://host:636 or ldap://host:389 (StartTLS required).
	URL      string `json:"url"`
	StartTLS bool   `json:"startTls"`
	// CACert is an optional PEM bundle for a private certificate authority.
	CACert string `json:"caCert"`
	// BindDN / BindPassword is the service account that searches for the
	// user. Empty BindDN searches anonymously.
	BindDN            string `json:"bindDn"`
	BindPassword      string `json:"bindPassword,omitempty"`
	BindPasswordSet   bool   `json:"bindPasswordSet"`
	ClearBindPassword bool   `json:"clearBindPassword,omitempty"`
	BaseDN            string `json:"baseDn"`
	// UserFilter finds the person; {username} is replaced (escaped).
	UserFilter        string `json:"userFilter"`
	UsernameAttribute string `json:"usernameAttribute"`
	EmailAttribute    string `json:"emailAttribute"`
	NameAttribute     string `json:"nameAttribute"`
	// IDAttribute is a stable id (entryUUID, objectGUID); empty uses the DN.
	IDAttribute string `json:"idAttribute"`
	// GroupAttribute is read from the user entry (memberOf). When
	// GroupFilter is set, groups are searched instead under GroupBaseDN
	// with {dn} and {username} replaced.
	GroupAttribute string `json:"groupAttribute"`
	GroupBaseDN    string `json:"groupBaseDn"`
	GroupFilter    string `json:"groupFilter"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

// Mapping turns a provider identity into a panel account.
type Mapping struct {
	// AutoCreate makes the panel account on the first sign-in.
	AutoCreate bool `json:"autoCreate"`
	// DefaultRole applies when no group rule matches; empty refuses
	// everyone outside the listed groups. It is never admin: administrators
	// come from an explicit group rule.
	DefaultRole string           `json:"defaultRole"`
	GroupRoles  []auth.GroupRole `json:"groupRoles"`
	// SyncRole sets the mapped role again at every sign-in.
	SyncRole bool `json:"syncRole"`
	// LinkExisting lets a first sign-in take over a local account of the
	// same name (never an administrator).
	LinkExisting bool `json:"linkExisting"`
}

// Policy is the mapping in the form internal/auth uses.
func (m Mapping) Policy() auth.ExternalPolicy {
	return auth.ExternalPolicy{AutoCreate: m.AutoCreate, DefaultRole: m.DefaultRole, GroupRoles: append([]auth.GroupRole(nil), m.GroupRoles...), SyncRole: m.SyncRole, LinkExisting: m.LinkExisting}
}

// Normalize fills defaults and checks the configuration. Disabled parts
// are kept as typed (so an administrator can fill them in over time) but
// still have to be well-formed when filled.
func Normalize(config Config) (Config, error) {
	var err error
	if config.OIDC, err = normalizeOIDC(config.OIDC); err != nil {
		return Config{}, err
	}
	if config.LDAP, err = normalizeLDAP(config.LDAP); err != nil {
		return Config{}, err
	}
	if config.Mapping, err = normalizeMapping(config.Mapping); err != nil {
		return Config{}, err
	}
	return config, nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func cleanLine(name string, value *string, limit int) error {
	*value = strings.TrimSpace(*value)
	if len(*value) > limit || strings.ContainsAny(*value, "\x00\r\n") {
		return invalid("%s is too long or has line breaks", name)
	}
	return nil
}

func normalizeOIDC(c OIDCConfig) (OIDCConfig, error) {
	for _, field := range []struct {
		name  string
		value *string
		limit int
	}{
		{"display name", &c.DisplayName, 40},
		{"issuer", &c.Issuer, 512},
		{"client ID", &c.ClientID, 256},
		{"client secret", &c.ClientSecret, 1024},
		{"username claim", &c.UsernameClaim, 64},
		{"groups claim", &c.GroupsClaim, 64},
		{"email claim", &c.EmailClaim, 64},
		{"name claim", &c.NameClaim, 64},
	} {
		if err := cleanLine(field.name, field.value, field.limit); err != nil {
			return OIDCConfig{}, err
		}
	}
	if c.DisplayName == "" {
		c.DisplayName = "SSO"
	}
	c.Issuer = strings.TrimRight(c.Issuer, "/")
	if c.Issuer != "" {
		if err := checkIssuer(c.Issuer); err != nil {
			return OIDCConfig{}, err
		}
	}
	if c.UsernameClaim == "" {
		c.UsernameClaim = "preferred_username"
	}
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	if c.EmailClaim == "" {
		c.EmailClaim = "email"
	}
	if c.NameClaim == "" {
		c.NameClaim = "name"
	}
	scopes := []string{"openid"}
	seen := map[string]bool{"openid": true}
	for _, scope := range c.Scopes {
		for _, part := range strings.Fields(scope) {
			if len(part) > 64 || strings.ContainsAny(part, "\"\\") {
				return OIDCConfig{}, invalid("scope %q is not valid", part)
			}
			if !seen[part] {
				seen[part] = true
				scopes = append(scopes, part)
			}
		}
	}
	if len(scopes) == 1 {
		scopes = append(scopes, "profile", "email")
	}
	if len(scopes) > 20 {
		return OIDCConfig{}, invalid("too many scopes")
	}
	c.Scopes = scopes
	if c.Enabled && (c.Issuer == "" || c.ClientID == "") {
		return OIDCConfig{}, invalid("OIDC needs the issuer URL and the client ID")
	}
	return c, nil
}

// checkIssuer allows https, and plain http only on the machine itself
// (a provider in a container next to the panel, or tests).
func checkIssuer(issuer string) error {
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return invalid("issuer must be a URL like https://idp.example.com/realms/main")
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if loopbackHost(parsed.Hostname()) {
			return nil
		}
	}
	return invalid("issuer must use https")
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func normalizeLDAP(c LDAPConfig) (LDAPConfig, error) {
	for _, field := range []struct {
		name  string
		value *string
		limit int
	}{
		{"LDAP URL", &c.URL, 512},
		{"bind DN", &c.BindDN, 512},
		{"bind password", &c.BindPassword, 1024},
		{"base DN", &c.BaseDN, 512},
		{"user filter", &c.UserFilter, 512},
		{"username attribute", &c.UsernameAttribute, 64},
		{"email attribute", &c.EmailAttribute, 64},
		{"name attribute", &c.NameAttribute, 64},
		{"ID attribute", &c.IDAttribute, 64},
		{"group attribute", &c.GroupAttribute, 64},
		{"group base DN", &c.GroupBaseDN, 512},
		{"group filter", &c.GroupFilter, 512},
	} {
		if err := cleanLine(field.name, field.value, field.limit); err != nil {
			return LDAPConfig{}, err
		}
	}
	c.CACert = strings.TrimSpace(c.CACert)
	if len(c.CACert) > 64*1024 {
		return LDAPConfig{}, invalid("CA certificate is too large")
	}
	if c.CACert != "" {
		if _, err := certPool(c.CACert); err != nil {
			return LDAPConfig{}, err
		}
	}
	if c.URL != "" {
		parsed, err := url.Parse(c.URL)
		if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" {
			return LDAPConfig{}, invalid("LDAP URL must look like ldaps://ldap.example.com:636")
		}
		switch parsed.Scheme {
		case "ldaps":
			c.StartTLS = false
		case "ldap":
			if !c.StartTLS {
				return LDAPConfig{}, invalid("plain ldap:// sends passwords unencrypted; use ldaps:// or turn on StartTLS")
			}
		default:
			return LDAPConfig{}, invalid("LDAP URL must start with ldaps:// or ldap://")
		}
		c.URL = parsed.Scheme + "://" + parsed.Host
	}
	if c.UserFilter == "" {
		c.UserFilter = "(uid={username})"
	}
	if !strings.Contains(c.UserFilter, "{username}") || !strings.HasPrefix(c.UserFilter, "(") || !strings.HasSuffix(c.UserFilter, ")") {
		return LDAPConfig{}, invalid("user filter must be in parentheses and contain {username}, like (uid={username})")
	}
	if c.GroupFilter != "" && (!strings.HasPrefix(c.GroupFilter, "(") || !strings.HasSuffix(c.GroupFilter, ")") || !strings.Contains(c.GroupFilter, "{dn}") && !strings.Contains(c.GroupFilter, "{username}")) {
		return LDAPConfig{}, invalid("group filter must be in parentheses and contain {dn} or {username}, like (member={dn})")
	}
	if c.UsernameAttribute == "" {
		c.UsernameAttribute = "uid"
	}
	if c.EmailAttribute == "" {
		c.EmailAttribute = "mail"
	}
	if c.NameAttribute == "" {
		c.NameAttribute = "cn"
	}
	if c.GroupAttribute == "" && c.GroupFilter == "" {
		c.GroupAttribute = "memberOf"
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 10
	}
	if c.TimeoutSeconds < 1 || c.TimeoutSeconds > 60 {
		return LDAPConfig{}, invalid("timeout must be between 1 and 60 seconds")
	}
	if c.Enabled && (c.URL == "" || c.BaseDN == "") {
		return LDAPConfig{}, invalid("LDAP needs the server URL and the base DN")
	}
	return c, nil
}

func certPool(bundle string) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	rest := []byte(bundle)
	count := 0
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, invalid("CA certificate cannot be read")
		}
		pool.AddCert(certificate)
		count++
	}
	if count == 0 {
		return nil, invalid("CA certificate must be PEM (-----BEGIN CERTIFICATE-----)")
	}
	return pool, nil
}

func normalizeMapping(m Mapping) (Mapping, error) {
	m.DefaultRole = strings.TrimSpace(m.DefaultRole)
	if m.DefaultRole != "" && !auth.ValidRole(m.DefaultRole) {
		return Mapping{}, invalid("unknown default role %q", m.DefaultRole)
	}
	if m.DefaultRole == auth.RoleAdmin {
		return Mapping{}, invalid("the default role cannot be admin; map an administrators group instead")
	}
	if len(m.GroupRoles) > 100 {
		return Mapping{}, invalid("too many group rules")
	}
	rules := make([]auth.GroupRole, 0, len(m.GroupRoles))
	for _, rule := range m.GroupRoles {
		rule.Group = strings.TrimSpace(rule.Group)
		rule.Role = strings.TrimSpace(rule.Role)
		if rule.Group == "" {
			continue
		}
		if len(rule.Group) > 512 || strings.ContainsAny(rule.Group, "\x00\r\n") {
			return Mapping{}, invalid("group %q is too long", rule.Group)
		}
		if !auth.ValidRole(rule.Role) {
			return Mapping{}, invalid("group %q maps to unknown role %q", rule.Group, rule.Role)
		}
		rules = append(rules, rule)
	}
	m.GroupRoles = rules
	return m, nil
}
