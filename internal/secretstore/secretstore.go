// Package secretstore reads secrets from an outside secret manager
// (HashiCorp Vault KV v2 or Infisical) when a deploy needs them (plan P-23).
// A deploy variable whose value is a reference such as
//
//	secret://prod-vault/web/db#password
//
// is replaced by the secret at deploy time; the panel keeps only the
// reference, and the secret never lands in the panel's database. The panel
// signs in to each store with its own credentials, sealed at rest.
package secretstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid secret store request")
	ErrNotFound = errors.New("secret store not found")

	nameRule    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	addressRule = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:\d{1,5})?(/[A-Za-z0-9._~/-]*)?$`)
	pathRule    = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,200}$`)
	keyRule     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	refRule     = regexp.MustCompile(`^secret://([a-z0-9][a-z0-9-]{0,39})/([A-Za-z0-9._/-]{0,200})#([A-Za-z0-9._-]{1,128})$`)
)

const (
	storesKey = "secretstore.stores"
	maxStores = 20
	// Prefix marks a variable value that is a reference to a secret.
	Prefix = "secret://"
)

type invalidError string

func (e invalidError) Error() string        { return string(e) }
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error {
	return invalidError(fmt.Sprintf(format, args...))
}

// Store keeps the settings (the panel settings store).
type Store interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

// Secrets seals the sign-in credentials at rest.
type Secrets struct {
	Seal func(string) (string, error)
	Open func(string) (string, error)
}

// Config is one secret manager the panel can read from.
type Config struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // vault | infisical
	Address     string `json:"address"`
	Mount       string `json:"mount,omitempty"`       // vault: KV v2 mount
	Namespace   string `json:"namespace,omitempty"`   // vault enterprise namespace
	ProjectID   string `json:"projectId,omitempty"`   // infisical
	Environment string `json:"environment,omitempty"` // infisical
	AuthMethod  string `json:"authMethod"`            // token | approle | universal
	SealedAuth  string `json:"sealedAuth"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	LastTestAt  int64  `json:"lastTestAt,omitempty"`
	LastTestErr string `json:"lastTestError,omitempty"`
}

// Auth is what the panel signs in with. Which fields count depends on the
// method: token; roleId and secretId (AppRole); clientId and clientSecret
// (Infisical universal auth).
type Auth struct {
	Token        string `json:"token,omitempty"`
	RoleID       string `json:"roleId,omitempty"`
	SecretID     string `json:"secretId,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
}

func (a Auth) empty() bool { return a == Auth{} }

// Input is a store as the browser sends it; an empty Auth keeps the saved one.
type Input struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Address     string `json:"address"`
	Mount       string `json:"mount"`
	Namespace   string `json:"namespace"`
	ProjectID   string `json:"projectId"`
	Environment string `json:"environment"`
	AuthMethod  string `json:"authMethod"`
	Auth        Auth   `json:"auth"`
}

// View is a store without its credentials.
type View struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Address     string `json:"address"`
	Mount       string `json:"mount,omitempty"`
	Namespace   string `json:"namespace,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
	Environment string `json:"environment,omitempty"`
	AuthMethod  string `json:"authMethod"`
	UpdatedAt   int64  `json:"updatedAt"`
	LastTestAt  int64  `json:"lastTestAt,omitempty"`
	LastTestErr string `json:"lastTestError,omitempty"`
	Example     string `json:"example"`
}

// Service manages the stores and reads secrets from them.
type Service struct {
	Store   Store
	Secrets Secrets
	// Client is the HTTP client; nil uses one with a 15 second timeout.
	Client *http.Client

	mu sync.Mutex
}

func newID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (s *Service) load(ctx context.Context) ([]Config, error) {
	if s == nil || s.Store == nil {
		return nil, errors.New("secret stores are unavailable")
	}
	raw, ok, err := s.Store.Get(ctx, storesKey)
	if err != nil {
		return nil, err
	}
	stores := []Config{}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &stores); err != nil {
			return nil, err
		}
	}
	return stores, nil
}

func (s *Service) save(ctx context.Context, stores []Config) error {
	data, err := json.Marshal(stores)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{storesKey: string(data)})
}

func view(config Config) View {
	return View{ID: config.ID, Name: config.Name, Kind: config.Kind, Address: config.Address, Mount: config.Mount, Namespace: config.Namespace,
		ProjectID: config.ProjectID, Environment: config.Environment, AuthMethod: config.AuthMethod, UpdatedAt: config.UpdatedAt,
		LastTestAt: config.LastTestAt, LastTestErr: config.LastTestErr, Example: Prefix + config.Name + "/app/db#password"}
}

// List returns the stores by name, without credentials.
func (s *Service) List(ctx context.Context) ([]View, error) {
	stores, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(stores, func(i, j int) bool { return stores[i].Name < stores[j].Name })
	views := []View{}
	for _, config := range stores {
		views = append(views, view(config))
	}
	return views, nil
}

// normalize checks a store's settings.
func normalize(input Input) (Config, error) {
	config := Config{Name: strings.TrimSpace(input.Name), Kind: strings.TrimSpace(input.Kind), Address: strings.TrimRight(strings.TrimSpace(input.Address), "/"),
		Mount: strings.Trim(strings.TrimSpace(input.Mount), "/"), Namespace: strings.Trim(strings.TrimSpace(input.Namespace), "/"),
		ProjectID: strings.TrimSpace(input.ProjectID), Environment: strings.TrimSpace(input.Environment), AuthMethod: strings.TrimSpace(input.AuthMethod)}
	if !nameRule.MatchString(config.Name) {
		return config, invalid("名称只能用小写字母、数字和 -，最长 40 个字符")
	}
	if !addressRule.MatchString(config.Address) || len(config.Address) > 300 {
		return config, invalid("地址需为 http(s) 网址，例如 https://vault.example.com:8200")
	}
	switch config.Kind {
	case "vault":
		if config.Mount == "" {
			config.Mount = "secret"
		}
		config.ProjectID, config.Environment = "", ""
		if !pathRule.MatchString(config.Mount) || !pathRule.MatchString(config.Namespace) || strings.Contains(config.Mount+config.Namespace, "..") {
			return config, invalid("KV 挂载点或命名空间无效")
		}
		if config.AuthMethod != "token" && config.AuthMethod != "approle" {
			return config, invalid("Vault 的登录方式只能是令牌或 AppRole")
		}
	case "infisical":
		config.Mount, config.Namespace, config.AuthMethod = "", "", "universal"
		if !keyRule.MatchString(config.ProjectID) || !keyRule.MatchString(config.Environment) {
			return config, invalid("Infisical 需要填写项目 ID 和环境（例如 prod）")
		}
	default:
		return config, invalid("类型只能是 Vault 或 Infisical")
	}
	return config, nil
}

func checkAuth(method string, auth Auth) error {
	clean := func(value string) bool {
		return value != "" && len(value) <= 4096 && !strings.ContainsAny(value, "\r\n\x00")
	}
	switch method {
	case "token":
		if !clean(auth.Token) {
			return invalid("请填写 Vault 令牌")
		}
	case "approle":
		if !clean(auth.RoleID) || !clean(auth.SecretID) {
			return invalid("请填写 AppRole 的 role_id 和 secret_id")
		}
	case "universal":
		if !clean(auth.ClientID) || !clean(auth.ClientSecret) {
			return invalid("请填写机器身份的 Client ID 和 Client Secret")
		}
	}
	return nil
}

// Save creates a store (empty id) or changes one; an empty Auth keeps the
// saved credentials as long as the sign-in method stays the same.
func (s *Service) Save(ctx context.Context, id string, input Input) (View, error) {
	config, err := normalize(input)
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stores, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	index := -1
	for i, existing := range stores {
		if existing.ID == id && id != "" {
			index = i
		} else if existing.Name == config.Name {
			return View{}, invalid("已有同名密钥库")
		}
	}
	if id != "" && index < 0 {
		return View{}, ErrNotFound
	}
	if id == "" && len(stores) >= maxStores {
		return View{}, invalid("最多保存 %d 个密钥库", maxStores)
	}
	keep := index >= 0 && input.Auth.empty() && stores[index].AuthMethod == config.AuthMethod
	if keep {
		config.SealedAuth = stores[index].SealedAuth
	} else {
		if err := checkAuth(config.AuthMethod, input.Auth); err != nil {
			return View{}, err
		}
		raw, _ := json.Marshal(input.Auth)
		if s.Secrets.Seal == nil {
			return View{}, errors.New("secret encryption is unavailable")
		}
		if config.SealedAuth, err = s.Secrets.Seal(string(raw)); err != nil {
			return View{}, err
		}
	}
	now := time.Now().Unix()
	if index >= 0 {
		config.ID, config.CreatedAt = stores[index].ID, stores[index].CreatedAt
		if keep && stores[index].Address == config.Address {
			config.LastTestAt, config.LastTestErr = stores[index].LastTestAt, stores[index].LastTestErr
		}
		config.UpdatedAt = now
		stores[index] = config
	} else {
		config.ID, config.CreatedAt, config.UpdatedAt = newID(), now, now
		stores = append(stores, config)
	}
	return view(config), s.save(ctx, stores)
}

// Delete removes a store. Variables that still refer to it fail at the
// next deploy and say which store is missing.
func (s *Service) Delete(ctx context.Context, id string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stores, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	for index, config := range stores {
		if config.ID == id {
			return view(config), s.save(ctx, append(stores[:index], stores[index+1:]...))
		}
	}
	return View{}, ErrNotFound
}

func (s *Service) byName(ctx context.Context, name string) (Config, Auth, error) {
	stores, err := s.load(ctx)
	if err != nil {
		return Config{}, Auth{}, err
	}
	for _, config := range stores {
		if config.Name == name {
			auth, err := s.auth(config)
			return config, auth, err
		}
	}
	return Config{}, Auth{}, fmt.Errorf("没有名为 %s 的密钥库", name)
}

func (s *Service) auth(config Config) (Auth, error) {
	if s.Secrets.Open == nil {
		return Auth{}, errors.New("secret encryption is unavailable")
	}
	plain, err := s.Secrets.Open(config.SealedAuth)
	if err != nil {
		return Auth{}, err
	}
	var auth Auth
	return auth, json.Unmarshal([]byte(plain), &auth)
}

// Test signs in to a store and records the result.
func (s *Service) Test(ctx context.Context, id string) (View, error) {
	stores, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	var config Config
	for _, item := range stores {
		if item.ID == id {
			config = item
		}
	}
	if config.ID == "" {
		return View{}, ErrNotFound
	}
	auth, err := s.auth(config)
	if err == nil {
		_, err = s.session(ctx, config, auth)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stores, loadErr := s.load(ctx)
	if loadErr != nil {
		return View{}, loadErr
	}
	for index := range stores {
		if stores[index].ID == id {
			stores[index].LastTestAt, stores[index].LastTestErr = time.Now().Unix(), ""
			if err != nil {
				stores[index].LastTestErr = clip(err.Error(), 300)
			}
			config = stores[index]
		}
	}
	if saveErr := s.save(ctx, stores); saveErr != nil {
		return View{}, saveErr
	}
	return view(config), err
}

// ---- references ----

// Reference is one parsed secret://store/path#key value.
type Reference struct {
	Store string
	Path  string
	Key   string
}

// IsReference reports whether a variable value refers to a secret.
func IsReference(value string) bool { return strings.HasPrefix(value, Prefix) }

// ParseReference reads secret://store/path#key.
func ParseReference(value string) (Reference, error) {
	match := refRule.FindStringSubmatch(value)
	if match == nil || strings.Contains(match[2], "..") {
		return Reference{}, invalid("密钥引用格式应为 secret://库名/路径#键")
	}
	return Reference{Store: match[1], Path: strings.Trim(match[2], "/"), Key: match[3]}, nil
}

// Var is one name and value, the shape deploys use.
type Var struct {
	Key   string
	Value string
}

// Resolve replaces every reference in vars with its secret. It signs in to
// each store once and reads each path once. It returns the secrets it read,
// so the caller can keep them out of logs.
func (s *Service) Resolve(ctx context.Context, vars []Var) ([]Var, []string, error) {
	out := make([]Var, len(vars))
	copy(out, vars)
	sessions := map[string]*session{}
	documents := map[string]map[string]string{}
	secrets := []string{}
	for index, item := range out {
		if !IsReference(item.Value) {
			continue
		}
		ref, err := ParseReference(item.Value)
		if err != nil {
			return nil, nil, fmt.Errorf("变量 %s：%w", item.Key, err)
		}
		current := sessions[ref.Store]
		if current == nil {
			config, auth, err := s.byName(ctx, ref.Store)
			if err != nil {
				return nil, nil, fmt.Errorf("变量 %s：%w", item.Key, err)
			}
			if current, err = s.session(ctx, config, auth); err != nil {
				return nil, nil, fmt.Errorf("变量 %s：登录密钥库 %s 失败：%w", item.Key, ref.Store, err)
			}
			sessions[ref.Store] = current
		}
		cacheKey := ref.Store + "\x00" + ref.Path
		value := ""
		if current.config.Kind == "vault" {
			document, ok := documents[cacheKey]
			if !ok {
				if document, err = current.vaultRead(ctx, ref.Path); err != nil {
					return nil, nil, fmt.Errorf("变量 %s：读取 %s 失败：%w", item.Key, ref.Path, err)
				}
				documents[cacheKey] = document
			}
			var found bool
			if value, found = document[ref.Key]; !found {
				return nil, nil, fmt.Errorf("变量 %s：%s 里没有键 %s", item.Key, ref.Path, ref.Key)
			}
		} else {
			secret, err := current.infisicalRead(ctx, ref.Path, ref.Key)
			if err != nil {
				return nil, nil, fmt.Errorf("变量 %s：读取 %s 失败：%w", item.Key, ref.Key, err)
			}
			value = secret
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, nil, fmt.Errorf("变量 %s：密钥的值不能换行", item.Key)
		}
		out[index].Value = value
		if value != "" {
			secrets = append(secrets, value)
		}
	}
	return out, secrets, nil
}

// ---- the two secret managers ----

type session struct {
	service *Service
	config  Config
	token   string
}

func (s *Service) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (s *Service) session(ctx context.Context, config Config, auth Auth) (*session, error) {
	current := &session{service: s, config: config}
	switch config.AuthMethod {
	case "token":
		current.token = auth.Token
		var out struct {
			Data struct {
				TTL int64 `json:"ttl"`
			} `json:"data"`
		}
		return current, current.call(ctx, http.MethodGet, "/v1/auth/token/lookup-self", nil, &out)
	case "approle":
		var out struct {
			Auth struct {
				ClientToken string `json:"client_token"`
			} `json:"auth"`
		}
		if err := current.call(ctx, http.MethodPost, "/v1/auth/approle/login", map[string]string{"role_id": auth.RoleID, "secret_id": auth.SecretID}, &out); err != nil {
			return nil, err
		}
		if out.Auth.ClientToken == "" {
			return nil, errors.New("Vault 没有返回令牌")
		}
		current.token = out.Auth.ClientToken
	case "universal":
		var out struct {
			AccessToken string `json:"accessToken"`
		}
		if err := current.call(ctx, http.MethodPost, "/api/v1/auth/universal-auth/login", map[string]string{"clientId": auth.ClientID, "clientSecret": auth.ClientSecret}, &out); err != nil {
			return nil, err
		}
		if out.AccessToken == "" {
			return nil, errors.New("Infisical 没有返回令牌")
		}
		current.token = out.AccessToken
	default:
		return nil, invalid("登录方式无效")
	}
	return current, nil
}

func (c *session) vaultRead(ctx context.Context, secretPath string) (map[string]string, error) {
	var out struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/"+escapePath(c.config.Mount)+"/data/"+escapePath(secretPath), nil, &out); err != nil {
		return nil, err
	}
	document := map[string]string{}
	for key, value := range out.Data.Data {
		switch typed := value.(type) {
		case string:
			document[key] = typed
		case nil:
			document[key] = ""
		default:
			raw, _ := json.Marshal(typed)
			document[key] = string(raw)
		}
	}
	return document, nil
}

func (c *session) infisicalRead(ctx context.Context, secretPath, key string) (string, error) {
	query := url.Values{}
	query.Set("workspaceId", c.config.ProjectID)
	query.Set("environment", c.config.Environment)
	query.Set("secretPath", "/"+secretPath)
	var out struct {
		Secret struct {
			SecretValue string `json:"secretValue"`
		} `json:"secret"`
	}
	if err := c.call(ctx, http.MethodGet, "/api/v3/secrets/raw/"+url.PathEscape(key)+"?"+query.Encode(), nil, &out); err != nil {
		return "", err
	}
	return out.Secret.SecretValue, nil
}

func escapePath(value string) string {
	parts := strings.Split(strings.Trim(value, "/"), "/")
	for index, part := range parts {
		parts[index] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// call sends one request and reads a JSON answer. Errors name the HTTP
// status and the manager's own message, never the request body.
func (c *session) call(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.config.Address+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		if c.config.Kind == "vault" {
			request.Header.Set("X-Vault-Token", c.token)
		} else {
			request.Header.Set("Authorization", "Bearer "+c.token)
		}
	}
	if c.config.Kind == "vault" && c.config.Namespace != "" {
		request.Header.Set("X-Vault-Namespace", c.config.Namespace)
	}
	response, err := c.service.client().Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("连不上 %s：%v", c.config.Address, urlErr.Err)
		}
		return err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("HTTP %d %s", response.StatusCode, managerMessage(raw))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("返回的不是 JSON")
		}
	}
	return nil
}

// managerMessage pulls the error text out of a Vault or Infisical answer.
func managerMessage(raw []byte) string {
	var answer struct {
		Errors  []string `json:"errors"`
		Message string   `json:"message"`
	}
	if json.Unmarshal(raw, &answer) == nil {
		if len(answer.Errors) > 0 {
			return clip(strings.Join(answer.Errors, "; "), 200)
		}
		if answer.Message != "" {
			return clip(answer.Message, 200)
		}
	}
	return ""
}

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
