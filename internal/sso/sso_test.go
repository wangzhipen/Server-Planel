package sso

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"github.com/go-ldap/ldap/v3"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

// newTestService seals secrets with a visible prefix so tests can tell a
// sealed value from a clear one.
func newTestService() (*Service, *memoryStore) {
	store := &memoryStore{values: map[string]string{}}
	seal := func(value string) (string, error) {
		return "sealed:" + base64.StdEncoding.EncodeToString([]byte(value)), nil
	}
	open := func(value string) (string, error) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "sealed:"))
		return string(raw), err
	}
	return New(settings.NewService(store), seal, open), store
}

func TestNormalizeDefaultsAndChecks(t *testing.T) {
	config, err := Normalize(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if config.OIDC.DisplayName != "SSO" || strings.Join(config.OIDC.Scopes, " ") != "openid profile email" || config.LDAP.UserFilter != "(uid={username})" || config.LDAP.TimeoutSeconds != 10 {
		t.Fatalf("defaults: %+v", config)
	}
	bad := []Config{
		{OIDC: OIDCConfig{Enabled: true, Issuer: "https://idp.example.com"}},                    // no client id
		{OIDC: OIDCConfig{Issuer: "http://idp.example.com", ClientID: "panel"}},                 // plain http off loopback
		{LDAP: LDAPConfig{URL: "ldap://dir.example.com", BaseDN: "dc=example"}},                 // no TLS
		{LDAP: LDAPConfig{URL: "ldaps://dir.example.com", BaseDN: "dc=x", UserFilter: "uid=x"}}, // no placeholder
		{LDAP: LDAPConfig{URL: "ldaps://dir.example.com", BaseDN: "dc=x", CACert: "not pem"}},   // CA must be PEM
		{Mapping: Mapping{DefaultRole: auth.RoleAdmin}},                                         // default never admin
		{Mapping: Mapping{GroupRoles: []auth.GroupRole{{Group: "ops", Role: "root"}}}},          // unknown role
	}
	for index, input := range bad {
		if _, err := Normalize(input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d: want ErrInvalid, got %v", index, err)
		}
	}
	good := Config{
		OIDC: OIDCConfig{Enabled: true, Issuer: "http://127.0.0.1:5556/dex/", ClientID: "panel"},
		LDAP: LDAPConfig{Enabled: true, URL: "ldap://dir.example.com", StartTLS: true, BaseDN: "dc=example,dc=com"},
	}
	normalized, err := Normalize(good)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.OIDC.Issuer != "http://127.0.0.1:5556/dex" {
		t.Fatalf("issuer trimmed: %q", normalized.OIDC.Issuer)
	}
}

func TestSecretsAreWriteOnlyAndStayWithTheirServer(t *testing.T) {
	ctx := context.Background()
	s, store := newTestService()
	input := Config{
		OIDC: OIDCConfig{Issuer: "https://idp.example.com", ClientID: "panel", ClientSecret: "client-secret"},
		LDAP: LDAPConfig{URL: "ldaps://dir.example.com", BaseDN: "dc=example,dc=com", BindDN: "cn=svc", BindPassword: "bind-secret"},
	}
	saved, err := s.Save(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if saved.OIDC.ClientSecret != "" || !saved.OIDC.ClientSecretSet || saved.LDAP.BindPassword != "" || !saved.LDAP.BindPasswordSet {
		t.Fatalf("secrets leaked or lost: %+v", saved)
	}
	row := store.values[settingsKey]
	if strings.Contains(row, "client-secret") || strings.Contains(row, "bind-secret") {
		t.Fatalf("secret stored in clear: %s", row)
	}
	// Saving again without secrets keeps them.
	if _, err := s.Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.load(ctx)
	if err != nil || loaded.OIDC.ClientSecret != "client-secret" || loaded.LDAP.BindPassword != "bind-secret" {
		t.Fatalf("kept secrets: %+v %v", loaded, err)
	}
	// Pointing the configuration elsewhere needs the secret again.
	moved := saved
	moved.LDAP.URL = "ldaps://evil.example.net"
	if _, err := s.Save(ctx, moved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved directory kept the bind password: %v", err)
	}
	if _, err := s.TestLDAP(ctx, moved, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("test against a new directory used the stored password: %v", err)
	}
	moved = saved
	moved.OIDC.Issuer = "https://other.example.net"
	if _, err := s.Save(ctx, moved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved issuer kept the client secret: %v", err)
	}
	moved.OIDC.ClientSecret = "new-secret"
	if _, err := s.Save(ctx, moved); err != nil {
		t.Fatalf("new secret with new issuer: %v", err)
	}
	// Clearing removes the secret.
	cleared, _ := s.Config(ctx)
	cleared.LDAP.ClearBindPassword = true
	cleared, err = s.Save(ctx, cleared)
	if err != nil || cleared.LDAP.BindPasswordSet {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
}

// fakeLDAP answers like a directory with one user.
type fakeLDAP struct {
	mu       sync.Mutex
	down     bool
	binds    []string
	searches []string
	entries  []*ldap.Entry
	groups   []*ldap.Entry
	password map[string]string // dn → password
}

func (f *fakeLDAP) Bind(username, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.binds = append(f.binds, username)
	if want, ok := f.password[username]; ok && want == password {
		return nil
	}
	return ldap.NewError(ldap.LDAPResultInvalidCredentials, errors.New("invalid credentials"))
}

func (f *fakeLDAP) Search(request *ldap.SearchRequest) (*ldap.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, request.Filter)
	if strings.Contains(request.Filter, "member=") {
		return &ldap.SearchResult{Entries: f.groups}, nil
	}
	var matched []*ldap.Entry
	for _, entry := range f.entries {
		if strings.Contains(request.Filter, "(uid="+entry.GetAttributeValue("uid")+")") {
			matched = append(matched, entry)
		}
	}
	return &ldap.SearchResult{Entries: matched}, nil
}

func (f *fakeLDAP) Close() error { return nil }

func directoryService(t *testing.T, directory *fakeLDAP, ldapConfig LDAPConfig) *Service {
	t.Helper()
	s, _ := newTestService()
	s.dial = func(context.Context, LDAPConfig) (ldapConn, error) {
		if directory.down {
			return nil, errors.New("connection refused")
		}
		return directory, nil
	}
	config := Config{LDAP: ldapConfig, Mapping: Mapping{AutoCreate: true, GroupRoles: []auth.GroupRole{{Group: "ops", Role: auth.RoleMember}}}}
	if _, err := s.Save(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLDAPAuthenticate(t *testing.T) {
	ctx := context.Background()
	alice := ldap.NewEntry("uid=alice,ou=people,dc=example,dc=com", map[string][]string{
		"uid": {"alice"}, "mail": {"alice@example.com"}, "cn": {"Alice A"},
		"memberOf": {"cn=ops,ou=groups,dc=example,dc=com"},
	})
	directory := &fakeLDAP{
		entries:  []*ldap.Entry{alice},
		password: map[string]string{"cn=svc,dc=example,dc=com": "bind-secret", alice.DN: "alice-pass"},
	}
	s := directoryService(t, directory, LDAPConfig{Enabled: true, URL: "ldaps://dir.example.com", BaseDN: "dc=example,dc=com", BindDN: "cn=svc,dc=example,dc=com", BindPassword: "bind-secret"})

	if !s.Enabled(ctx) || !s.Mapping(ctx).AutoCreate {
		t.Fatal("directory should be on with the saved mapping")
	}
	identity, policy, err := s.Authenticate(ctx, "alice", "alice-pass")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Provider != auth.ProviderLDAP || identity.Subject != "dn:"+strings.ToLower(alice.DN) || identity.Username != "alice" || identity.Email != "alice@example.com" || identity.DisplayName != "Alice A" {
		t.Fatalf("identity: %+v", identity)
	}
	if role, ok := policy.MapRole(identity.Groups); !ok || role != auth.RoleMember {
		t.Fatalf("role: %q %v", role, ok)
	}
	if directory.binds[0] != "cn=svc,dc=example,dc=com" {
		t.Fatalf("service bind first: %v", directory.binds)
	}
	for _, attempt := range [][2]string{{"alice", "wrong"}, {"alice", ""}, {"nobody", "x"}, {"", "x"}} {
		if _, _, err := s.Authenticate(ctx, attempt[0], attempt[1]); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatalf("%v: want ErrUnauthorized, got %v", attempt, err)
		}
	}
	// Filter injection is escaped.
	if _, _, err := s.Authenticate(ctx, "*)(uid=*", "x"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("injection: %v", err)
	}
	if last := directory.searches[len(directory.searches)-1]; !strings.Contains(last, `\2a\29\28uid=\2a`) {
		t.Fatalf("filter not escaped: %s", last)
	}
	directory.down = true
	if _, _, err := s.Authenticate(ctx, "alice", "alice-pass"); !errors.Is(err, auth.ErrDirectoryUnavailable) {
		t.Fatalf("outage: %v", err)
	}
	directory.down = false

	result, err := s.TestLDAP(ctx, Config{LDAP: LDAPConfig{Enabled: true, URL: "ldaps://dir.example.com", BaseDN: "dc=example,dc=com", BindDN: "cn=svc,dc=example,dc=com"}, Mapping: Mapping{GroupRoles: []auth.GroupRole{{Group: "ops", Role: auth.RoleMember}}}}, "alice", "alice-pass")
	if err != nil || !result.OK || result.Role != auth.RoleMember || result.Username != "alice" {
		t.Fatalf("test: %+v %v", result, err)
	}
}

func TestLDAPGroupSearchAndStableID(t *testing.T) {
	ctx := context.Background()
	bob := ldap.NewEntry("uid=bob,ou=people,dc=example,dc=com", map[string][]string{"uid": {"bob"}, "entryUUID": {"5c4f-0001"}})
	directory := &fakeLDAP{
		entries:  []*ldap.Entry{bob},
		groups:   []*ldap.Entry{ldap.NewEntry("cn=ops,ou=groups,dc=example,dc=com", nil)},
		password: map[string]string{bob.DN: "bob-pass"},
	}
	s := directoryService(t, directory, LDAPConfig{Enabled: true, URL: "ldap://dir.example.com", StartTLS: true, BaseDN: "dc=example,dc=com", IDAttribute: "entryUUID", GroupFilter: "(member={dn})"})
	identity, _, err := s.Authenticate(ctx, "bob", "bob-pass")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "entryUUID:5c4f-0001" || len(identity.Groups) != 1 || !auth.GroupMatches(identity.Groups[0], "ops") {
		t.Fatalf("identity: %+v", identity)
	}
}

// fakeIdP is an OIDC provider: discovery and keys from oidctest, plus an
// authorization step and a token endpoint that check PKCE.
type fakeIdP struct {
	t        *testing.T
	server   *httptest.Server
	key      *rsa.PrivateKey
	mu       sync.Mutex
	codes    map[string]url.Values // code → the authorization request
	claims   map[string]any
	lastForm url.Values
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &fakeIdP{t: t, key: key, codes: map[string]url.Values{}}
	discovery := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k1", Algorithm: "RS256"}}}
	mux := http.NewServeMux()
	mux.Handle("/", discovery)
	mux.HandleFunc("/token", idp.token)
	idp.server = httptest.NewServer(mux)
	discovery.SetIssuer(idp.server.URL)
	t.Cleanup(idp.server.Close)
	return idp
}

// authorize plays the person signing in at the provider: it returns the
// code the browser would bring back.
func (idp *fakeIdP) authorize(authURL string) (state, code string) {
	parsed, err := url.Parse(authURL)
	if err != nil {
		idp.t.Fatal(err)
	}
	query := parsed.Query()
	code = "code-" + query.Get("state")[:8]
	idp.mu.Lock()
	idp.codes[code] = query
	idp.mu.Unlock()
	return query.Get("state"), code
}

func (idp *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	idp.mu.Lock()
	idp.lastForm = r.PostForm
	request, ok := idp.codes[r.PostForm.Get("code")]
	delete(idp.codes, r.PostForm.Get("code"))
	claims := map[string]any{}
	for key, value := range idp.claims {
		claims[key] = value
	}
	idp.mu.Unlock()
	clientID, secret, _ := r.BasicAuth()
	if clientID == "" {
		clientID, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || clientID != "panel" || secret != "client-secret" || base64.RawURLEncoding.EncodeToString(sum[:]) != request.Get("code_challenge") {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	now := time.Now()
	claims["iss"], claims["aud"], claims["iat"], claims["exp"] = idp.server.URL, "panel", now.Unix(), now.Add(time.Minute).Unix()
	if _, set := claims["nonce"]; !set {
		claims["nonce"] = request.Get("nonce")
	}
	raw, _ := json.Marshal(claims)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 60, "id_token": oidctest.SignIDToken(idp.key, "k1", "RS256", string(raw))})
}

func oidcService(t *testing.T, idp *fakeIdP) *Service {
	t.Helper()
	s, _ := newTestService()
	config := Config{
		OIDC:    OIDCConfig{Enabled: true, Issuer: idp.server.URL, ClientID: "panel", ClientSecret: "client-secret"},
		Mapping: Mapping{AutoCreate: true, GroupRoles: []auth.GroupRole{{Group: "ops", Role: auth.RoleMember}}},
	}
	if _, err := s.Save(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOIDCSignInFlow(t *testing.T) {
	ctx := context.Background()
	idp := newFakeIdP(t)
	idp.claims = map[string]any{"sub": "u-1", "preferred_username": "carol", "email": "carol@example.com", "email_verified": true, "name": "Carol C", "groups": []string{"ops"}}
	s := oidcService(t, idp)

	start, err := s.BeginOIDC(ctx, "https://panel.example.com/login/sso/oidc/callback", Options{Remember: true, ReturnTo: "/servers"})
	if err != nil {
		t.Fatal(err)
	}
	authURL, _ := url.Parse(start.URL)
	query := authURL.Query()
	if query.Get("code_challenge_method") != "S256" || query.Get("nonce") == "" || query.Get("redirect_uri") != "https://panel.example.com/login/sso/oidc/callback" || query.Get("prompt") != "" {
		t.Fatalf("auth request: %s", start.URL)
	}
	state, code := idp.authorize(start.URL)

	// Another browser (no binding cookie) cannot finish the flow, and a
	// failed attempt uses it up.
	if _, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: "other"}); !errors.Is(err, ErrFlowInvalid) {
		t.Fatalf("wrong binding: %v", err)
	}
	if _, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: start.Binding}); !errors.Is(err, ErrFlowInvalid) {
		t.Fatalf("flow reused: %v", err)
	}

	start, err = s.BeginOIDC(ctx, "https://panel.example.com/login/sso/oidc/callback", Options{Remember: true})
	if err != nil {
		t.Fatal(err)
	}
	state, code = idp.authorize(start.URL)
	result, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: start.Binding})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Remember || result.Reauth {
		t.Fatalf("options: %+v", result)
	}
	identity := result.Identity
	if identity.Subject != idp.server.URL+"#u-1" || identity.Username != "carol" || identity.Email != "carol@example.com" || identity.DisplayName != "Carol C" || len(identity.Groups) != 1 {
		t.Fatalf("identity: %+v", identity)
	}
	if role, ok := result.Policy.MapRole(identity.Groups); !ok || role != auth.RoleMember {
		t.Fatalf("role: %q", role)
	}
	if idp.lastForm.Get("code_verifier") == "" {
		t.Fatal("no PKCE verifier sent")
	}
	if _, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: start.Binding}); !errors.Is(err, ErrFlowInvalid) {
		t.Fatalf("replay: %v", err)
	}
}

func TestOIDCRejectsBadTokens(t *testing.T) {
	ctx := context.Background()
	idp := newFakeIdP(t)
	s := oidcService(t, idp)
	run := func(claims map[string]any, options Options) (Result, error) {
		idp.mu.Lock()
		idp.claims = claims
		idp.mu.Unlock()
		start, err := s.BeginOIDC(ctx, "https://panel.example.com/cb", options)
		if err != nil {
			t.Fatal(err)
		}
		state, code := idp.authorize(start.URL)
		return s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: start.Binding})
	}
	if _, err := run(map[string]any{"sub": "u-2", "preferred_username": "dan", "nonce": "forged"}, Options{}); !errors.Is(err, ErrProviderRefused) {
		t.Fatalf("nonce: %v", err)
	}
	if _, err := run(map[string]any{"sub": "u-2"}, Options{}); !errors.Is(err, auth.ErrSSOInvalidIdentity) {
		t.Fatalf("no user name: %v", err)
	}
	result, err := run(map[string]any{"sub": "u-2", "preferred_username": "dan", "email": "boss@example.com", "email_verified": false}, Options{})
	if err != nil || result.Identity.Email != "" {
		t.Fatalf("unverified email kept: %+v %v", result.Identity, err)
	}
	// A re-check of the owner needs a fresh sign-in at the provider.
	start, err := s.BeginOIDC(ctx, "https://panel.example.com/cb", Options{Reauth: true})
	if err != nil {
		t.Fatal(err)
	}
	if query, _ := url.Parse(start.URL); query.Query().Get("prompt") != "login" || query.Query().Get("max_age") != "0" {
		t.Fatalf("reauth request: %s", start.URL)
	}
	if _, err := run(map[string]any{"sub": "u-2", "preferred_username": "dan", "auth_time": time.Now().Add(-time.Hour).Unix()}, Options{Reauth: true}); !errors.Is(err, ErrProviderRefused) {
		t.Fatalf("stale auth_time: %v", err)
	}
	if result, err := run(map[string]any{"sub": "u-2", "preferred_username": "dan", "auth_time": time.Now().Unix()}, Options{Reauth: true}); err != nil || !result.Reauth {
		t.Fatalf("fresh reauth: %+v %v", result, err)
	}
	// The provider said no.
	start, _ = s.BeginOIDC(ctx, "https://panel.example.com/cb", Options{})
	state, _ := idp.authorize(start.URL)
	if _, err := s.FinishOIDC(ctx, Callback{State: state, Error: "access_denied", Binding: start.Binding}); !errors.Is(err, ErrProviderRefused) {
		t.Fatalf("refused: %v", err)
	}
}

func TestOIDCDisabledAndUsernameFromEmail(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestService()
	if _, err := s.BeginOIDC(ctx, "https://panel.example.com/cb", Options{}); !errors.Is(err, ErrOIDCDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	config := OIDCConfig{UsernameClaim: "email", EmailClaim: "email"}
	identity := identityFromClaims(config, "https://idp", "s", map[string]any{"email": "root@example.com", "email_verified": false})
	if identity.Username != "" {
		t.Fatalf("unverified address used as user name: %+v", identity)
	}
	identity = identityFromClaims(config, "https://idp", "s", map[string]any{"email": "eve@example.com", "groups": "a, b"})
	if identity.Username != "eve@example.com" {
		t.Fatalf("verified address: %+v", identity)
	}
}

func TestOIDCCarriesTheDesktopClient(t *testing.T) {
	ctx := context.Background()
	idp := newFakeIdP(t)
	idp.claims = map[string]any{"sub": "u-2", "preferred_username": "dave"}
	s := oidcService(t, idp)
	start, err := s.BeginOIDC(ctx, "https://panel.example.com/login/sso/oidc/callback", Options{Client: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	state, code := idp.authorize(start.URL)
	result, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: start.Binding})
	if err != nil || result.Client != "c1" || result.Identity.Username != "dave" {
		t.Fatalf("result = %+v, %v", result, err)
	}
	// A refusal at the provider still names the client, so it can stop
	// waiting; another browser's callback names nothing.
	start, _ = s.BeginOIDC(ctx, "https://panel.example.com/login/sso/oidc/callback", Options{Client: "c2"})
	state, _ = idp.authorize(start.URL)
	if result, err := s.FinishOIDC(ctx, Callback{State: state, Error: "access_denied", Binding: start.Binding}); !errors.Is(err, ErrProviderRefused) || result.Client != "c2" {
		t.Fatalf("refused finish = %+v, %v", result, err)
	}
	start, _ = s.BeginOIDC(ctx, "https://panel.example.com/login/sso/oidc/callback", Options{Client: "c3"})
	state, code = idp.authorize(start.URL)
	if result, err := s.FinishOIDC(ctx, Callback{State: state, Code: code, Binding: "other"}); err == nil || result.Client != "" {
		t.Fatalf("failed finish = %+v, %v", result, err)
	}
}
