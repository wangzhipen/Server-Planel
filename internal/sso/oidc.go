package sso

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// FlowTTL is how long a started sign-in may take at the provider.
const FlowTTL = 10 * time.Minute

const maxFlows = 2000

// providerTTL is how long discovery and keys are reused before asking again.
const providerTTL = time.Hour

var (
	// ErrOIDCDisabled: OIDC sign-in is off.
	ErrOIDCDisabled = errors.New("single sign-on is not enabled")
	// ErrFlowInvalid: the callback does not belong to a sign-in this
	// browser started (expired, replayed or forged).
	ErrFlowInvalid = errors.New("the sign-in expired or was not started in this browser; start again")
	// ErrProviderRefused: the provider said no, or its answer did not check out.
	ErrProviderRefused = errors.New("the identity provider did not confirm the sign-in")
)

// flow is one sign-in started at the provider.
type flow struct {
	binding     [32]byte
	verifier    string
	nonce       string
	redirectURL string
	reauth      bool
	remember    bool
	returnTo    string
	client      string
	started     time.Time
}

// Start is the redirect for a new sign-in.
type Start struct {
	// URL is the provider's authorization page.
	URL string
	// Binding goes into a short-lived cookie; the callback must bring it
	// back, so a link sent by someone else cannot finish in this browser.
	Binding string
}

// Result is a finished sign-in.
type Result struct {
	Identity auth.ExternalIdentity
	Policy   auth.ExternalPolicy
	// Reauth: the flow confirmed the owner of a signed-in session.
	Reauth bool
	// Remember and ReturnTo are carried through the flow for the caller.
	Remember bool
	ReturnTo string
	// Client is the desktop client hand-off this sign-in finishes (C-13).
	Client string
}

// Options are carried through a sign-in unchanged.
type Options struct {
	// Reauth asks the provider to check the person again even if they are
	// signed in there, to confirm the owner of a panel session.
	Reauth   bool
	Remember bool
	ReturnTo string
	// Client names a desktop client waiting for this sign-in: the browser
	// only proves who the person is and the client receives the session.
	Client string
}

func randomToken() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func (s *Service) oidcProvider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	s.mu.Lock()
	if s.provider != nil && s.issuer == issuer && s.now().Sub(s.loadedAt) < providerTTL {
		provider := s.provider
		s.mu.Unlock()
		return provider, nil
	}
	s.mu.Unlock()
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, s.httpClient()), issuer)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery at %s failed: %w", issuer, err)
	}
	s.mu.Lock()
	s.provider, s.issuer, s.loadedAt = provider, issuer, s.now()
	s.mu.Unlock()
	return provider, nil
}

func oauthConfig(config OIDCConfig, provider *oidc.Provider, redirectURL string) *oauth2.Config {
	return &oauth2.Config{ClientID: config.ClientID, ClientSecret: config.ClientSecret, Endpoint: provider.Endpoint(), RedirectURL: redirectURL, Scopes: config.Scopes}
}

// BeginOIDC starts a sign-in. redirectURL is the panel's callback address
// (it must be registered at the provider).
func (s *Service) BeginOIDC(ctx context.Context, redirectURL string, flowOptions Options) (Start, error) {
	config, err := s.load(ctx)
	if err != nil {
		return Start{}, err
	}
	if !config.OIDC.Enabled {
		return Start{}, ErrOIDCDisabled
	}
	provider, err := s.oidcProvider(ctx, config.OIDC.Issuer)
	if err != nil {
		return Start{}, err
	}
	state, err := randomToken()
	if err != nil {
		return Start{}, err
	}
	binding, err := randomToken()
	if err != nil {
		return Start{}, err
	}
	nonce, err := randomToken()
	if err != nil {
		return Start{}, err
	}
	verifier := oauth2.GenerateVerifier()
	authOptions := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)}
	if flowOptions.Reauth {
		authOptions = append(authOptions, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	authURL := oauthConfig(config.OIDC, provider, redirectURL).AuthCodeURL(state, authOptions...)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneFlows()
	if len(s.flows) >= maxFlows {
		return Start{}, errors.New("too many sign-ins in progress; try again in a few minutes")
	}
	if s.flows == nil {
		s.flows = map[string]flow{}
	}
	s.flows[state] = flow{binding: sha256.Sum256([]byte(binding)), verifier: verifier, nonce: nonce, redirectURL: redirectURL, reauth: flowOptions.Reauth, remember: flowOptions.Remember, returnTo: flowOptions.ReturnTo, client: flowOptions.Client, started: s.now()}
	return Start{URL: authURL, Binding: binding}, nil
}

func (f flow) result() Result {
	return Result{Reauth: f.reauth, Remember: f.remember, ReturnTo: f.returnTo, Client: f.client}
}

func (s *Service) pruneFlows() {
	now := s.now()
	for state, item := range s.flows {
		if now.Sub(item.started) > FlowTTL {
			delete(s.flows, state)
		}
	}
}

// takeFlow removes and returns the flow for state; it is single-use.
func (s *Service) takeFlow(state, binding string) (flow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.flows[state]
	if !ok || state == "" {
		return flow{}, false
	}
	delete(s.flows, state)
	sum := sha256.Sum256([]byte(binding))
	if binding == "" || subtle.ConstantTimeCompare(sum[:], item.binding[:]) != 1 || s.now().Sub(item.started) > FlowTTL {
		return flow{}, false
	}
	return item, true
}

// Callback is what the provider sent back to the panel.
type Callback struct {
	State            string
	Code             string
	Error            string
	ErrorDescription string
	// Binding is the cookie set by BeginOIDC.
	Binding string
}

// FinishOIDC checks the provider's answer and returns the identity. The
// state must match a flow started in this browser, the ID token must be
// signed by the provider for this client and carry the flow's nonce.
func (s *Service) FinishOIDC(ctx context.Context, callback Callback) (Result, error) {
	item, ok := s.takeFlow(callback.State, callback.Binding)
	if !ok {
		return Result{}, ErrFlowInvalid
	}
	if callback.Error != "" {
		description := strings.TrimSpace(callback.ErrorDescription)
		if len(description) > 200 {
			description = description[:200]
		}
		return item.result(), fmt.Errorf("%w: %s %s", ErrProviderRefused, callback.Error, description)
	}
	if callback.Code == "" {
		return item.result(), ErrProviderRefused
	}
	config, err := s.load(ctx)
	if err != nil {
		return item.result(), err
	}
	if !config.OIDC.Enabled {
		return item.result(), ErrOIDCDisabled
	}
	provider, err := s.oidcProvider(ctx, config.OIDC.Issuer)
	if err != nil {
		return item.result(), err
	}
	clientCtx := oidc.ClientContext(ctx, s.httpClient())
	oauth := oauthConfig(config.OIDC, provider, item.redirectURL)
	token, err := oauth.Exchange(clientCtx, callback.Code, oauth2.VerifierOption(item.verifier))
	if err != nil {
		return item.result(), fmt.Errorf("%w: code exchange failed: %v", ErrProviderRefused, err)
	}
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return item.result(), fmt.Errorf("%w: no ID token", ErrProviderRefused)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: config.OIDC.ClientID, Now: s.now})
	idToken, err := verifier.Verify(clientCtx, rawIDToken)
	if err != nil {
		return item.result(), fmt.Errorf("%w: %v", ErrProviderRefused, err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(item.nonce)) != 1 {
		return item.result(), fmt.Errorf("%w: nonce does not match", ErrProviderRefused)
	}
	claims := map[string]any{}
	if err := idToken.Claims(&claims); err != nil {
		return item.result(), fmt.Errorf("%w: %v", ErrProviderRefused, err)
	}
	if item.reauth {
		// The flow asked for prompt=login and max_age=0; when the provider
		// says when it checked the person, that must be just now.
		if authTime, ok := numberClaim(claims["auth_time"]); ok && s.now().Sub(time.Unix(authTime, 0)) > 5*time.Minute {
			return item.result(), fmt.Errorf("%w: the provider did not ask for the sign-in again", ErrProviderRefused)
		}
	}
	// Claims missing from the ID token may be on the userinfo endpoint.
	if missingClaims(claims, config.OIDC) && provider.UserInfoEndpoint() != "" {
		if info, err := provider.UserInfo(clientCtx, oauth2.StaticTokenSource(token)); err == nil && info.Subject == idToken.Subject {
			extra := map[string]any{}
			if info.Claims(&extra) == nil {
				for key, value := range extra {
					if _, present := claims[key]; !present {
						claims[key] = value
					}
				}
			}
		}
	}
	identity := identityFromClaims(config.OIDC, idToken.Issuer, idToken.Subject, claims)
	if identity.Username == "" || idToken.Subject == "" {
		return item.result(), auth.ErrSSOInvalidIdentity
	}
	result := item.result()
	result.Identity, result.Policy = identity, config.Mapping.Policy()
	return result, nil
}

func missingClaims(claims map[string]any, config OIDCConfig) bool {
	for _, name := range []string{config.UsernameClaim, config.GroupsClaim, config.EmailClaim, config.NameClaim} {
		if _, ok := claims[name]; !ok {
			return true
		}
	}
	return false
}

func numberClaim(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		return int64(typed), true
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	}
	return 0, false
}

func stringClaim(claims map[string]any, name string) string {
	value, _ := claims[name].(string)
	return strings.TrimSpace(value)
}

// identityFromClaims reads the configured claims. The subject is scoped to
// the issuer, so a second provider cannot sign in as the first one's users.
func identityFromClaims(config OIDCConfig, issuer, subject string, claims map[string]any) auth.ExternalIdentity {
	identity := auth.ExternalIdentity{Provider: auth.ProviderOIDC, Subject: issuer + "#" + subject}
	identity.Username = stringClaim(claims, config.UsernameClaim)
	if identity.Username == "" && config.UsernameClaim != "preferred_username" {
		identity.Username = stringClaim(claims, "preferred_username")
	}
	identity.DisplayName = stringClaim(claims, config.NameClaim)
	// An address the provider says is unverified is not used, not even as
	// the user name: anyone can type an address at some providers.
	if verified, ok := claims["email_verified"].(bool); !ok || verified {
		identity.Email = stringClaim(claims, config.EmailClaim)
	} else if config.UsernameClaim == config.EmailClaim || config.UsernameClaim == "email" {
		identity.Username = ""
	}
	switch groups := claims[config.GroupsClaim].(type) {
	case []any:
		for _, group := range groups {
			if text, ok := group.(string); ok && strings.TrimSpace(text) != "" {
				identity.Groups = append(identity.Groups, strings.TrimSpace(text))
			}
		}
	case string:
		for _, group := range strings.FieldsFunc(groups, func(r rune) bool { return r == ',' || r == ' ' }) {
			identity.Groups = append(identity.Groups, group)
		}
	}
	if len(identity.Groups) > 1000 {
		identity.Groups = identity.Groups[:1000]
	}
	return identity
}

// TestOIDC reads the provider's discovery document for a configuration
// that has not been saved yet.
func (s *Service) TestOIDC(ctx context.Context, input Config) (TestResult, error) {
	config, err := s.merge(ctx, input)
	if err != nil {
		return TestResult{}, err
	}
	if config.OIDC.Issuer == "" {
		return TestResult{}, invalid("OIDC needs the issuer URL")
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, s.httpClient()), config.OIDC.Issuer)
	if err != nil {
		return TestResult{Message: err.Error()}, nil
	}
	endpoint := provider.Endpoint()
	return TestResult{OK: true, Message: "discovery ok: authorize " + endpoint.AuthURL + ", token " + endpoint.TokenURL}, nil
}
