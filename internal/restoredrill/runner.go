// Package restoredrill restores a backup into a throwaway virtual machine
// and checks that it comes back (design V): the database has its tables
// and rows, the directory its files, the site answers. The machine comes
// from a sandbox (the server's KVM lab or a desktop client's lab), is cut
// off from the network before anything restored starts, and is removed
// afterwards whatever happened.
package restoredrill

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const (
	// DefaultMaxBytes is the largest backup a drill restores.
	DefaultMaxBytes = int64(20) << 30
	// DefaultTimeout bounds one drill, cleanup aside.
	DefaultTimeout = 60 * time.Minute
	// MonthlyEvery is how often each policy is drilled automatically.
	MonthlyEvery   = 30 * 24 * time.Hour
	cleanupTimeout = 10 * time.Minute
	countedLimit   = 20
)

// Skip reasons (Drill.Skip).
const (
	SkipNoSandbox   = "no_sandbox"
	SkipCapacity    = "capacity"
	SkipTooLarge    = "too_large"
	SkipBattery     = "battery"
	SkipNoTemplate  = "no_template"
	SkipNotLocal    = "not_local"
	SkipUnsupported = "unsupported"
	SkipNoBackup    = "no_backup"
	SkipBusy        = "busy"
)

var (
	ErrBusy      = errors.New("a restore drill is already running")
	ErrForbidden = errors.New("restore drills are for administrators")
	ErrNotFound  = errors.New("no such drill")
	ErrFinished  = errors.New("the drill has already finished")
)

// Need is what a drill asks of a sandbox.
type Need struct {
	Family   string // debian | rhel | ...
	MemoryMB int64
	DiskGB   int64
	Bytes    int64 // the backup's size
}

// SandboxInfo describes a sandbox.
type SandboxInfo struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // server | client
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
	// Reason says why it is not ready (a skip reason) and Detail adds what.
	Reason   string   `json:"reason,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Families []string `json:"families"`
}

// Sandbox makes and removes throwaway machines.
type Sandbox interface {
	Info(ctx context.Context) SandboxInfo
	// Fit says why the sandbox cannot take this drill now ("" when it can).
	Fit(ctx context.Context, need Need) (reason, detail string)
	// Create makes a machine and returns once the panel can run commands
	// on it as a host marked as a drill host.
	Create(ctx context.Context, actor hosts.User, drillID string, need Need) (backupcenter.DrillGuest, error)
	// Egress applies the sandbox's own outbound rule; false when it has
	// none (the in-machine rule is then the only one).
	Egress(ctx context.Context, actor hosts.User, guest backupcenter.DrillGuest, mode string, deny []string) (bool, error)
	// Delete removes the machine, its host record and its login key.
	Delete(ctx context.Context, actor hosts.User, guest backupcenter.DrillGuest) error
}

// Panel is what a drill does through the panel.
type Panel interface {
	// Shell runs a script as root on a host.
	Shell(ctx context.Context, actor hosts.User, hostID, script string, timeout time.Duration) (string, int, error)
	// Push copies a panel file onto a host and says where it put it.
	Push(ctx context.Context, actor hosts.User, hostID, local, name string) (string, error)
	// Family is the source host's distribution family ("" when unknown).
	Family(ctx context.Context, actor hosts.User, hostID string) string
	// Sites are the source host's websites.
	Sites(ctx context.Context, actor hosts.User, hostID string) []Site
	// Deny lists the addresses of the panel's hosts, which a drill machine
	// must not reach.
	Deny(ctx context.Context) []string
}

// Backups is what a drill needs from the backup center.
type Backups interface {
	Policy(ctx context.Context, actor hosts.User, id string) (backupcenter.Policy, error)
	Policies(ctx context.Context) ([]backupcenter.Policy, error)
	Latest(ctx context.Context, actor hosts.User, policyID string) (backupcenter.Artifact, bool, error)
	Manifest(ctx context.Context, item backupcenter.Artifact) (backupcenter.Manifest, error)
	Open(ctx context.Context, item backupcenter.Artifact) (string, func(), error)
	// Local reports whether the backup file is on the panel (not only offsite).
	Local(item backupcenter.Artifact) bool
	Save(ctx context.Context, drill backupcenter.Drill) error
	Get(ctx context.Context, id string) (backupcenter.Drill, error)
	List(ctx context.Context, policyID string, limit int) ([]backupcenter.Drill, error)
}

// Runner runs restore-to-VM drills, one at a time.
type Runner struct {
	Backups   Backups
	Panel     Panel
	Sandboxes func(ctx context.Context) []Sandbox
	// Forget removes the host record of a drill machine whose sandbox is
	// gone, so a retried cleanup still clears it from the panel.
	Forget func(ctx context.Context, actor hosts.User, hostID, name string) error
	// Changed tells the duty feed and task center a drill moved on.
	Changed func(drill backupcenter.Drill)
	// Audit records drill.start and drill.finish.
	Audit    func(ctx context.Context, actor hosts.User, action string, drill backupcenter.Drill)
	Now      func() time.Time
	MaxBytes int64
	Timeout  time.Duration

	mu      sync.Mutex
	active  map[string]context.CancelFunc
	actors  map[string]hosts.User
	running sync.WaitGroup
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) maxBytes() int64 {
	if r.MaxBytes > 0 {
		return r.MaxBytes
	}
	return DefaultMaxBytes
}

func (r *Runner) timeout() time.Duration {
	if r.Timeout > 0 {
		return r.Timeout
	}
	return DefaultTimeout
}

func (r *Runner) sandboxes(ctx context.Context) []Sandbox {
	if r.Sandboxes == nil {
		return nil
	}
	return r.Sandboxes(ctx)
}

// Available lists the sandboxes; the restore-to-VM option shows only when
// at least one is ready.
func (r *Runner) Available(ctx context.Context) []SandboxInfo {
	out := []SandboxInfo{}
	for _, sandbox := range r.sandboxes(ctx) {
		info := sandbox.Info(ctx)
		if info.Families == nil {
			info.Families = []string{}
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Ready && !out[j].Ready })
	return out
}

// Running is the drill in progress, if any.
func (r *Runner) Running() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.active {
		return id
	}
	return ""
}

func (r *Runner) changed(drill backupcenter.Drill) {
	if r.Changed != nil {
		r.Changed(drill)
	}
}

// save stores the drill. Its duration runs until the verdict: cleaning up
// afterwards, or again after a restart, does not stretch it.
func (r *Runner) save(ctx context.Context, drill *backupcenter.Drill) {
	if drill.Status == backupcenter.DrillRunning {
		drill.DurationMs = r.now().Sub(drill.At).Milliseconds()
	}
	_ = r.Backups.Save(context.WithoutCancel(ctx), *drill)
	r.changed(*drill)
}

// family normalizes what a host probe says.
func family(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch {
	case value == "":
		return ""
	case strings.Contains(value, "debian") || strings.Contains(value, "ubuntu"):
		return "debian"
	case strings.Contains(value, "rhel") || strings.Contains(value, "centos") || strings.Contains(value, "rocky") || strings.Contains(value, "alma") || strings.Contains(value, "fedora") || strings.Contains(value, "opencloudos"):
		return "rhel"
	}
	return value
}

// plan picks the backup, the need and the sandbox; a non-empty skip means
// the drill cannot run now.
func (r *Runner) plan(ctx context.Context, actor hosts.User, policy backupcenter.Policy) (item backupcenter.Artifact, need Need, chosen Sandbox, skip, detail string) {
	switch policy.Source.Kind {
	case backupcenter.SourceFiles, backupcenter.SourceDatabase:
	default:
		return item, need, nil, SkipUnsupported, string(policy.Source.Kind)
	}
	if policy.Source.Kind == backupcenter.SourceFiles && policy.Source.HostID == "" {
		return item, need, nil, SkipUnsupported, "panel"
	}
	latest, ok, err := r.Backups.Latest(ctx, actor, policy.ID)
	if err != nil || !ok {
		return item, need, nil, SkipNoBackup, ""
	}
	item = latest
	if item.Size > r.maxBytes() {
		return item, need, nil, SkipTooLarge, strconv.FormatInt(item.Size>>20, 10) + " MB"
	}
	if !r.Backups.Local(item) {
		return item, need, nil, SkipNotLocal, ""
	}
	need = Need{Family: family(r.Panel.Family(ctx, actor, policy.Source.HostID)), MemoryMB: 2048, Bytes: item.Size}
	if need.Family == "" {
		need.Family = "debian"
	}
	// Archives expand: room for three times the backup on top of the system.
	need.DiskGB = 20 + (item.Size*3)>>30
	sandboxes := r.sandboxes(ctx)
	if len(sandboxes) == 0 {
		return item, need, nil, SkipNoSandbox, ""
	}
	for _, sandbox := range sandboxes {
		info := sandbox.Info(ctx)
		if !info.Ready {
			skip, detail = nonEmpty(skip, info.Reason), nonEmpty(detail, info.Detail)
			continue
		}
		reason, why := sandbox.Fit(ctx, need)
		if reason == "" {
			return item, need, sandbox, "", ""
		}
		if skip == "" || skip == SkipNoSandbox {
			skip, detail = reason, why
		}
	}
	if skip == "" {
		skip = SkipNoSandbox
	}
	return item, need, nil, skip, detail
}

func nonEmpty(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// Start begins a drill of one policy. A drill that cannot run now is saved
// as skipped with its reason and returned without an error.
func (r *Runner) Start(ctx context.Context, actor hosts.User, policyID, trigger string) (backupcenter.Drill, error) {
	if actor.Role != "admin" {
		return backupcenter.Drill{}, ErrForbidden
	}
	policy, err := r.Backups.Policy(ctx, actor, policyID)
	if err != nil {
		return backupcenter.Drill{}, err
	}
	if trigger != "scheduled" {
		trigger = "manual"
	}
	r.mu.Lock()
	if r.active == nil {
		r.active, r.actors = map[string]context.CancelFunc{}, map[string]hosts.User{}
	}
	busy := len(r.active) > 0
	r.mu.Unlock()
	if busy {
		return backupcenter.Drill{}, ErrBusy
	}
	drill := backupcenter.Drill{PolicyID: policy.ID, Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillRunning, At: r.now(), Trigger: trigger, UserID: actor.ID, Steps: []backupcenter.DrillStep{}}
	drill.ID = "drill-" + strconv.FormatInt(r.now().UnixNano(), 36)
	item, need, sandbox, skip, detail := r.plan(ctx, actor, policy)
	drill.ArtifactID, drill.Artifact = item.ID, item.Name
	if skip != "" {
		drill.Status, drill.Skip, drill.SkipDetail = backupcenter.DrillSkipped, skip, detail
		r.save(ctx, &drill)
		return drill, nil
	}
	info := sandbox.Info(ctx)
	drill.Sandbox, drill.SandboxKind = info.Name, info.Kind
	r.mu.Lock()
	if len(r.active) > 0 {
		r.mu.Unlock()
		return backupcenter.Drill{}, ErrBusy
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout())
	r.active[drill.ID], r.actors[drill.ID] = cancel, actor
	r.running.Add(1)
	r.mu.Unlock()
	r.save(ctx, &drill)
	if r.Audit != nil {
		r.Audit(ctx, actor, "backup.drill.start", drill)
	}
	working := drill
	working.Steps = append([]backupcenter.DrillStep{}, drill.Steps...)
	go func() {
		defer r.running.Done()
		defer cancel()
		r.run(runCtx, actor, &working, policy, item, need, sandbox)
		r.mu.Lock()
		delete(r.active, working.ID)
		delete(r.actors, working.ID)
		r.mu.Unlock()
	}()
	return drill, nil
}

// Cancel stops a running drill; it still cleans up.
func (r *Runner) Cancel(ctx context.Context, actor hosts.User, id string) error {
	if actor.Role != "admin" {
		return ErrForbidden
	}
	r.mu.Lock()
	cancel, ok := r.active[id]
	r.mu.Unlock()
	if !ok {
		if _, err := r.Backups.Get(ctx, id); err != nil {
			return ErrNotFound
		}
		return ErrFinished
	}
	cancel()
	return nil
}

// Drain waits for running drills (tests and shutdown).
func (r *Runner) Drain() { r.running.Wait() }

// step runs one stage and records it; a failed stage stops the drill.
type stepper struct {
	runner *Runner
	ctx    context.Context
	drill  *backupcenter.Drill
}

func (s stepper) begin(key, name string) int {
	s.drill.Steps = append(s.drill.Steps, backupcenter.DrillStep{Key: key, Name: name, Pending: true})
	s.runner.save(s.ctx, s.drill)
	return len(s.drill.Steps) - 1
}

func (s stepper) end(index int, err error, detail string, params map[string]string) error {
	step := &s.drill.Steps[index]
	step.Pending, step.OK, step.Detail, step.Params = false, err == nil, detail, params
	if err != nil && detail == "" {
		step.Detail = failureText(err)
	}
	s.runner.save(s.ctx, s.drill)
	return err
}

// add records checks that were made all at once.
func (s stepper) add(steps ...backupcenter.DrillStep) bool {
	ok := true
	for _, step := range steps {
		s.drill.Steps = append(s.drill.Steps, step)
		ok = ok && step.OK
	}
	s.runner.save(s.ctx, s.drill)
	return ok
}

var secretLike = regexp.MustCompile(`(?i)(password|passwd|secret|token)=\S+`)

func failureText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "超过 60 分钟上限"
	case errors.Is(err, context.Canceled):
		return "已取消"
	}
	text := secretLike.ReplaceAllString(err.Error(), "$1=…")
	if len(text) > 400 {
		text = text[:400] + "…"
	}
	return text
}

func tail(output string) string {
	output = strings.TrimSpace(output)
	if len(output) > 300 {
		output = "…" + output[len(output)-300:]
	}
	return output
}

func (r *Runner) shell(ctx context.Context, actor hosts.User, hostID, script string, timeout time.Duration) (string, error) {
	output, code, err := r.Panel.Shell(ctx, actor, hostID, script, timeout)
	if err != nil {
		return output, err
	}
	if code != 0 {
		return output, fmt.Errorf("exit %d: %s", code, tail(output))
	}
	return output, nil
}

// run is one drill from start to cleanup.
func (r *Runner) run(ctx context.Context, actor hosts.User, drill *backupcenter.Drill, policy backupcenter.Policy, item backupcenter.Artifact, need Need, sandbox Sandbox) {
	s := stepper{runner: r, ctx: ctx, drill: drill}
	var guest backupcenter.DrillGuest
	defer func() {
		r.finish(ctx, actor, drill, sandbox, guest)
	}()
	source := policy.Source

	// The manifest is read before anything is made, from the panel's copy.
	manifest, manifestErr := r.Backups.Manifest(ctx, item)
	drill.Basic = manifestErr != nil

	index := s.begin("create", "创建演练虚拟机")
	created, err := sandbox.Create(ctx, actor, drill.ID, need)
	if created.Ref != "" {
		guest = created
		drill.Guest = &guest
	}
	if s.end(index, err, guest.Name, map[string]string{"name": guest.Name}) != nil {
		return
	}

	deny := r.Panel.Deny(ctx)
	index = s.begin("isolate", "隔离网络：只能访问软件源")
	hostRule, err := sandbox.Egress(ctx, actor, guest, "internet", deny)
	if err == nil {
		_, err = r.shell(ctx, actor, guest.HostID, lockScript("internet", deny), 2*time.Minute)
	}
	if s.end(index, err, "", nil) != nil {
		return
	}

	software := Software{}
	sites := []Site{}
	if source.Kind == backupcenter.SourceDatabase {
		software.Engine = strings.ToLower(source.Engine)
		if software.Engine == "" {
			software.Engine = "mysql"
		}
	} else {
		for _, site := range r.Panel.Sites(ctx, actor, source.HostID) {
			root := path.Clean(site.Root)
			if !siteDomain.MatchString(site.Domain) || !safeRoot(root) {
				continue
			}
			if root == path.Clean(source.Path) || strings.HasPrefix(root, path.Clean(source.Path)+"/") {
				sites = append(sites, Site{Domain: site.Domain, Root: root, PHP: site.PHP})
				software.Web = true
				software.PHP = software.PHP || site.PHP
			}
		}
	}
	index = s.begin("software", "安装需要的软件")
	_, err = r.shell(ctx, actor, guest.HostID, installScript(software), 20*time.Minute)
	if s.end(index, err, "", nil) != nil {
		return
	}

	index = s.begin("cutoff", "断开出站网络，停用定时任务和邮件")
	if hostRule {
		_, err = sandbox.Egress(ctx, actor, guest, "none", deny)
	}
	if err == nil {
		_, err = r.shell(ctx, actor, guest.HostID, lockScript("none", nil)+"\n"+quietScript(), 2*time.Minute)
	}
	if err == nil {
		var output string
		output, err = r.shell(ctx, actor, guest.HostID, probeScript(), 2*time.Minute)
		if err == nil && !strings.Contains(output, "PROBE no") {
			err = errors.New("出站网络没有断开：外部地址仍可连接")
		}
	}
	if s.end(index, err, "", nil) != nil {
		return
	}

	restoreStarted := r.now()
	index = s.begin("restore", "还原备份："+item.Name)
	local, cleanup, err := r.Backups.Open(ctx, item)
	if err == nil {
		name := "sp-" + drill.ID + ".tgz"
		if source.Kind == backupcenter.SourceDatabase {
			name = "sp-" + drill.ID + ".sql"
		}
		var remote string
		remote, err = r.Panel.Push(ctx, actor, guest.HostID, local, name)
		cleanup()
		if err == nil {
			if source.Kind == backupcenter.SourceDatabase {
				_, err = r.shell(ctx, actor, guest.HostID, restoreDatabaseScript(software.Engine, source.Database, remote), 30*time.Minute)
			} else {
				_, err = r.shell(ctx, actor, guest.HostID, restoreFilesScript(remote, source.Path), 30*time.Minute)
			}
		}
	}
	if s.end(index, err, item.Name, map[string]string{"backup": item.Name}) != nil {
		return
	}

	passed := false
	if source.Kind == backupcenter.SourceDatabase {
		passed = r.checkDatabase(ctx, actor, s, guest, software.Engine, source.Database, manifest, manifestErr == nil)
	} else {
		passed = r.checkFiles(ctx, actor, s, guest, source.Path, manifest, manifestErr == nil)
		if passed && len(sites) > 0 {
			passed = r.checkSites(ctx, actor, s, guest, sites, source.Path, manifest)
		}
	}
	if passed && ctx.Err() == nil {
		drill.RecoveryMs = r.now().Sub(restoreStarted).Milliseconds()
		drill.Status, drill.OK = backupcenter.DrillPassed, true
	}
}

func safeRoot(root string) bool {
	return strings.HasPrefix(root, "/") && !strings.ContainsAny(root, " \t\r\n;{}'\"\\$`")
}

func (r *Runner) checkDatabase(ctx context.Context, actor hosts.User, s stepper, guest backupcenter.DrillGuest, engine, database string, manifest backupcenter.Manifest, haveManifest bool) bool {
	listed, err := r.shell(ctx, actor, guest.HostID, listTablesScript(engine, database), 5*time.Minute)
	if err != nil {
		return s.add(backupcenter.DrillStep{Key: "dbConnect", Name: "数据库能连接", Detail: failureText(err)})
	}
	present := parseTables(listed)
	connected := backupcenter.DrillStep{Key: "dbConnect", Name: "数据库能连接", OK: true}
	if !haveManifest {
		basic := backupcenter.DrillStep{Key: "dbNotEmpty", Name: "数据库不是空的", OK: len(present) > 0, Detail: strconv.Itoa(len(present)) + " 张表", Params: map[string]string{"n": strconv.Itoa(len(present))}}
		return s.add(connected, basic)
	}
	counts := map[string]int64{}
	if names := countedTables(manifest.Tables, present, countedLimit); len(names) > 0 {
		output, err := r.shell(ctx, actor, guest.HostID, countScript(engine, database, names), 10*time.Minute)
		if err != nil {
			return s.add(connected, backupcenter.DrillStep{Key: "rowsCount", Name: "统计行数", Detail: failureText(err)})
		}
		counts = parseCounts(output)
	}
	// Tables present but not counted (beyond the limit or with unusual
	// names) are only checked for presence.
	steps := backupcenter.TableCheck(manifest.Tables, presentAsCounts(present, counts, manifest.Tables), countedLimit)
	return s.add(append([]backupcenter.DrillStep{connected}, steps...)...)
}

// presentAsCounts gives TableCheck the counted rows, and for tables found
// but not counted the recorded rows (so only their presence is judged).
func presentAsCounts(present map[string]bool, counts map[string]int64, want map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for name := range present {
		if value, ok := counts[name]; ok {
			out[name] = value
		} else if value, ok := want[name]; ok {
			out[name] = value
		} else {
			out[name] = 0
		}
	}
	return out
}

func (r *Runner) checkFiles(ctx context.Context, actor hosts.User, s stepper, guest backupcenter.DrillGuest, directory string, manifest backupcenter.Manifest, haveManifest bool) bool {
	samples := manifest.Samples
	if !haveManifest {
		samples = nil
	}
	output, err := r.shell(ctx, actor, guest.HostID, filesCheckScript(directory, samples), 10*time.Minute)
	if err != nil {
		return s.add(backupcenter.DrillStep{Key: "filesRead", Name: "读取还原的目录", Detail: failureText(err)})
	}
	count, hashes := parseFilesCheck(output)
	if !haveManifest {
		return s.add(backupcenter.DrillStep{Key: "filesNotEmpty", Name: "目录不是空的", OK: count > 0, Detail: strconv.FormatInt(count, 10) + " 个文件", Params: map[string]string{"n": strconv.FormatInt(count, 10)}})
	}
	return s.add(backupcenter.FileCheck(manifest, count, hashes)...)
}

func (r *Runner) checkSites(ctx context.Context, actor hosts.User, s stepper, guest backupcenter.DrillGuest, sites []Site, directory string, manifest backupcenter.Manifest) bool {
	index := s.begin("webStart", "启动 Web 服务")
	if s.end(index, func() error {
		_, err := r.shell(ctx, actor, guest.HostID, siteScript(sites), 5*time.Minute)
		return err
	}(), "", nil) != nil {
		return false
	}
	ok := true
	for _, site := range sites {
		output, err := r.shell(ctx, actor, guest.HostID, requestScript(site.Domain, "/"), 2*time.Minute)
		status := strings.TrimSpace(output)
		code, _ := strconv.Atoi(status)
		step := backupcenter.DrillStep{Key: "siteHome", Name: "站点首页可访问：" + site.Domain, Params: map[string]string{"domain": site.Domain, "status": status}}
		switch {
		case err != nil:
			step.Detail = failureText(err)
		case code > 0 && code < 500:
			step.OK, step.Detail = true, "HTTP "+status
		case code >= 500 && site.PHP:
			// The page may need a database this drill did not restore:
			// a static file from the backup must still be served.
			page := staticSample(site.Root, directory, manifest.Samples)
			if page == "" {
				step.Detail = "首页 HTTP " + status + "，备份里没有可单独请求的静态文件"
				step.Key = "siteHomeFailed"
				break
			}
			asset, assetErr := r.shell(ctx, actor, guest.HostID, requestScript(site.Domain, page), 2*time.Minute)
			if assetErr == nil && strings.TrimSpace(asset) == "200" {
				step.OK, step.Key = true, "siteStatic"
				step.Detail = "首页 HTTP " + status + "（数据库不在这次演练里），静态文件 " + page + " 返回 200"
				step.Params["page"] = page
			} else {
				step.Key, step.Detail = "siteHomeFailed", "首页 HTTP "+status+"，静态文件 "+page+" 也不可访问"
				step.Params["page"] = page
			}
		default:
			step.Key, step.Detail = "siteHomeFailed", "HTTP "+status
		}
		ok = s.add(step) && ok
	}
	return ok
}

// finish clears the sandbox (always, with its own time limit) and closes
// the report.
func (r *Runner) finish(ctx context.Context, actor hosts.User, drill *backupcenter.Drill, sandbox Sandbox, guest backupcenter.DrillGuest) {
	switch {
	case drill.Status == backupcenter.DrillPassed:
	case errors.Is(ctx.Err(), context.Canceled):
		drill.Status = backupcenter.DrillCancelled
	default:
		drill.Status, drill.OK = backupcenter.DrillFailed, false
	}
	drill.DurationMs = r.now().Sub(drill.At).Milliseconds()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		drill.Steps = append(withoutPending(drill.Steps), backupcenter.DrillStep{Key: "timeout", Name: "演练超时", Detail: "超过 60 分钟上限"})
	}
	for index := range drill.Steps {
		if drill.Steps[index].Pending {
			drill.Steps[index].Pending = false
			drill.Steps[index].Detail = nonEmpty(drill.Steps[index].Detail, failureText(ctx.Err()))
		}
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	r.cleanup(cleanupCtx, actor, drill, sandbox, guest)
	if r.Audit != nil {
		r.Audit(cleanupCtx, actor, "backup.drill.finish", *drill)
	}
}

func (r *Runner) cleanup(ctx context.Context, actor hosts.User, drill *backupcenter.Drill, sandbox Sandbox, guest backupcenter.DrillGuest) {
	if guest.Ref == "" {
		drill.Cleanup, drill.CleanupDetail, drill.Guest = "done", "", nil
		r.save(ctx, drill)
		return
	}
	err := sandbox.Delete(ctx, actor, guest)
	if err != nil {
		drill.Cleanup, drill.CleanupDetail = "failed", failureText(err)
	} else {
		drill.Cleanup, drill.CleanupDetail, drill.Guest = "done", "", nil
	}
	r.save(ctx, drill)
}

// Recover finishes drills a panel restart interrupted: they count as
// failed and their machines are removed.
func (r *Runner) Recover(ctx context.Context, actor func(userID string) hosts.User) {
	drills, err := r.Backups.List(ctx, "", 200)
	if err != nil {
		return
	}
	for _, drill := range drills {
		if drill.Mode != backupcenter.DrillModeVM {
			continue
		}
		interrupted := drill.Status == backupcenter.DrillRunning
		stranded := drill.Finished() && drill.Cleanup == "failed" && drill.Guest != nil
		if !interrupted && !stranded {
			continue
		}
		copied := drill
		if interrupted {
			copied.Status, copied.OK = backupcenter.DrillFailed, false
			copied.Steps = append(withoutPending(copied.Steps), backupcenter.DrillStep{Key: "restart", Name: "面板重启，演练中断"})
		}
		user := actor(copied.UserID)
		var sandbox Sandbox
		if copied.Guest != nil {
			for _, candidate := range r.sandboxes(ctx) {
				if candidate.Info(ctx).ID == copied.Guest.Sandbox {
					sandbox = candidate
				}
			}
		}
		if copied.Guest != nil && sandbox == nil {
			copied.Cleanup, copied.CleanupDetail = "failed", "沙箱不可用，虚拟机没有删除"
			r.save(ctx, &copied)
			continue
		}
		guest := backupcenter.DrillGuest{}
		if copied.Guest != nil {
			guest = *copied.Guest
		}
		r.cleanup(ctx, user, &copied, sandbox, guest)
	}
}

// RetryCleanup tries again to remove a drill's machine.
func (r *Runner) RetryCleanup(ctx context.Context, actor hosts.User, id string) (backupcenter.Drill, error) {
	if actor.Role != "admin" {
		return backupcenter.Drill{}, ErrForbidden
	}
	drill, err := r.Backups.Get(ctx, id)
	if err != nil {
		return backupcenter.Drill{}, ErrNotFound
	}
	if !drill.Finished() || drill.Guest == nil {
		return drill, nil
	}
	for _, sandbox := range r.sandboxes(ctx) {
		if sandbox.Info(ctx).ID == drill.Guest.Sandbox {
			r.cleanup(ctx, actor, &drill, sandbox, *drill.Guest)
			return drill, nil
		}
	}
	if r.Forget == nil {
		return drill, ErrNotFound
	}
	// The computer that held the machine is gone: the machine cannot be
	// reached any more, so only the panel's record of it is removed.
	if err := r.Forget(ctx, actor, drill.Guest.HostID, drill.Guest.Name); err != nil {
		drill.Cleanup, drill.CleanupDetail = "failed", failureText(err)
	} else {
		drill.Cleanup, drill.CleanupDetail, drill.Guest = "done", "演练所在的沙箱已不在，已删除它的主机记录", nil
	}
	r.save(ctx, &drill)
	return drill, nil
}

// SkipStreak counts a policy's latest drills in a row that were skipped.
func SkipStreak(drills []backupcenter.Drill) int {
	streak := 0
	for _, drill := range drills {
		if drill.Mode != backupcenter.DrillModeVM {
			continue
		}
		if drill.Status != backupcenter.DrillSkipped {
			break
		}
		streak++
	}
	return streak
}

// RunDue starts the next policy due for its monthly drill, one per call,
// only at night (panel time) and only when a sandbox exists. A policy that
// was skipped is tried again the next day.
func (r *Runner) RunDue(ctx context.Context, actor hosts.User) (backupcenter.Drill, bool) {
	now := r.now()
	if hour := now.Hour(); hour < 1 || hour >= 6 {
		return backupcenter.Drill{}, false
	}
	if len(r.sandboxes(ctx)) == 0 || r.Running() != "" {
		return backupcenter.Drill{}, false
	}
	policies, err := r.Backups.Policies(ctx)
	if err != nil {
		return backupcenter.Drill{}, false
	}
	sort.SliceStable(policies, func(i, j int) bool { return policies[i].ID < policies[j].ID })
	for _, policy := range policies {
		if !policy.Enabled || policy.Schedule == "manual" {
			continue
		}
		if policy.Source.Kind != backupcenter.SourceFiles && policy.Source.Kind != backupcenter.SourceDatabase {
			continue
		}
		drills, err := r.Backups.List(ctx, policy.ID, 20)
		if err != nil {
			continue
		}
		due := true
		for _, drill := range drills {
			if drill.Mode != backupcenter.DrillModeVM {
				continue
			}
			if drill.Status == backupcenter.DrillSkipped && now.Sub(drill.At) < 20*time.Hour {
				due = false
			}
			if drill.Status != backupcenter.DrillSkipped && now.Sub(drill.At) < MonthlyEvery {
				due = false
			}
		}
		if !due {
			continue
		}
		drill, err := r.Start(ctx, actor, policy.ID, "scheduled")
		if err != nil {
			return backupcenter.Drill{}, false
		}
		return drill, true
	}
	return backupcenter.Drill{}, false
}

// withoutPending drops the step that was still running when a drill was cut
// off, so the cut-off itself (timeout, restart) is the failure the report
// leads with.
func withoutPending(steps []backupcenter.DrillStep) []backupcenter.DrillStep {
	kept := make([]backupcenter.DrillStep, 0, len(steps))
	for _, step := range steps {
		if !step.Pending {
			kept = append(kept, step)
		}
	}
	return kept
}
