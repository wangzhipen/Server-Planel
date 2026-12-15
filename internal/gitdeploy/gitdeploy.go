// Package gitdeploy deploys applications from a Git repository to a managed
// host: every run clones the branch into a new release directory, builds it,
// points "current" at it, runs the deploy command and checks health; when
// the deploy or the check fails, "current" goes back to the previous release
// and that release is deployed again. Runs can be started from the panel or
// by a push webhook. Environment variables are versioned and sealed at rest.
package gitdeploy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/secretstore"
)

var (
	ErrInvalid  = errors.New("invalid deploy request")
	ErrNotFound = errors.New("deploy app not found")
	ErrBusy     = errors.New("a deploy of this app is already running")
	ErrDenied   = errors.New("webhook signature does not match")

	nameRule    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	repoRule    = regexp.MustCompile(`^(https?://[A-Za-z0-9.-]+(:\d+)?/[A-Za-z0-9._~/%+-]+|git@[A-Za-z0-9.-]+:[A-Za-z0-9._~/+-]+|ssh://[A-Za-z0-9.@-]+(:\d+)?/[A-Za-z0-9._~/+-]+)$`)
	branchRule  = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)
	dirRule     = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,200}$`)
	keyRule     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	composeRule = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]{0,199}$`)
	secretKey   = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|auth|cookie|session|private|dsn|database_url)`)
	releaseRule = regexp.MustCompile(`^\d{14}$`)
	healthRule  = regexp.MustCompile(`^https?://[^\s'"\x60\\]+$`)
)

const (
	appsKey    = "gitdeploy.apps"
	runsPrefix = "gitdeploy.runs."
	maxRuns    = 30
	maxEnvVers = 20
	maxLog     = 64 << 10
	masked     = "••••••"
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Store keeps the apps and their runs (the panel settings store).
type Store interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

// Runner runs a root script on a host as user.
type Runner func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error)

// Sealer protects environment values and webhook secrets at rest.
type Sealer struct {
	Seal func(string) (string, error)
	Open func(string) (string, error)
}

// EnvVar is one environment variable.
type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// EnvVersion is one saved set of variables.
type EnvVersion struct {
	Version int    `json:"version"`
	At      int64  `json:"at"`
	User    string `json:"user"`
	Note    string `json:"note,omitempty"`
	Sealed  string `json:"sealed"`
}

// App is one application deployed from Git.
type App struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	HostID    string `json:"hostId"`
	Repo      string `json:"repo"`
	Branch    string `json:"branch"`
	Dir       string `json:"dir"`
	Build     string `json:"build"`
	PreDeploy string `json:"preDeploy,omitempty"`
	Deploy    string `json:"deploy"`
	// Mode "compose" builds and starts the repository's Docker Compose
	// project itself: every release tags its images, so a rollback starts
	// the old images again without building. Build and Deploy then run
	// before the Compose build and after the start, and may be empty.
	Mode          string       `json:"mode,omitempty"`
	ComposeFile   string       `json:"composeFile,omitempty"`
	HealthURL     string       `json:"healthUrl"`
	HealthSeconds int          `json:"healthSeconds"`
	Keep          int          `json:"keep"`
	Owner         string       `json:"owner"`
	CreatedAt     int64        `json:"createdAt"`
	UpdatedAt     int64        `json:"updatedAt"`
	SealedSecret  string       `json:"sealedSecret"`
	EnvVersions   []EnvVersion `json:"envVersions"`
	// Pull-request previews (plan P-22): each open PR from this repository
	// into Branch gets its own copy under Dir/previews, on its own port.
	Previews      bool   `json:"previews,omitempty"`
	PreviewDeploy string `json:"previewDeploy,omitempty"`
	PreviewStop   string `json:"previewStop,omitempty"`
	PreviewPort   int    `json:"previewPort,omitempty"`
	PreviewURL    string `json:"previewUrl,omitempty"`
}

// Run is one deploy or rollback.
type Run struct {
	ID         string `json:"id"`
	AppID      string `json:"appId"`
	HostID     string `json:"hostId"`
	Trigger    string `json:"trigger"` // manual | webhook | rollback
	User       string `json:"user"`
	Status     string `json:"status"` // running | success | failed | rolled_back
	Commit     string `json:"commit,omitempty"`
	Message    string `json:"message,omitempty"`
	Release    string `json:"release,omitempty"`
	RolledTo   string `json:"rolledTo,omitempty"`
	EnvVersion int    `json:"envVersion"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished,omitempty"`
	Error      string `json:"error,omitempty"`
	Log        string `json:"log,omitempty"`
	// Needs names what the host lacks for a Compose deploy: docker,
	// docker-start or compose.
	Needs string `json:"needs,omitempty"`
	// AppName is filled in only by Recent.
	AppName string `json:"appName,omitempty"`
}

// Service manages apps and runs them.
type Service struct {
	Store  Store
	Run    Runner
	Sealer Sealer
	// Finished is told about every finished run (audit, alerts).
	Finished func(ctx context.Context, app App, run Run)
	// ResolveOwner looks up the current user/role for webhook-triggered runs
	// so non-admin app owners are never elevated to admin.
	ResolveOwner func(ctx context.Context, userID string) (hosts.User, error)
	// PreviewFinished is told about every finished preview deploy or removal.
	PreviewFinished func(ctx context.Context, app App, preview Preview)
	// ResolveSecrets swaps secret://store/path#key values for the secrets in
	// an outside secret manager just before a run (plan P-23). It returns
	// the secrets it read so they stay out of the run log.
	ResolveSecrets func(ctx context.Context, vars []EnvVar) ([]EnvVar, []string, error)

	mu      sync.Mutex
	running map[string]bool
}

func newID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

var shellQuote = shellquote.Quote

func (s *Service) seal(value string) (string, error) {
	if s.Sealer.Seal == nil {
		return "", errors.New("secret encryption is unavailable")
	}
	return s.Sealer.Seal(value)
}

func (s *Service) open(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if s.Sealer.Open == nil {
		return "", errors.New("secret encryption is unavailable")
	}
	return s.Sealer.Open(value)
}

func (s *Service) loadApps(ctx context.Context) ([]App, error) {
	if s == nil || s.Store == nil {
		return nil, errors.New("git deploy is unavailable")
	}
	raw, ok, err := s.Store.Get(ctx, appsKey)
	if err != nil {
		return nil, err
	}
	apps := []App{}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &apps); err != nil {
			return nil, err
		}
	}
	return apps, nil
}

func (s *Service) saveApps(ctx context.Context, apps []App) error {
	data, err := json.Marshal(apps)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{appsKey: string(data)})
}

// Apps lists the apps, newest first.
func (s *Service) Apps(ctx context.Context) ([]App, error) {
	apps, err := s.loadApps(ctx)
	sort.SliceStable(apps, func(i, j int) bool { return apps[i].CreatedAt > apps[j].CreatedAt })
	return apps, err
}

// Get returns one app.
func (s *Service) Get(ctx context.Context, id string) (App, error) {
	apps, err := s.loadApps(ctx)
	if err != nil {
		return App{}, err
	}
	for _, app := range apps {
		if app.ID == id {
			return app, nil
		}
	}
	return App{}, ErrNotFound
}

// normalize checks the editable fields.
func normalize(app App) (App, error) {
	app.Name, app.HostID, app.Repo = strings.TrimSpace(app.Name), strings.TrimSpace(app.HostID), strings.TrimSpace(app.Repo)
	app.Branch, app.Dir = strings.TrimSpace(app.Branch), strings.TrimRight(strings.TrimSpace(app.Dir), "/")
	app.Build, app.PreDeploy, app.Deploy, app.HealthURL = strings.TrimSpace(app.Build), strings.TrimSpace(app.PreDeploy), strings.TrimSpace(app.Deploy), strings.TrimSpace(app.HealthURL)
	app.Mode, app.ComposeFile = strings.TrimSpace(app.Mode), strings.Trim(strings.TrimSpace(app.ComposeFile), "/")
	if app.Mode != ModeCompose {
		app.ComposeFile = ""
	}
	if app.Branch == "" {
		app.Branch = "main"
	}
	if app.Dir == "" {
		app.Dir = "/opt/apps/" + app.Name
	}
	switch {
	case !nameRule.MatchString(app.Name):
		return app, invalid("名称只能用小写字母、数字和 -，最长 40 个字符")
	case app.HostID == "":
		return app, invalid("请选择主机")
	case !repoRule.MatchString(app.Repo) || len(app.Repo) > 300:
		return app, invalid("仓库地址无效，支持 https://、ssh:// 和 git@ 格式")
	case !branchRule.MatchString(app.Branch) || strings.Contains(app.Branch, ".."):
		return app, invalid("分支名无效")
	case !dirRule.MatchString(app.Dir) || strings.Contains(app.Dir, "..") || strings.Count(app.Dir, "/") < 2:
		return app, invalid("部署目录需为至少两级的绝对路径，例如 /opt/apps/web")
	case app.Mode != "" && app.Mode != ModeCompose:
		return app, invalid("部署方式无效")
	case app.Mode == ModeCompose && app.ComposeFile != "" && (!composeRule.MatchString(app.ComposeFile) || strings.Contains(app.ComposeFile, "..")):
		return app, invalid("Compose 文件需为仓库里的相对路径，例如 deploy/compose.yaml")
	case app.Mode != ModeCompose && app.Deploy == "":
		return app, invalid("请填写部署命令")
	case strings.ContainsAny(app.Build+app.PreDeploy+app.Deploy, "\x00") || len(app.Build) > 2000 || len(app.PreDeploy) > 2000 || len(app.Deploy) > 2000:
		return app, invalid("构建或部署命令太长")
	case app.HealthURL != "" && !healthRule.MatchString(app.HealthURL):
		return app, invalid("健康检查地址需为 http(s) 网址")
	}
	if err := normalizePreview(&app); err != nil {
		return app, err
	}
	cleanDir := path.Clean(app.Dir)
	for _, reserved := range []string{"/", "/etc", "/usr", "/bin", "/sbin", "/root", "/boot", "/proc", "/sys", "/dev"} {
		if cleanDir == reserved || (reserved != "/" && strings.HasPrefix(cleanDir, reserved+"/")) {
			return app, invalid("部署目录不能是系统目录")
		}
	}
	for _, topOnly := range []string{"/var", "/home", "/opt", "/srv"} {
		if cleanDir == topOnly {
			return app, invalid("部署目录不能是系统目录")
		}
	}
	app.Dir = cleanDir
	if app.HealthSeconds <= 0 {
		app.HealthSeconds = 60
	}
	if app.HealthSeconds > 600 {
		app.HealthSeconds = 600
	}
	if app.Keep <= 0 {
		app.Keep = 5
	}
	if app.Keep > 20 {
		app.Keep = 20
	}
	return app, nil
}

// Create adds an app and returns it with its webhook secret (shown once).
func (s *Service) Create(ctx context.Context, owner string, input App) (App, string, error) {
	app, err := normalize(input)
	if err != nil {
		return App{}, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	apps, err := s.loadApps(ctx)
	if err != nil {
		return App{}, "", err
	}
	for _, existing := range apps {
		if existing.Name == app.Name {
			return App{}, "", invalid("已有同名应用")
		}
	}
	secret := newID() + newID()
	sealed, err := s.seal(secret)
	if err != nil {
		return App{}, "", err
	}
	now := time.Now().Unix()
	app.ID, app.Owner, app.CreatedAt, app.UpdatedAt, app.SealedSecret, app.EnvVersions = newID(), owner, now, now, sealed, []EnvVersion{}
	if err := s.saveApps(ctx, append(apps, app)); err != nil {
		return App{}, "", err
	}
	return app, secret, nil
}

// Update changes an app's settings; its secret and variables stay.
func (s *Service) Update(ctx context.Context, id string, input App) (App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apps, err := s.loadApps(ctx)
	if err != nil {
		return App{}, err
	}
	for index, existing := range apps {
		if existing.ID != id {
			continue
		}
		input.Name = existing.Name
		app, err := normalize(input)
		if err != nil {
			return App{}, err
		}
		app.ID, app.Owner, app.CreatedAt, app.SealedSecret, app.EnvVersions = existing.ID, existing.Owner, existing.CreatedAt, existing.SealedSecret, existing.EnvVersions
		app.UpdatedAt = time.Now().Unix()
		apps[index] = app
		return app, s.saveApps(ctx, apps)
	}
	return App{}, ErrNotFound
}

// Delete removes an app and its run history; the host is left as it is.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	apps, err := s.loadApps(ctx)
	if err != nil {
		return err
	}
	kept := apps[:0]
	found := false
	for _, app := range apps {
		if app.ID == id {
			found = true
			continue
		}
		kept = append(kept, app)
	}
	if !found {
		return ErrNotFound
	}
	if err := s.saveApps(ctx, kept); err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{runsPrefix + id: "[]", previewsPrefix + id: "[]"})
}

// RotateSecret gives the app a new webhook secret and returns it.
func (s *Service) RotateSecret(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apps, err := s.loadApps(ctx)
	if err != nil {
		return "", err
	}
	for index := range apps {
		if apps[index].ID == id {
			secret := newID() + newID()
			sealed, err := s.seal(secret)
			if err != nil {
				return "", err
			}
			apps[index].SealedSecret = sealed
			return secret, s.saveApps(ctx, apps)
		}
	}
	return "", ErrNotFound
}

// ---- environment ----

func (s *Service) versionVars(version EnvVersion) ([]EnvVar, error) {
	plain, err := s.open(version.Sealed)
	if err != nil {
		return nil, err
	}
	vars := []EnvVar{}
	if plain != "" {
		err = json.Unmarshal([]byte(plain), &vars)
	}
	return vars, err
}

// CurrentEnv returns the latest variables (version 0 when there are none).
func (s *Service) CurrentEnv(app App) ([]EnvVar, int, error) {
	if len(app.EnvVersions) == 0 {
		return []EnvVar{}, 0, nil
	}
	latest := app.EnvVersions[len(app.EnvVersions)-1]
	vars, err := s.versionVars(latest)
	return vars, latest.Version, err
}

// MaskedVar is a variable as the browser sees it.
type MaskedVar struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// Mask hides secret-looking values.
func Mask(vars []EnvVar) []MaskedVar {
	out := []MaskedVar{}
	for _, item := range vars {
		entry := MaskedVar{Key: item.Key, Value: item.Value}
		// A reference names where the secret lives, not the secret itself.
		if secretKey.MatchString(item.Key) && item.Value != "" && !secretstore.IsReference(item.Value) {
			entry.Secret, entry.Value = true, masked
		}
		out = append(out, entry)
	}
	return out
}

// EnvInput is one variable sent by the browser; Keep leaves a masked value
// as it was.
type EnvInput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Keep  bool   `json:"keep"`
}

// SaveEnv stores a new version of the variables.
func (s *Service) SaveEnv(ctx context.Context, id, user, note string, input []EnvInput) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apps, err := s.loadApps(ctx)
	if err != nil {
		return 0, err
	}
	for index := range apps {
		if apps[index].ID != id {
			continue
		}
		current, version, err := s.CurrentEnv(apps[index])
		if err != nil {
			return 0, err
		}
		old := map[string]string{}
		for _, item := range current {
			old[item.Key] = item.Value
		}
		vars := []EnvVar{}
		seen := map[string]bool{}
		for _, item := range input {
			item.Key = strings.TrimSpace(item.Key)
			if !keyRule.MatchString(item.Key) {
				return 0, invalid("变量名无效：%s", item.Key)
			}
			if seen[item.Key] {
				return 0, invalid("变量 %s 重复", item.Key)
			}
			seen[item.Key] = true
			value := item.Value
			if item.Keep {
				previous, ok := old[item.Key]
				if !ok {
					return 0, invalid("变量 %s 在主机上已不存在，请重新填写", item.Key)
				}
				value = previous
			}
			if strings.ContainsAny(value, "\r\n\x00") || len(value) > 8000 {
				return 0, invalid("变量 %s 的值不能换行", item.Key)
			}
			if secretstore.IsReference(value) {
				if _, err := secretstore.ParseReference(value); err != nil {
					return 0, invalid("变量 %s：密钥引用格式应为 secret://库名/路径#键", item.Key)
				}
			}
			vars = append(vars, EnvVar{Key: item.Key, Value: value})
		}
		if len(vars) > 300 {
			return 0, invalid("变量太多（最多 300 个）")
		}
		raw, _ := json.Marshal(vars)
		sealed, err := s.seal(string(raw))
		if err != nil {
			return 0, err
		}
		next := EnvVersion{Version: version + 1, At: time.Now().Unix(), User: user, Note: clip(strings.TrimSpace(note), 200), Sealed: sealed}
		versions := append(apps[index].EnvVersions, next)
		if len(versions) > maxEnvVers {
			versions = versions[len(versions)-maxEnvVers:]
		}
		apps[index].EnvVersions = versions
		return next.Version, s.saveApps(ctx, apps)
	}
	return 0, ErrNotFound
}

// VersionView is one stored version with what changed from the one before;
// secret values never leave the panel.
type VersionView struct {
	Version int         `json:"version"`
	At      int64       `json:"at"`
	User    string      `json:"user"`
	Note    string      `json:"note,omitempty"`
	Vars    []MaskedVar `json:"vars"`
	Added   []string    `json:"added"`
	Removed []string    `json:"removed"`
	Changed []string    `json:"changed"`
}

// Versions lists the variable versions, newest first.
func (s *Service) Versions(app App) ([]VersionView, error) {
	views := []VersionView{}
	previous := map[string]string{}
	for _, version := range app.EnvVersions {
		vars, err := s.versionVars(version)
		if err != nil {
			return nil, err
		}
		view := VersionView{Version: version.Version, At: version.At, User: version.User, Note: version.Note, Vars: Mask(vars), Added: []string{}, Removed: []string{}, Changed: []string{}}
		now := map[string]string{}
		for _, item := range vars {
			now[item.Key] = item.Value
			if old, ok := previous[item.Key]; !ok {
				view.Added = append(view.Added, item.Key)
			} else if old != item.Value {
				view.Changed = append(view.Changed, item.Key)
			}
		}
		for key := range previous {
			if _, ok := now[key]; !ok {
				view.Removed = append(view.Removed, key)
			}
		}
		sort.Strings(view.Removed)
		previous = now
		views = append(views, view)
	}
	for left, right := 0, len(views)-1; left < right; left, right = left+1, right-1 {
		views[left], views[right] = views[right], views[left]
	}
	return views, nil
}

// RestoreEnv saves an old version again as the newest one.
func (s *Service) RestoreEnv(ctx context.Context, id, user string, version int) (int, error) {
	app, err := s.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	for _, item := range app.EnvVersions {
		if item.Version == version {
			vars, err := s.versionVars(item)
			if err != nil {
				return 0, err
			}
			input := []EnvInput{}
			for _, entry := range vars {
				input = append(input, EnvInput{Key: entry.Key, Value: entry.Value})
			}
			return s.SaveEnv(ctx, id, user, "恢复自版本 "+strconv.Itoa(version), input)
		}
	}
	return 0, ErrNotFound
}

// ---- runs ----

func (s *Service) loadRuns(ctx context.Context, appID string) ([]Run, error) {
	raw, ok, err := s.Store.Get(ctx, runsPrefix+appID)
	runs := []Run{}
	if err != nil || !ok || raw == "" {
		return runs, err
	}
	err = json.Unmarshal([]byte(raw), &runs)
	return runs, err
}

func (s *Service) putRun(ctx context.Context, run Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, _ := s.loadRuns(ctx, run.AppID)
	replaced := false
	for index := range runs {
		if runs[index].ID == run.ID {
			runs[index], replaced = run, true
		}
	}
	if !replaced {
		runs = append(runs, run)
	}
	if len(runs) > maxRuns {
		runs = runs[len(runs)-maxRuns:]
	}
	data, _ := json.Marshal(runs)
	_ = s.Store.SetMany(ctx, map[string]string{runsPrefix + run.AppID: string(data)})
}

// Runs lists an app's runs, newest first. A run still marked running that
// this panel process is not running was cut off by a restart.
func (s *Service) Runs(ctx context.Context, appID string) ([]Run, error) {
	runs, err := s.loadRuns(ctx, appID)
	s.mu.Lock()
	active := s.running[appID]
	s.mu.Unlock()
	for index := range runs {
		if runs[index].Status == "running" && !active {
			runs[index].Status, runs[index].Error = "failed", "面板在部署过程中重启，结果未知，请查看主机上的 current 版本"
		}
	}
	for left, right := 0, len(runs)-1; left < right; left, right = left+1, right-1 {
		runs[left], runs[right] = runs[right], runs[left]
	}
	return runs, err
}

// Recent lists finished runs on a host that started after since, for
// linking alerts to the release that may have caused them.
func (s *Service) Recent(ctx context.Context, hostID string, since int64) ([]Run, error) {
	apps, err := s.loadApps(ctx)
	if err != nil {
		return nil, err
	}
	out := []Run{}
	for _, app := range apps {
		if hostID != "" && app.HostID != hostID {
			continue
		}
		runs, _ := s.loadRuns(ctx, app.ID)
		for _, run := range runs {
			if run.Started >= since && run.Finished > 0 {
				run.Log, run.AppName = "", app.Name
				out = append(out, run)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out, nil
}

// redact keeps variable values out of the run log: a host shell that echoes
// the script would show the encoded file, and builds may print values.
func redact(output, envB64 string, vars []EnvVar, secrets ...string) string {
	if envB64 != "" {
		output = strings.ReplaceAll(output, envB64, "<redacted>")
	}
	// Secrets from an outside manager are hidden whatever their name.
	for _, secret := range secrets {
		if len(secret) >= 4 {
			output = strings.ReplaceAll(output, secret, masked)
		}
	}
	for _, item := range vars {
		if secretKey.MatchString(item.Key) && len(item.Value) >= 6 {
			output = strings.ReplaceAll(output, item.Value, masked)
		}
	}
	return output
}

// resolveSecrets reads the secret references in vars from their secret
// managers. Without references it changes nothing.
func (s *Service) resolveSecrets(ctx context.Context, vars []EnvVar) ([]EnvVar, []string, error) {
	found := false
	for _, item := range vars {
		if secretstore.IsReference(item.Value) {
			found = true
			break
		}
	}
	if !found {
		return vars, nil, nil
	}
	if s.ResolveSecrets == nil {
		return nil, nil, errors.New("读取外部密钥失败：面板没有配置密钥库")
	}
	resolved, secrets, err := s.ResolveSecrets(ctx, vars)
	if err != nil {
		return nil, nil, fmt.Errorf("读取外部密钥失败：%s", err.Error())
	}
	return resolved, secrets, nil
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}

// envFile writes the variables as shell assignments; docker compose and a
// sourcing shell both read them.
func envFile(vars []EnvVar) string {
	var builder strings.Builder
	for _, item := range vars {
		builder.WriteString(item.Key + "=" + shellQuote(item.Value) + "\n")
	}
	return builder.String()
}

// deployScript is the whole run on the host. It always exits 0 and reports
// through marker lines that the output parser reads at line starts.
func deployScript(app App, envB64 string, release string) string {
	build, deploy, compose := app.Build, app.Deploy, ""
	if app.Mode == ModeCompose {
		build, deploy, compose = composeBuild(app.Build), composeDeploy(app.Deploy), composeSetup(app)
	}
	health := "0"
	if app.HealthURL != "" {
		health = "1"
	}
	fetch := `command -v git >/dev/null 2>&1 || { echo "__FAILED__ 主机没有安装 git"; exit 0; }
N=$(date +%Y%m%d%H%M%S); T="$R/$N"; export SP_RELEASE="$N"
echo "==> git clone $REPO ($BRANCH)"
GIT_TERMINAL_PROMPT=0 git clone --depth 1 --branch "$BRANCH" "$REPO" "$T" 2>&1 || { rm -rf "$T"; echo "__FAILED__ 拉取代码失败（检查仓库地址、分支和主机上的访问凭据）"; exit 0; }
echo "__COMMIT__ $(cd "$T" && git rev-parse --short HEAD) $(cd "$T" && git log -1 --pretty=%s | tr -d '\r' | head -c 200)"
printf '%s' "$ENVB64" | base64 -d > "$T/.env"; chmod 600 "$T/.env"
if [ -n "$BUILD" ]; then
  echo "==> build"
  ( cd "$T" && set -a && . ./.env && set +a && sh -c "$BUILD" ) 2>&1 || { rm -rf "$T"; echo "__FAILED__ 构建失败，没有切换版本"; exit 0; }
fi
`
	if release != "" {
		// A rollback deploys a release that is already on the host.
		fetch = `N=` + shellQuote(release) + `; T="$R/$N"
[ -d "$T" ] || { echo "__FAILED__ 版本 $N 已不在主机上"; exit 0; }
`
	}
	return `set -u
D=` + shellQuote(app.Dir) + `; R="$D/releases"; REPO=` + shellQuote(app.Repo) + `; BRANCH=` + shellQuote(app.Branch) + `
BUILD=` + shellQuote(build) + `; PREDEPLOY=` + shellQuote(app.PreDeploy) + `; DEPLOY=` + shellQuote(deploy) + `; HEALTH=` + shellQuote(app.HealthURL) + `; HT=` + strconv.Itoa(app.HealthSeconds) + `; KEEP=` + strconv.Itoa(app.Keep) + `
ENVB64=` + shellQuote(envB64) + `
mkdir -p "$R" || { echo "__FAILED__ 无法创建 $R"; exit 0; }
if [ -e "$D/current" ] && [ ! -L "$D/current" ]; then echo "__FAILED__ $D/current 已存在且不是符号链接，请先移走它"; exit 0; fi
P=$(readlink "$D/current" 2>/dev/null || true)
untag() { :; }
` + compose + fetch + `switch() { ln -sfn "$1" "$D/current.sp-new" && mv -Tf "$D/current.sp-new" "$D/current"; }
deploy() { ( cd "$D/current" && set -a && . ./.env && set +a && sh -c "$DEPLOY" ) 2>&1; }
check() {
  [ ` + health + ` = 1 ] || return 0
  echo "==> health check $HEALTH (up to ${HT}s)"
  i=0; while [ "$i" -lt "$HT" ]; do
    if command -v curl >/dev/null 2>&1; then
      curl -fsS -o /dev/null -m 5 "$HEALTH" 2>/dev/null && { echo "healthy"; return 0; }
    elif command -v wget >/dev/null 2>&1; then
      wget -qO- -T 5 "$HEALTH" >/dev/null 2>&1 && { echo "healthy"; return 0; }
    else
      return 1
    fi
    sleep 3; i=$((i+3))
  done
  return 1
}
if [ -n "$PREDEPLOY" ] && [ -n "$P" ] && [ -d "$P" ] && [ "${P%/}" != "${T%/}" ]; then
  echo "==> pre-deploy"
  ( cd "$P" && set -a && . ./.env && set +a && sh -c "$PREDEPLOY" ) 2>&1 || { rm -rf -- "$T"; echo "__FAILED__ 发布前备份/前置脚本失败，没有切换版本"; exit 0; }
fi
switch "$T" || { echo "__FAILED__ 无法把 current 指向新版本"; exit 0; }
echo "==> deploy"
if deploy && check; then
  ls -1d "$R"/*/ 2>/dev/null | sort -r | tail -n +"$((KEEP+1))" | while read -r old; do [ "${old%/}" = "${T%/}" ] || [ "${old%/}" = "${P%/}" ] || { untag "${old%/}"; rm -rf "$old"; }; done
  echo "__RELEASE__ $N"
  exit 0
fi
if [ -n "$P" ] && [ -d "$P" ] && [ "${P%/}" != "${T%/}" ]; then
  echo "==> failed, rolling back to $(basename "$P")"
  switch "$P" || { echo "__FAILED__ 部署失败，且无法切回上一版本"; exit 0; }
  if deploy; then
    rm -rf -- "$T"
    echo "__ROLLEDBACK__ $(basename "$P") $N"
  else
    echo "__FAILED__ 部署失败，且回滚执行也失败"
  fi
else
  rm -rf -- "$T"
  echo "__FAILED__ 部署或健康检查失败，没有可回滚的上一版本"
fi
exit 0`
}

// ModeCompose deploys the repository's Docker Compose project.
const ModeCompose = "compose"

// composeSetup checks Docker before anything is fetched and defines the
// helpers the build, deploy and cleanup share. Images are tagged
// <repository>:sp-<release> so a release can start its own images again.
func composeSetup(app App) string {
	file := ""
	if app.ComposeFile != "" {
		file = "-f " + app.ComposeFile // composeRule: no spaces or quotes
	}
	return `command -v docker >/dev/null 2>&1 || { echo "__NEEDS__ docker"; echo "__FAILED__ 主机没有安装 Docker"; exit 0; }
docker info >/dev/null 2>&1 || { echo "__NEEDS__ docker-start"; echo "__FAILED__ Docker 没有运行"; exit 0; }
docker compose version >/dev/null 2>&1 || { echo "__NEEDS__ compose"; echo "__FAILED__ 主机没有 Docker Compose v2（docker compose 命令）"; exit 0; }
export SP_APP=` + shellQuote(app.Name) + `; export SP_CF=` + shellQuote(file) + `
untag() { [ -f "$1/.sp-images" ] || return 0; n=$(basename "$1"); while read -r img; do case "$img" in ""|*@*) continue;; esac; case "${img##*/}" in *:*) repo="${img%:*}";; *) repo="$img";; esac; docker rmi "$repo:sp-$n" >/dev/null 2>&1 || true; done < "$1/.sp-images"; }
`
}

// composeHelpers is shared by the build and deploy steps (each runs in its
// own sh -c).
const composeHelpers = `sp_repo() { case "${1##*/}" in *:*) echo "${1%:*}";; *) echo "$1";; esac; }
dc() { docker compose -p "$SP_APP" $SP_CF "$@"; }
`

// composeBuild runs the user's build, builds the Compose images, pulls the
// others and tags them all for this release.
func composeBuild(user string) string {
	out := "set -e\n" + composeHelpers
	if strings.TrimSpace(user) != "" {
		out += user + "\n"
	}
	return out + `echo "==> docker compose build"
dc build
dc pull --ignore-buildable --ignore-pull-failures >/dev/null 2>&1 || dc pull --ignore-pull-failures >/dev/null 2>&1 || true
dc config --images > .sp-images
while read -r img; do case "$img" in ""|*@*) continue;; esac; docker image inspect "$img" >/dev/null 2>&1 && docker tag "$img" "$(sp_repo "$img"):sp-$SP_RELEASE"; done < .sp-images
echo "tagged images for release $SP_RELEASE"
`
}

// composeDeploy puts this release's tagged images back under their names
// and starts the project without building; when a tag is missing (images
// cleaned up by hand) it builds instead. The user's deploy runs after.
func composeDeploy(user string) string {
	out := "set -e\n" + composeHelpers + `R=$(basename "$(pwd -P)"); missing=0
if [ -f .sp-images ]; then
  while read -r img; do case "$img" in ""|*@*) continue;; esac
    if docker image inspect "$(sp_repo "$img"):sp-$R" >/dev/null 2>&1; then docker tag "$(sp_repo "$img"):sp-$R" "$img"; else missing=1; fi
  done < .sp-images
else
  missing=1
fi
echo "==> docker compose up ($R)"
if [ "$missing" = 1 ]; then dc up -d --build --remove-orphans; else dc up -d --no-build --remove-orphans; fi
`
	if strings.TrimSpace(user) != "" {
		out += user + "\n"
	}
	return out
}

func lineMarker(output, name string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			return strings.TrimSpace(line[len(name):]), true
		}
	}
	return "", false
}

// readResult fills a run from the script output.
func readResult(run *Run, output string) {
	run.Log = output
	if len(run.Log) > maxLog {
		run.Log = "…" + run.Log[len(run.Log)-maxLog:]
	}
	if needs, ok := lineMarker(output, "__NEEDS__"); ok {
		run.Needs = needs
	}
	if commit, ok := lineMarker(output, "__COMMIT__"); ok {
		hash, message, _ := strings.Cut(commit, " ")
		run.Commit, run.Message = hash, message
	}
	if release, ok := lineMarker(output, "__RELEASE__"); ok {
		run.Status, run.Release = "success", release
		return
	}
	{
		if rolled, ok := lineMarker(output, "__ROLLEDBACK__"); ok {
			to, release, _ := strings.Cut(rolled, " ")
			run.Status, run.RolledTo, run.Release, run.Error = "rolled_back", to, release, "部署或健康检查失败，已回滚"
			return
		}
		run.Status = "failed"
		if reason, ok := lineMarker(output, "__FAILED__"); ok {
			run.Error = reason
		} else if run.Error == "" {
			run.Error = "部署没有完成"
		}
	}
}

// Start begins a run in the background and returns it. The host work runs
// as actor; a webhook run (empty actor) runs as the app's owner.
func (s *Service) Start(ctx context.Context, appID, trigger string, actor hosts.User, user, release string) (Run, error) {
	app, err := s.Get(ctx, appID)
	if err != nil {
		return Run{}, err
	}
	if release != "" && !releaseRule.MatchString(release) {
		return Run{}, invalid("版本号无效")
	}
	vars, version, err := s.CurrentEnv(app)
	if err != nil {
		return Run{}, err
	}
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[appID] {
		s.mu.Unlock()
		return Run{}, ErrBusy
	}
	s.running[appID] = true
	s.mu.Unlock()
	run := Run{ID: newID(), AppID: app.ID, HostID: app.HostID, Trigger: trigger, User: user, Status: "running", Started: time.Now().Unix(), EnvVersion: version}
	if release != "" {
		run.Release = release
	}
	s.putRun(ctx, run)
	go func() {
		background := context.WithoutCancel(ctx)
		defer func() {
			s.mu.Lock()
			delete(s.running, appID)
			s.mu.Unlock()
		}()
		runCtx, cancel := context.WithTimeout(background, 10*time.Minute)
		defer cancel()
		owner := actor
		if owner.ID == "" {
			owner = hosts.User{ID: app.Owner, Role: hosts.RoleMember}
			if s.ResolveOwner != nil {
				if resolved, err := s.ResolveOwner(runCtx, app.Owner); err == nil {
					owner = resolved
				}
			}
		}
		resolved, secrets, resolveErr := s.resolveSecrets(runCtx, vars)
		if resolveErr != nil {
			run.Status, run.Error = "failed", clip(resolveErr.Error(), 300)
			run.Log = run.Error
		} else {
			envB64 := base64.StdEncoding.EncodeToString([]byte(envFile(resolved)))
			output, _, runErr := s.Run(runCtx, owner, app.HostID, deployScript(app, envB64, release), 10*time.Minute)
			readResult(&run, redact(output, envB64, resolved, secrets...))
			if runErr != nil && run.Status != "success" {
				run.Status, run.Error = "failed", clip(runErr.Error(), 300)
			}
		}
		if release != "" && run.Status == "success" {
			run.Release = release
		}
		run.Finished = time.Now().Unix()
		s.putRun(background, run)
		if s.Finished != nil {
			s.Finished(background, app, run)
		}
	}()
	return run, nil
}

// Release is one release directory on the host.
type Release struct {
	Name    string `json:"name"`
	Current bool   `json:"current"`
	Commit  string `json:"commit,omitempty"`
}

// Releases lists the release directories on the host, newest first.
func (s *Service) Releases(ctx context.Context, user hosts.User, appID string) ([]Release, error) {
	app, err := s.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	script := `D=` + shellQuote(app.Dir) + `; C=$(basename "$(readlink "$D/current" 2>/dev/null)" 2>/dev/null)
for d in $(ls -1 "$D/releases" 2>/dev/null | sort -r); do
  h=$(cd "$D/releases/$d" 2>/dev/null && git rev-parse --short HEAD 2>/dev/null)
  [ "$d" = "$C" ] && echo "__REL__ $d * $h" || echo "__REL__ $d - $h"
done
echo "__DONE__"`
	output, _, err := s.Run(ctx, user, app.HostID, script, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return parseReleases(output), nil
}

func parseReleases(output string) []Release {
	out := []Release{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 3 || fields[0] != "__REL__" || !releaseRule.MatchString(fields[1]) {
			continue
		}
		release := Release{Name: fields[1], Current: fields[2] == "*"}
		if len(fields) > 3 {
			release.Commit = fields[3]
		}
		out = append(out, release)
	}
	return out
}

// ---- webhooks ----

// Webhook checks a push notification and starts a run when it is for the
// app's branch. It returns false (no run) for other branches.
func (s *Service) Webhook(ctx context.Context, appID string, header func(string) string, query func(string) string, body []byte) (Run, bool, error) {
	app, err := s.Get(ctx, appID)
	if err != nil {
		return Run{}, false, err
	}
	secret, err := s.open(app.SealedSecret)
	if err != nil || secret == "" {
		return Run{}, false, ErrDenied
	}
	if !verify(secret, header, query, body) {
		return Run{}, false, ErrDenied
	}
	for _, name := range []string{"X-GitHub-Event", "X-Gitea-Event", "X-Gogs-Event", "X-Gitlab-Event", "X-Gitee-Event"} {
		event := strings.ToLower(header(name))
		if event == "pull_request" || event == "merge request hook" {
			return s.previewWebhook(ctx, app, body)
		}
		if event != "" && event != "push" && event != "push hook" {
			return Run{}, false, nil
		}
	}
	var push struct {
		Ref string `json:"ref"`
	}
	if json.Unmarshal(body, &push) == nil && push.Ref != "" && push.Ref != "refs/heads/"+app.Branch {
		return Run{}, false, nil
	}
	run, err := s.Start(ctx, appID, "webhook", hosts.User{}, "webhook", "")
	return run, err == nil, err
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// verify accepts a GitHub or Gitea signature (HMAC-SHA256 of the body) or a
// GitLab or Gitee token header. A token in the query is refused: URLs are
// written to proxy and access logs, so the secret would leak there.
func verify(secret string, header func(string) string, _ func(string) string, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sum := hex.EncodeToString(mac.Sum(nil))
	if signature := header("X-Hub-Signature-256"); signature != "" {
		return equal(signature, "sha256="+sum)
	}
	if signature := header("X-Gitea-Signature"); signature != "" {
		return equal(signature, sum)
	}
	if stamp, token := header("X-Gitee-Timestamp"), header("X-Gitee-Token"); stamp != "" && token != "" {
		// Gitee signing mode: base64(HMAC-SHA256(timestamp + "\n" + secret)).
		// Reject stale timestamps (>5 minutes skew) to prevent replay attacks.
		ms, err := strconv.ParseInt(stamp, 10, 64)
		if err == nil {
			diff := time.Since(time.UnixMilli(ms))
			if diff < -5*time.Minute || diff > 5*time.Minute {
				return false
			}
			signer := hmac.New(sha256.New, []byte(secret))
			signer.Write([]byte(stamp + "\n" + secret))
			if equal(token, base64.StdEncoding.EncodeToString(signer.Sum(nil))) {
				return true
			}
		}
	}
	for _, name := range []string{"X-Gitlab-Token", "X-Gitee-Token", "X-Deploy-Token"} {
		if token := header(name); token != "" {
			return equal(token, secret)
		}
	}
	return false
}

// VerifySignature is the push-notification check other modules reuse (the
// K8s build webhook): a GitHub or Gitea HMAC signature, a Gitee signature
// or token, or a GitLab token header.
func VerifySignature(secret string, header func(string) string, body []byte) bool {
	return secret != "" && verify(secret, header, nil, body)
}
