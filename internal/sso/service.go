package sso

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

// Service loads the configuration and runs both sign-in kinds. It is the
// panel's auth.Directory for LDAP.
type Service struct {
	Settings *settings.Service
	// Seal and Open protect the client secret and the bind password.
	Seal func(string) (string, error)
	Open func(string) (string, error)
	// HTTPClient talks to the OIDC provider (nil: a client with a timeout).
	HTTPClient *http.Client
	// Now is the clock (tests).
	Now func() time.Time
	// dial opens an LDAP connection (tests replace it).
	dial func(ctx context.Context, config LDAPConfig) (ldapConn, error)

	mu       sync.Mutex
	provider *oidc.Provider
	issuer   string
	loadedAt time.Time
	flows    map[string]flow
}

// New makes the service. Without seal and open the secrets cannot be
// stored and saving a secret fails.
func New(store *settings.Service, seal, open func(string) (string, error)) *Service {
	return &Service{Settings: store, Seal: seal, Open: open}
}

func sameText(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/") == strings.TrimRight(strings.TrimSpace(b), "/")
}

// stored is the settings row: the public configuration plus the sealed
// secrets.
type stored struct {
	Config
	SealedClientSecret string `json:"sealedClientSecret,omitempty"`
	SealedBindPassword string `json:"sealedBindPassword,omitempty"`
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) httpClient() *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (s *Service) read(ctx context.Context) (stored, error) {
	if s == nil || s.Settings == nil {
		return stored{}, ErrUnavailable
	}
	var row stored
	if _, err := s.Settings.GetJSON(ctx, settingsKey, &row); err != nil {
		return stored{}, err
	}
	normalized, err := Normalize(row.Config)
	if err != nil {
		// A row that no longer validates (hand-edited) is treated as off.
		normalized, _ = Normalize(Config{})
		row.SealedClientSecret, row.SealedBindPassword = "", ""
	}
	row.Config = normalized
	row.OIDC.ClientSecret, row.LDAP.BindPassword = "", ""
	row.OIDC.ClientSecretSet = row.SealedClientSecret != ""
	row.LDAP.BindPasswordSet = row.SealedBindPassword != ""
	row.OIDC.ClearClientSecret, row.LDAP.ClearBindPassword = false, false
	return row, nil
}

// Config returns the configuration with the secrets left out.
func (s *Service) Config(ctx context.Context) (Config, error) {
	row, err := s.read(ctx)
	return row.Config, err
}

// load returns the configuration with the secrets opened.
func (s *Service) load(ctx context.Context) (Config, error) {
	row, err := s.read(ctx)
	if err != nil {
		return Config{}, err
	}
	config := row.Config
	if row.SealedClientSecret != "" {
		if s.Open == nil {
			return Config{}, ErrUnavailable
		}
		if config.OIDC.ClientSecret, err = s.Open(row.SealedClientSecret); err != nil {
			return Config{}, ErrUnavailable
		}
	}
	if row.SealedBindPassword != "" {
		if s.Open == nil {
			return Config{}, ErrUnavailable
		}
		if config.LDAP.BindPassword, err = s.Open(row.SealedBindPassword); err != nil {
			return Config{}, ErrUnavailable
		}
	}
	return config, nil
}

// Merge applies the write-only secret rules to an incoming configuration:
// an empty secret keeps the stored one and the clear flags remove it. The
// result carries the secrets in clear (for a connection test).
func (s *Service) merge(ctx context.Context, input Config) (Config, error) {
	current, err := s.load(ctx)
	if err != nil {
		return Config{}, err
	}
	// A stored secret only goes back to the server it was entered for: a
	// changed issuer, client, directory URL or bind DN needs it typed again,
	// so editing the settings cannot send the old secret somewhere new.
	switch {
	case input.OIDC.ClearClientSecret:
		input.OIDC.ClientSecret = ""
	case input.OIDC.ClientSecret == "" && current.OIDC.ClientSecret != "":
		if !sameText(input.OIDC.Issuer, current.OIDC.Issuer) || strings.TrimSpace(input.OIDC.ClientID) != current.OIDC.ClientID {
			return Config{}, invalid("enter the client secret again: the issuer or client ID changed")
		}
		input.OIDC.ClientSecret = current.OIDC.ClientSecret
	}
	switch {
	case input.LDAP.ClearBindPassword:
		input.LDAP.BindPassword = ""
	case input.LDAP.BindPassword == "" && current.LDAP.BindPassword != "":
		if !sameText(input.LDAP.URL, current.LDAP.URL) || strings.TrimSpace(input.LDAP.BindDN) != current.LDAP.BindDN {
			return Config{}, invalid("enter the bind password again: the directory URL or bind DN changed")
		}
		input.LDAP.BindPassword = current.LDAP.BindPassword
	}
	input.OIDC.ClearClientSecret, input.LDAP.ClearBindPassword = false, false
	return Normalize(input)
}

// Save validates and stores the configuration and returns it without the
// secrets.
func (s *Service) Save(ctx context.Context, input Config) (Config, error) {
	config, err := s.merge(ctx, input)
	if err != nil {
		return Config{}, err
	}
	row := stored{Config: config}
	if config.OIDC.ClientSecret != "" {
		if s.Seal == nil {
			return Config{}, ErrUnavailable
		}
		if row.SealedClientSecret, err = s.Seal(config.OIDC.ClientSecret); err != nil {
			return Config{}, ErrUnavailable
		}
	}
	if config.LDAP.BindPassword != "" {
		if s.Seal == nil {
			return Config{}, ErrUnavailable
		}
		if row.SealedBindPassword, err = s.Seal(config.LDAP.BindPassword); err != nil {
			return Config{}, ErrUnavailable
		}
	}
	row.OIDC.ClientSecret, row.LDAP.BindPassword = "", ""
	row.OIDC.ClientSecretSet, row.LDAP.BindPasswordSet = false, false
	if err := s.Settings.SetJSON(ctx, settingsKey, row); err != nil {
		return Config{}, err
	}
	s.mu.Lock()
	s.provider, s.issuer = nil, ""
	s.mu.Unlock()
	return s.Config(ctx)
}

// Status is what the sign-in page needs to know.
type Status struct {
	OIDCEnabled bool
	OIDCName    string
	LDAPEnabled bool
}

// Status reports which sign-in kinds are on. A broken configuration reads
// as off: the local sign-in always stays.
func (s *Service) Status(ctx context.Context) Status {
	if s == nil {
		return Status{}
	}
	config, err := s.Config(ctx)
	if err != nil {
		return Status{}
	}
	return Status{OIDCEnabled: config.OIDC.Enabled, OIDCName: config.OIDC.DisplayName, LDAPEnabled: config.LDAP.Enabled}
}
