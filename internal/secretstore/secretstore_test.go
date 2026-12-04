package secretstore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type memoryStore map[string]string

func (m memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m memoryStore) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func testService() (*Service, memoryStore) {
	store := memoryStore{}
	return &Service{Store: store, Secrets: Secrets{
		Seal: func(plain string) (string, error) { return "sealed:" + plain, nil },
		Open: func(sealed string) (string, error) {
			if !strings.HasPrefix(sealed, "sealed:") {
				return "", errors.New("not sealed")
			}
			return strings.TrimPrefix(sealed, "sealed:"), nil
		},
	}}, store
}

func TestParseReference(t *testing.T) {
	ref, err := ParseReference("secret://prod-vault/web/db#password")
	if err != nil || ref.Store != "prod-vault" || ref.Path != "web/db" || ref.Key != "password" {
		t.Fatalf("ref = %#v, %v", ref, err)
	}
	for _, bad := range []string{"secret://prod/web/db", "secret://Prod/web#k", "secret://prod/../x#k", "secret://prod/a b#k", "vault://prod/a#k", "secret://prod/a#k\n"} {
		if _, err := ParseReference(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v, want invalid", bad, err)
		}
	}
	if !IsReference("secret://x/y#z") || IsReference("plain") {
		t.Fatal("IsReference")
	}
}

func TestSaveKeepsCredentialsAndHidesThem(t *testing.T) {
	service, store := testService()
	ctx := context.Background()
	if _, err := service.Save(ctx, "", Input{Name: "prod", Kind: "vault", Address: "https://vault.example.com:8200", AuthMethod: "token"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a new store without a token: err = %v", err)
	}
	created, err := service.Save(ctx, "", Input{Name: "prod", Kind: "vault", Address: "https://vault.example.com:8200/", AuthMethod: "token", Auth: Auth{Token: "hvs.secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Mount != "secret" || created.Address != "https://vault.example.com:8200" || created.Example != "secret://prod/app/db#password" {
		t.Fatalf("created = %#v", created)
	}
	if _, err := service.Save(ctx, "", Input{Name: "prod", Kind: "vault", Address: "https://other", AuthMethod: "token", Auth: Auth{Token: "x"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate name: err = %v", err)
	}
	// Changing the address without a new token keeps the saved one.
	if _, err := service.Save(ctx, created.ID, Input{Name: "prod", Kind: "vault", Address: "https://vault2.example.com", AuthMethod: "token"}); err != nil {
		t.Fatal(err)
	}
	stores, _ := service.load(ctx)
	if auth, err := service.auth(stores[0]); err != nil || auth.Token != "hvs.secret" {
		t.Fatalf("auth = %#v, %v", auth, err)
	}
	// Switching the method needs the new credentials.
	if _, err := service.Save(ctx, created.ID, Input{Name: "prod", Kind: "vault", Address: "https://vault2.example.com", AuthMethod: "approle"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new method without credentials: err = %v", err)
	}
	if !strings.Contains(store[storesKey], "sealed:") {
		t.Fatal("credentials were not sealed")
	}
	views, _ := service.List(ctx)
	raw, _ := json.Marshal(views)
	if strings.Contains(string(raw), "hvs.secret") || strings.Contains(string(raw), "sealed") {
		t.Fatalf("list shows credentials: %s", raw)
	}
	if _, err := service.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Delete(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: err = %v", err)
	}
}

func TestNormalize(t *testing.T) {
	cases := []Input{
		{Name: "bad name", Kind: "vault", Address: "https://v", AuthMethod: "token"},
		{Name: "a", Kind: "vault", Address: "ftp://v", AuthMethod: "token"},
		{Name: "a", Kind: "vault", Address: "https://v", AuthMethod: "universal"},
		{Name: "a", Kind: "vault", Address: "https://v", Mount: "../x", AuthMethod: "token"},
		{Name: "a", Kind: "infisical", Address: "https://app.infisical.com", Environment: "prod"},
		{Name: "a", Kind: "aws", Address: "https://v", AuthMethod: "token"},
	}
	for _, input := range cases {
		if _, err := normalize(input); !errors.Is(err, ErrInvalid) {
			t.Errorf("%#v: err = %v", input, err)
		}
	}
	config, err := normalize(Input{Name: "inf", Kind: "infisical", Address: "https://app.infisical.com", ProjectID: "p1", Environment: "prod", AuthMethod: "token", Mount: "x"})
	if err != nil || config.AuthMethod != "universal" || config.Mount != "" {
		t.Fatalf("config = %#v, %v", config, err)
	}
}

func fakeVault(t *testing.T, reads *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/auth/approle/login" && r.Method == http.MethodPost:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["role_id"] != "role" || body["secret_id"] != "sid" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"errors":["invalid role or secret ID"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"auth":{"client_token":"hvs.login"}}`))
		case r.Header.Get("X-Vault-Token") != "hvs.login":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":["permission denied"]}`))
		case r.URL.Path == "/v1/auth/token/lookup-self":
			_, _ = w.Write([]byte(`{"data":{"ttl":3600}}`))
		case r.URL.Path == "/v1/kv/data/web/db":
			if r.Header.Get("X-Vault-Namespace") != "team" {
				t.Errorf("namespace header = %q", r.Header.Get("X-Vault-Namespace"))
			}
			atomic.AddInt32(reads, 1)
			_, _ = w.Write([]byte(`{"data":{"data":{"password":"p@ss","user":"web","port":5432}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[]}`))
		}
	}))
}

func TestResolveVault(t *testing.T) {
	var reads int32
	server := fakeVault(t, &reads)
	defer server.Close()
	service, _ := testService()
	ctx := context.Background()
	store, err := service.Save(ctx, "", Input{Name: "prod", Kind: "vault", Address: server.URL, Mount: "kv", Namespace: "team", AuthMethod: "approle", Auth: Auth{RoleID: "role", SecretID: "sid"}})
	if err != nil {
		t.Fatal(err)
	}
	vars := []Var{{Key: "MODE", Value: "prod"}, {Key: "DB_PASSWORD", Value: "secret://prod/web/db#password"}, {Key: "DB_USER", Value: "secret://prod/web/db#user"}, {Key: "DB_PORT", Value: "secret://prod/web/db#port"}}
	out, secrets, err := service.Resolve(ctx, vars)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Value != "prod" || out[1].Value != "p@ss" || out[2].Value != "web" || out[3].Value != "5432" {
		t.Fatalf("out = %#v", out)
	}
	if vars[1].Value != "secret://prod/web/db#password" {
		t.Fatal("Resolve changed its input")
	}
	if reads != 1 {
		t.Fatalf("read the same path %d times", reads)
	}
	if len(secrets) != 3 {
		t.Fatalf("secrets = %#v", secrets)
	}
	if _, _, err := service.Resolve(ctx, []Var{{Key: "X", Value: "secret://prod/web/db#missing"}}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing key: err = %v", err)
	}
	if _, _, err := service.Resolve(ctx, []Var{{Key: "X", Value: "secret://nope/web/db#k"}}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("missing store: err = %v", err)
	}
	if _, _, err := service.Resolve(ctx, []Var{{Key: "X", Value: "secret://prod/other#k"}}); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("missing path: err = %v", err)
	}
	tested, err := service.Test(ctx, store.ID)
	if err != nil || tested.LastTestAt == 0 || tested.LastTestErr != "" {
		t.Fatalf("test = %#v, %v", tested, err)
	}
	if _, err := service.Save(ctx, store.ID, Input{Name: "prod", Kind: "vault", Address: server.URL, Mount: "kv", Namespace: "team", AuthMethod: "approle", Auth: Auth{RoleID: "role", SecretID: "wrong"}}); err != nil {
		t.Fatal(err)
	}
	tested, err = service.Test(ctx, store.ID)
	if err == nil || !strings.Contains(tested.LastTestErr, "invalid role or secret ID") || strings.Contains(tested.LastTestErr, "wrong") {
		t.Fatalf("failed test = %#v, %v", tested, err)
	}
}

func TestResolveInfisical(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/universal-auth/login":
			_, _ = w.Write([]byte(`{"accessToken":"inf.token","expiresIn":7200}`))
		case r.Header.Get("Authorization") != "Bearer inf.token":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/v3/secrets/raw/DB_PASSWORD":
			query := r.URL.Query()
			if query.Get("workspaceId") != "proj" || query.Get("environment") != "prod" || query.Get("secretPath") != "/web" {
				t.Errorf("query = %v", query)
			}
			_, _ = w.Write([]byte(`{"secret":{"secretKey":"DB_PASSWORD","secretValue":"s3cret"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Secret not found"}`))
		}
	}))
	defer server.Close()
	service, _ := testService()
	ctx := context.Background()
	if _, err := service.Save(ctx, "", Input{Name: "inf", Kind: "infisical", Address: server.URL, ProjectID: "proj", Environment: "prod", Auth: Auth{ClientID: "cid", ClientSecret: "cs"}}); err != nil {
		t.Fatal(err)
	}
	out, _, err := service.Resolve(ctx, []Var{{Key: "PW", Value: "secret://inf/web#DB_PASSWORD"}})
	if err != nil || out[0].Value != "s3cret" {
		t.Fatalf("out = %#v, %v", out, err)
	}
	if _, _, err := service.Resolve(ctx, []Var{{Key: "PW", Value: "secret://inf/web#OTHER"}}); err == nil || !strings.Contains(err.Error(), "Secret not found") {
		t.Fatalf("missing secret: err = %v", err)
	}
}
