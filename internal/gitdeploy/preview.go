package gitdeploy

// Pull-request previews (plan P-22). When an app has previews turned on, a
// pull request from the same repository into the app's branch gets its own
// copy of the code under Dir/previews/pr-N, started by the preview deploy
// command on a port of its own. A new push to the pull request deploys it
// again; closing or merging the pull request stops it and removes the copy.
// Pull requests from forks are ignored: their code would run as root on the
// host with the app's variables.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const (
	previewsPrefix  = "gitdeploy.previews."
	maxPreviews     = 10
	defaultPortBase = 20000
)

// Preview is one pull request's running copy.
type Preview struct {
	PR       int    `json:"pr"`
	Title    string `json:"title,omitempty"`
	Branch   string `json:"branch"`
	Port     int    `json:"port"`
	URL      string `json:"url,omitempty"`
	Status   string `json:"status"` // deploying | ready | failed | removing
	Trigger  string `json:"trigger"`
	User     string `json:"user"`
	Commit   string `json:"commit,omitempty"`
	Message  string `json:"message,omitempty"`
	Error    string `json:"error,omitempty"`
	Log      string `json:"log,omitempty"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished,omitempty"`
}

// normalizePreview checks the preview settings when previews are on.
func normalizePreview(app *App) error {
	app.PreviewDeploy, app.PreviewStop, app.PreviewURL = strings.TrimSpace(app.PreviewDeploy), strings.TrimSpace(app.PreviewStop), strings.TrimSpace(app.PreviewURL)
	if app.PreviewPort == 0 {
		app.PreviewPort = defaultPortBase
	}
	if !app.Previews {
		return nil
	}
	switch {
	case app.PreviewDeploy == "":
		return invalid("开启 PR 预览需要填写预览启动命令")
	case strings.ContainsAny(app.PreviewDeploy+app.PreviewStop, "\x00") || len(app.PreviewDeploy) > 2000 || len(app.PreviewStop) > 2000:
		return invalid("预览命令太长")
	case app.PreviewPort < 1024 || app.PreviewPort > 65535-maxPreviews:
		return invalid("预览起始端口需在 1024 到 65000 之间")
	case app.PreviewURL != "" && (!healthRule.MatchString(app.PreviewURL) || len(app.PreviewURL) > 300):
		return invalid("预览地址需为 http(s) 网址，可用 {port} 和 {pr}")
	}
	return nil
}

func previewURL(app App, pr, port int) string {
	if app.PreviewURL == "" {
		return ""
	}
	return strings.NewReplacer("{port}", strconv.Itoa(port), "{pr}", strconv.Itoa(pr)).Replace(app.PreviewURL)
}

func previewKey(appID string, pr int) string { return appID + "#pr" + strconv.Itoa(pr) }

func (s *Service) loadPreviews(ctx context.Context, appID string) ([]Preview, error) {
	raw, ok, err := s.Store.Get(ctx, previewsPrefix+appID)
	if err != nil {
		return nil, err
	}
	previews := []Preview{}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &previews); err != nil {
			return nil, err
		}
	}
	return previews, nil
}

func (s *Service) savePreviews(ctx context.Context, appID string, previews []Preview) error {
	data, err := json.Marshal(previews)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{previewsPrefix + appID: string(data)})
}

// changePreview replaces (or, with nil, removes) one pull request's entry.
func (s *Service) changePreview(ctx context.Context, appID string, pr int, preview *Preview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previews, err := s.loadPreviews(ctx, appID)
	if err != nil {
		return
	}
	kept := previews[:0]
	for _, item := range previews {
		if item.PR != pr {
			kept = append(kept, item)
		}
	}
	if preview != nil {
		kept = append(kept, *preview)
	}
	_ = s.savePreviews(ctx, appID, kept)
}

// Previews lists an app's previews by pull request number. One still marked
// as deploying or removing that this process is not working on was cut off
// by a restart.
func (s *Service) Previews(ctx context.Context, appID string) ([]Preview, error) {
	if _, err := s.Get(ctx, appID); err != nil {
		return nil, err
	}
	previews, err := s.loadPreviews(ctx, appID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	for index := range previews {
		busy := previews[index].Status == "deploying" || previews[index].Status == "removing"
		if busy && !s.running[previewKey(appID, previews[index].PR)] {
			previews[index].Status, previews[index].Error = "failed", "面板在预览部署过程中重启，结果未知"
		}
	}
	s.mu.Unlock()
	sort.SliceStable(previews, func(i, j int) bool { return previews[i].PR > previews[j].PR })
	return previews, nil
}

// owner is who a run works as: the person who started it, or for a webhook
// the app's owner with their current role.
func (s *Service) owner(ctx context.Context, app App, actor hosts.User) hosts.User {
	if actor.ID != "" {
		return actor
	}
	owner := hosts.User{ID: app.Owner, Role: hosts.RoleMember}
	if s.ResolveOwner != nil {
		if resolved, err := s.ResolveOwner(ctx, app.Owner); err == nil {
			owner = resolved
		}
	}
	return owner
}

func (s *Service) claim(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[key] {
		return false
	}
	s.running[key] = true
	return true
}

func (s *Service) release(key string) {
	s.mu.Lock()
	delete(s.running, key)
	s.mu.Unlock()
}

// StartPreview deploys one pull request's branch in the background.
func (s *Service) StartPreview(ctx context.Context, appID string, pr int, branch, title, trigger string, actor hosts.User, user string) (Preview, error) {
	app, err := s.Get(ctx, appID)
	if err != nil {
		return Preview{}, err
	}
	branch = strings.TrimSpace(branch)
	switch {
	case !app.Previews:
		return Preview{}, invalid("这个应用没有开启 PR 预览")
	case pr <= 0 || pr > 99999999:
		return Preview{}, invalid("PR 编号无效")
	case !branchRule.MatchString(branch) || strings.Contains(branch, "..") || strings.HasPrefix(branch, "-"):
		return Preview{}, invalid("分支名无效")
	}
	vars, _, err := s.CurrentEnv(app)
	if err != nil {
		return Preview{}, err
	}
	key := previewKey(app.ID, pr)
	if !s.claim(key) {
		return Preview{}, ErrBusy
	}
	s.mu.Lock()
	previews, err := s.loadPreviews(ctx, app.ID)
	port := 0
	if err == nil {
		port = freePort(app, previews, pr)
	}
	s.mu.Unlock()
	if err != nil {
		s.release(key)
		return Preview{}, err
	}
	if port == 0 {
		s.release(key)
		return Preview{}, invalid("预览环境最多 %d 个，先关闭一些 PR 或删除预览", maxPreviews)
	}
	preview := Preview{PR: pr, Title: clip(strings.TrimSpace(title), 200), Branch: branch, Port: port, URL: previewURL(app, pr, port), Status: "deploying", Trigger: trigger, User: user, Started: time.Now().Unix()}
	s.changePreview(ctx, app.ID, pr, &preview)
	go func() {
		background := context.WithoutCancel(ctx)
		defer s.release(key)
		runCtx, cancel := context.WithTimeout(background, 10*time.Minute)
		defer cancel()
		resolved, secrets, resolveErr := s.resolveSecrets(runCtx, vars)
		if resolveErr != nil {
			preview.Status, preview.Error, preview.Log = "failed", clip(resolveErr.Error(), 300), clip(resolveErr.Error(), 300)
			preview.Finished = time.Now().Unix()
			s.changePreview(background, app.ID, pr, &preview)
			if s.PreviewFinished != nil {
				s.PreviewFinished(background, app, preview)
			}
			return
		}
		env := envFile(append(append([]EnvVar{}, resolved...),
			EnvVar{Key: "PORT", Value: strconv.Itoa(port)},
			EnvVar{Key: "PREVIEW", Value: "1"},
			EnvVar{Key: "PREVIEW_PR", Value: strconv.Itoa(pr)},
			EnvVar{Key: "PREVIEW_BRANCH", Value: branch},
		))
		envB64 := base64.StdEncoding.EncodeToString([]byte(env))
		output, _, runErr := s.Run(runCtx, s.owner(runCtx, app, actor), app.HostID, previewScript(app, pr, branch, envB64), 10*time.Minute)
		readPreview(&preview, redact(output, envB64, resolved, secrets...))
		if runErr != nil && preview.Status != "ready" {
			preview.Status, preview.Error = "failed", clip(runErr.Error(), 300)
		}
		preview.Finished = time.Now().Unix()
		s.changePreview(background, app.ID, pr, &preview)
		if s.PreviewFinished != nil {
			s.PreviewFinished(background, app, preview)
		}
	}()
	return preview, nil
}

// freePort keeps a pull request's port, or takes the lowest free one.
func freePort(app App, previews []Preview, pr int) int {
	used := map[int]bool{}
	for _, item := range previews {
		if item.PR == pr && item.Port >= app.PreviewPort && item.Port < app.PreviewPort+maxPreviews {
			return item.Port
		}
		used[item.Port] = true
	}
	for port := app.PreviewPort; port < app.PreviewPort+maxPreviews; port++ {
		if !used[port] {
			return port
		}
	}
	return 0
}

// RemovePreview stops one pull request's copy and deletes it from the host.
func (s *Service) RemovePreview(ctx context.Context, appID string, pr int, trigger string, actor hosts.User, user string) (Preview, error) {
	app, err := s.Get(ctx, appID)
	if err != nil {
		return Preview{}, err
	}
	previews, err := s.loadPreviews(ctx, app.ID)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{PR: pr}
	found := false
	for _, item := range previews {
		if item.PR == pr {
			preview, found = item, true
		}
	}
	if !found {
		return Preview{}, ErrNotFound
	}
	key := previewKey(app.ID, pr)
	if !s.claim(key) {
		return Preview{}, ErrBusy
	}
	preview.Status, preview.Error, preview.Trigger, preview.User, preview.Started, preview.Finished = "removing", "", trigger, user, time.Now().Unix(), 0
	s.changePreview(ctx, app.ID, pr, &preview)
	go func() {
		background := context.WithoutCancel(ctx)
		defer s.release(key)
		runCtx, cancel := context.WithTimeout(background, 5*time.Minute)
		defer cancel()
		output, _, runErr := s.Run(runCtx, s.owner(runCtx, app, actor), app.HostID, removeScript(app, pr), 5*time.Minute)
		if _, ok := lineMarker(output, "__REMOVED__"); ok && runErr == nil {
			s.changePreview(background, app.ID, pr, nil)
			preview.Status = "removed"
		} else {
			preview.Status, preview.Error = "failed", "删除预览没有完成"
			if reason, ok := lineMarker(output, "__FAILED__"); ok {
				preview.Error = reason
			} else if runErr != nil {
				preview.Error = clip(runErr.Error(), 300)
			}
			preview.Log = clip(output, maxLog)
			preview.Finished = time.Now().Unix()
			s.changePreview(background, app.ID, pr, &preview)
		}
		if s.PreviewFinished != nil {
			s.PreviewFinished(background, app, preview)
		}
	}()
	return preview, nil
}

func readPreview(preview *Preview, output string) {
	preview.Log = output
	if len(preview.Log) > maxLog {
		preview.Log = "…" + preview.Log[len(preview.Log)-maxLog:]
	}
	if commit, ok := lineMarker(output, "__COMMIT__"); ok {
		preview.Commit, preview.Message, _ = strings.Cut(commit, " ")
	}
	if _, ok := lineMarker(output, "__PREVIEW__"); ok {
		preview.Status, preview.Error = "ready", ""
		return
	}
	preview.Status = "failed"
	if reason, ok := lineMarker(output, "__FAILED__"); ok {
		preview.Error = reason
	} else {
		preview.Error = "预览部署没有完成"
	}
}

func previewDir(app App, pr int) string {
	return app.Dir + "/previews/pr-" + strconv.Itoa(pr)
}

// previewScript clones the branch next to the old copy, builds it, stops the
// old copy, swaps the directories and starts the new one. Like the release
// script it always exits 0 and reports through marker lines.
func previewScript(app App, pr int, branch, envB64 string) string {
	return `set -u
P=` + shellQuote(previewDir(app, pr)) + `; T="$P.new"; REPO=` + shellQuote(app.Repo) + `; BRANCH=` + shellQuote(branch) + `
BUILD=` + shellQuote(app.Build) + `; DEPLOY=` + shellQuote(app.PreviewDeploy) + `; STOP=` + shellQuote(app.PreviewStop) + `
ENVB64=` + shellQuote(envB64) + `
command -v git >/dev/null 2>&1 || { echo "__FAILED__ 主机没有安装 git"; exit 0; }
mkdir -p "$(dirname "$P")" || { echo "__FAILED__ 无法创建预览目录"; exit 0; }
rm -rf -- "$T"
echo "==> git clone $REPO ($BRANCH)"
GIT_TERMINAL_PROMPT=0 git clone --depth 1 --branch "$BRANCH" "$REPO" "$T" 2>&1 || { rm -rf -- "$T"; echo "__FAILED__ 拉取 PR 分支失败"; exit 0; }
echo "__COMMIT__ $(cd "$T" && git rev-parse --short HEAD) $(cd "$T" && git log -1 --pretty=%s | tr -d '\r' | head -c 200)"
printf '%s' "$ENVB64" | base64 -d > "$T/.env"; chmod 600 "$T/.env"
if [ -n "$BUILD" ]; then
  echo "==> build"
  ( cd "$T" && set -a && . ./.env && set +a && sh -c "$BUILD" ) 2>&1 || { rm -rf -- "$T"; echo "__FAILED__ 预览构建失败"; exit 0; }
fi
if [ -d "$P" ] && [ -n "$STOP" ]; then
  echo "==> stop the old preview"
  ( cd "$P" && set -a && . ./.env && set +a && sh -c "$STOP" ) 2>&1 || echo "(the stop command failed; going on)"
fi
rm -rf -- "$P" && mv "$T" "$P" || { echo "__FAILED__ 无法替换预览目录"; exit 0; }
echo "==> start the preview"
( cd "$P" && set -a && . ./.env && set +a && sh -c "$DEPLOY" ) 2>&1 || { echo "__FAILED__ 预览启动命令失败"; exit 0; }
echo "__PREVIEW__ ok"
exit 0`
}

// removeScript stops a preview and deletes its directory.
func removeScript(app App, pr int) string {
	return `set -u
P=` + shellQuote(previewDir(app, pr)) + `; STOP=` + shellQuote(app.PreviewStop) + `
rm -rf -- "$P.new"
[ -d "$P" ] || { echo "__REMOVED__"; exit 0; }
if [ -n "$STOP" ]; then
  echo "==> stop the preview"
  ( cd "$P" && set -a && { [ ! -f ./.env ] || . ./.env; } && set +a && sh -c "$STOP" ) 2>&1 || echo "(the stop command failed; removing anyway)"
fi
rm -rf -- "$P" && echo "__REMOVED__" || echo "__FAILED__ 无法删除预览目录"
exit 0`
}

// pullRequest is what a pull request or merge request webhook says.
type pullRequest struct {
	Number   int
	Title    string
	Branch   string
	Base     string
	SameRepo bool
	Open     bool // opened, reopened or pushed to
	Closed   bool // closed or merged
}

func parsePullRequest(body []byte) (pullRequest, bool) {
	var hook struct {
		Action      string `json:"action"`
		Number      int    `json:"number"`
		PullRequest *struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Head   struct {
				Ref  string `json:"ref"`
				Repo *struct {
					FullName string `json:"full_name"`
				} `json:"repo"`
			} `json:"head"`
			Base struct {
				Ref  string `json:"ref"`
				Repo *struct {
					FullName string `json:"full_name"`
				} `json:"repo"`
			} `json:"base"`
		} `json:"pull_request"`
		Attributes *struct {
			IID             int    `json:"iid"`
			Action          string `json:"action"`
			Title           string `json:"title"`
			SourceBranch    string `json:"source_branch"`
			TargetBranch    string `json:"target_branch"`
			SourceProjectID int64  `json:"source_project_id"`
			TargetProjectID int64  `json:"target_project_id"`
		} `json:"object_attributes"`
	}
	if json.Unmarshal(body, &hook) != nil {
		return pullRequest{}, false
	}
	out := pullRequest{}
	action := strings.ToLower(hook.Action)
	switch {
	case hook.Attributes != nil: // GitLab
		attrs := hook.Attributes
		out = pullRequest{Number: attrs.IID, Title: attrs.Title, Branch: attrs.SourceBranch, Base: attrs.TargetBranch,
			SameRepo: attrs.SourceProjectID != 0 && attrs.SourceProjectID == attrs.TargetProjectID}
		action = strings.ToLower(attrs.Action)
	case hook.PullRequest != nil: // GitHub, Gitea, Gogs, Gitee
		request := hook.PullRequest
		out = pullRequest{Number: request.Number, Title: request.Title, Branch: request.Head.Ref, Base: request.Base.Ref}
		if out.Number == 0 {
			out.Number = hook.Number
		}
		out.SameRepo = request.Head.Repo != nil && request.Base.Repo != nil && request.Head.Repo.FullName != "" &&
			strings.EqualFold(request.Head.Repo.FullName, request.Base.Repo.FullName)
	default:
		return pullRequest{}, false
	}
	switch action {
	case "opened", "open", "reopened", "reopen", "synchronize", "synchronized", "update":
		out.Open = true
	case "closed", "close", "merged", "merge":
		out.Closed = true
	}
	return out, out.Number > 0
}

// previewWebhook starts or removes a preview for a verified pull request
// event. It returns false for events it leaves alone.
func (s *Service) previewWebhook(ctx context.Context, app App, body []byte) (Run, bool, error) {
	request, ok := parsePullRequest(body)
	if !ok || !app.Previews || !request.SameRepo || request.Base != app.Branch {
		return Run{}, false, nil
	}
	switch {
	case request.Closed:
		preview, err := s.RemovePreview(ctx, app.ID, request.Number, "webhook", hosts.User{}, "webhook")
		if errors.Is(err, ErrNotFound) {
			return Run{}, false, nil
		}
		return Run{ID: "pr-" + strconv.Itoa(request.Number), AppID: app.ID, HostID: app.HostID, Trigger: "preview", Status: preview.Status}, err == nil, err
	case request.Open:
		preview, err := s.StartPreview(ctx, app.ID, request.Number, request.Branch, request.Title, "webhook", hosts.User{}, "webhook")
		return Run{ID: "pr-" + strconv.Itoa(request.Number), AppID: app.ID, HostID: app.HostID, Trigger: "preview", Status: preview.Status}, err == nil, err
	}
	return Run{}, false, nil
}
