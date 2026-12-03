package sso

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-ldap/ldap/v3"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// ldapConn is the part of *ldap.Conn the directory uses.
type ldapConn interface {
	Bind(username, password string) error
	Search(request *ldap.SearchRequest) (*ldap.SearchResult, error)
	Close() error
}

func unavailable(err error) error {
	return fmt.Errorf("%w: %v", auth.ErrDirectoryUnavailable, err)
}

func tlsConfig(config LDAPConfig) (*tls.Config, error) {
	parsed, err := url.Parse(config.URL)
	if err != nil {
		return nil, err
	}
	result := &tls.Config{ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12}
	if config.CACert != "" {
		pool, err := certPool(config.CACert)
		if err != nil {
			return nil, err
		}
		result.RootCAs = pool
	}
	return result, nil
}

func dialLDAP(_ context.Context, config LDAPConfig) (ldapConn, error) {
	tlsSettings, err := tlsConfig(config)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(config.TimeoutSeconds) * time.Second
	conn, err := ldap.DialURL(config.URL, ldap.DialWithDialer(&net.Dialer{Timeout: timeout}), ldap.DialWithTLSConfig(tlsSettings))
	if err != nil {
		return nil, err
	}
	conn.SetTimeout(timeout)
	if config.StartTLS && strings.HasPrefix(config.URL, "ldap://") {
		if err := conn.StartTLS(tlsSettings); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func (s *Service) connect(ctx context.Context, config LDAPConfig) (ldapConn, error) {
	dial := s.dial
	if dial == nil {
		dial = dialLDAP
	}
	conn, err := dial(ctx, config)
	if err != nil {
		return nil, unavailable(err)
	}
	if config.BindDN != "" {
		if err := conn.Bind(config.BindDN, config.BindPassword); err != nil {
			_ = conn.Close()
			return nil, unavailable(fmt.Errorf("service account bind: %w", err))
		}
	}
	return conn, nil
}

// directoryUser is one person found in the directory.
type directoryUser struct {
	DN       string
	Identity auth.ExternalIdentity
}

func entryValue(entry *ldap.Entry, attribute string) string {
	if attribute == "" {
		return ""
	}
	return strings.TrimSpace(entry.GetAttributeValue(attribute))
}

// stableID is the IDAttribute value as text: binary ids (objectGUID) as hex.
func stableID(entry *ldap.Entry, attribute string) string {
	raw := entry.GetRawAttributeValue(attribute)
	if len(raw) == 0 {
		return ""
	}
	if utf8.Valid(raw) && !strings.ContainsFunc(string(raw), func(r rune) bool { return r < 0x20 }) {
		return attribute + ":" + string(raw)
	}
	return attribute + ":" + hex.EncodeToString(raw)
}

// find searches for exactly one user. A missing or ambiguous name is
// auth.ErrUnauthorized, like a wrong password.
func (s *Service) find(conn ldapConn, config LDAPConfig, username string) (directoryUser, error) {
	filter := strings.ReplaceAll(config.UserFilter, "{username}", ldap.EscapeFilter(username))
	attributes := []string{"dn", config.UsernameAttribute, config.EmailAttribute, config.NameAttribute}
	if config.IDAttribute != "" {
		attributes = append(attributes, config.IDAttribute)
	}
	if config.GroupAttribute != "" && config.GroupFilter == "" {
		attributes = append(attributes, config.GroupAttribute)
	}
	request := ldap.NewSearchRequest(config.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, config.TimeoutSeconds, false, filter, attributes, nil)
	result, err := conn.Search(request)
	if err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) || ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
			return directoryUser{}, auth.ErrUnauthorized
		}
		return directoryUser{}, unavailable(fmt.Errorf("user search: %w", err))
	}
	if len(result.Entries) != 1 {
		return directoryUser{}, auth.ErrUnauthorized
	}
	entry := result.Entries[0]
	user := directoryUser{DN: entry.DN}
	identity := auth.ExternalIdentity{Provider: auth.ProviderLDAP}
	if config.IDAttribute != "" {
		identity.Subject = stableID(entry, config.IDAttribute)
		if identity.Subject == "" {
			return directoryUser{}, auth.ErrSSOInvalidIdentity
		}
	} else {
		identity.Subject = "dn:" + strings.ToLower(entry.DN)
	}
	identity.Username = entryValue(entry, config.UsernameAttribute)
	if identity.Username == "" {
		identity.Username = username
	}
	identity.Email = entryValue(entry, config.EmailAttribute)
	identity.DisplayName = entryValue(entry, config.NameAttribute)
	if config.GroupFilter != "" {
		base := config.GroupBaseDN
		if base == "" {
			base = config.BaseDN
		}
		groupFilter := strings.ReplaceAll(config.GroupFilter, "{dn}", ldap.EscapeFilter(entry.DN))
		groupFilter = strings.ReplaceAll(groupFilter, "{username}", ldap.EscapeFilter(identity.Username))
		groups, err := conn.Search(ldap.NewSearchRequest(base, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 500, config.TimeoutSeconds, false, groupFilter, []string{"dn", "cn"}, nil))
		if err != nil && !ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
			return directoryUser{}, unavailable(fmt.Errorf("group search: %w", err))
		}
		if groups != nil {
			for _, group := range groups.Entries {
				identity.Groups = append(identity.Groups, group.DN)
			}
		}
	} else if config.GroupAttribute != "" {
		identity.Groups = entry.GetAttributeValues(config.GroupAttribute)
	}
	user.Identity = identity
	return user, nil
}

// authenticate finds the user with the service account and then binds as
// the user to check the password.
func (s *Service) authenticate(ctx context.Context, config LDAPConfig, username, password string) (directoryUser, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" || len(username) > 256 {
		// An empty password would be an anonymous ("unauthenticated") bind
		// that many servers accept.
		return directoryUser{}, auth.ErrUnauthorized
	}
	conn, err := s.connect(ctx, config)
	if err != nil {
		return directoryUser{}, err
	}
	defer conn.Close()
	user, err := s.find(conn, config, username)
	if err != nil {
		return directoryUser{}, err
	}
	if err := conn.Bind(user.DN, password); err != nil {
		var ldapErr *ldap.Error
		if errors.As(err, &ldapErr) && (ldapErr.ResultCode == ldap.LDAPResultInvalidCredentials || ldapErr.ResultCode == ldap.LDAPResultUnwillingToPerform || ldapErr.ResultCode == ldap.LDAPResultInappropriateAuthentication) {
			return directoryUser{}, auth.ErrUnauthorized
		}
		return directoryUser{}, unavailable(fmt.Errorf("user bind: %w", err))
	}
	return user, nil
}

// Enabled implements auth.Directory.
func (s *Service) Enabled(ctx context.Context) bool {
	config, err := s.Config(ctx)
	return err == nil && config.LDAP.Enabled
}

// Mapping implements auth.Directory.
func (s *Service) Mapping(ctx context.Context) auth.ExternalPolicy {
	config, err := s.Config(ctx)
	if err != nil {
		return auth.ExternalPolicy{}
	}
	return config.Mapping.Policy()
}

// Authenticate implements auth.Directory.
func (s *Service) Authenticate(ctx context.Context, username, password string) (auth.ExternalIdentity, auth.ExternalPolicy, error) {
	config, err := s.load(ctx)
	if err != nil {
		return auth.ExternalIdentity{}, auth.ExternalPolicy{}, unavailable(err)
	}
	if !config.LDAP.Enabled {
		return auth.ExternalIdentity{}, auth.ExternalPolicy{}, auth.ErrUnauthorized
	}
	user, err := s.authenticate(ctx, config.LDAP, username, password)
	if err != nil {
		return auth.ExternalIdentity{}, auth.ExternalPolicy{}, err
	}
	return user.Identity, config.Mapping.Policy(), nil
}

// TestResult reports a connection test from the settings page.
type TestResult struct {
	OK       bool     `json:"ok"`
	Message  string   `json:"message"`
	Username string   `json:"username,omitempty"`
	Email    string   `json:"email,omitempty"`
	Name     string   `json:"name,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	// Role is the panel role the mapping gives; empty when none matches.
	Role string `json:"role,omitempty"`
}

// TestLDAP checks a configuration that has not been saved yet: it
// connects and binds the service account, and with a user name and
// password also signs that user in and shows the mapped role. Nothing is
// stored and no account is made.
func (s *Service) TestLDAP(ctx context.Context, input Config, username, password string) (TestResult, error) {
	config, err := s.merge(ctx, input)
	if err != nil {
		return TestResult{}, err
	}
	if config.LDAP.URL == "" || config.LDAP.BaseDN == "" {
		return TestResult{}, invalid("LDAP needs the server URL and the base DN")
	}
	if strings.TrimSpace(username) == "" {
		conn, err := s.connect(ctx, config.LDAP)
		if err != nil {
			return TestResult{Message: err.Error()}, nil
		}
		_ = conn.Close()
		return TestResult{OK: true, Message: "connected"}, nil
	}
	user, err := s.authenticate(ctx, config.LDAP, username, password)
	if err != nil {
		message := err.Error()
		if errors.Is(err, auth.ErrUnauthorized) {
			message = "user not found or wrong password"
		}
		return TestResult{Message: message}, nil
	}
	role, _ := config.Mapping.Policy().MapRole(user.Identity.Groups)
	return TestResult{OK: true, Message: "signed in as " + user.DN, Username: user.Identity.Username, Email: user.Identity.Email, Name: user.Identity.DisplayName, Groups: user.Identity.Groups, Role: role}, nil
}
