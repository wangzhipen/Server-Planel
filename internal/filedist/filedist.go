// Package filedist copies a file or a folder from one host to several hosts
// and keeps them in step on a schedule (plan C-14). Each run compares the
// SHA-256 of every file on the source with the copy on each target and copies
// only what is missing or different, through the Agent-to-Agent transfer, to a
// temporary name next to the file, then moves it into place. Files that are
// only on a target are left alone: a run never deletes anything.
package filedist

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxFiles and MaxBytes bound one source; a bigger folder is refused
	// rather than half copied.
	MaxFiles      = 500
	MaxBytes      = int64(2) << 30
	MaxTargets    = 50
	MinInterval   = 15
	MaxInterval   = 7 * 24 * 60
	settingKey    = "filedist.jobs"
	scriptTimeout = 3 * time.Minute
	copyTimeout   = 2 * time.Hour
	parallelHosts = 4
)

var (
	// ErrInvalid is a request the service refuses; its text says why.
	ErrInvalid = errors.New("invalid distribution")
	// ErrRunning is a second run of a job that is still running.
	ErrRunning = errors.New("this distribution is already running")
	ErrUnknown = errors.New("distribution not found")
)

// invalidError is a refused request whose text, in Chinese, says why; it
// matches ErrInvalid.
type invalidError string

func (e invalidError) Error() string        { return string(e) }
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error {
	return invalidError(fmt.Sprintf(format, args...))
}

// Job is one saved distribution.
type Job struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	UserID       string   `json:"userId"`
	SourceHostID string   `json:"sourceHostId"`
	SourcePath   string   `json:"sourcePath"`
	Targets      []string `json:"targets"`
	Destination  string   `json:"destination"`
	// IntervalMinutes runs it again on a schedule; 0 runs it only by hand.
	IntervalMinutes int       `json:"intervalMinutes"`
	Paused          bool      `json:"paused,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	LastRun         *Run      `json:"lastRun,omitempty"`
}

// Run is what one run did.
type Run struct {
	ID         string       `json:"id"`
	Trigger    string       `json:"trigger"` // manual | schedule
	Status     string       `json:"status"`  // running | done | partial | failed
	StartedAt  time.Time    `json:"startedAt"`
	FinishedAt *time.Time   `json:"finishedAt,omitempty"`
	Files      int          `json:"files"`
	Bytes      int64        `json:"bytes"`
	Error      string       `json:"error,omitempty"`
	Hosts      []HostResult `json:"hosts"`
}

// HostResult is one target's part of a run.
type HostResult struct {
	HostID    string `json:"hostId"`
	Status    string `json:"status"` // waiting | running | done | failed
	Copied    int    `json:"copied"`
	Unchanged int    `json:"unchanged"`
	Failed    int    `json:"failed"`
	Error     string `json:"error,omitempty"`
}

// Store keeps the jobs (the panel settings).
type Store interface {
	Get(ctx context.Context, key string) (string, bool, error)
	SetMany(ctx context.Context, values map[string]string) error
}

// Service runs distributions. Exec runs a script as root on a host; Copy moves
// one file between hosts and returns when it is there; Allowed says whether
// the job's owner may still use a host (a scheduled run checks it each time).
type Service struct {
	Store   Store
	Exec    func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)
	Copy    func(ctx context.Context, userID, sourceHost, sourcePath, targetHost, targetPath string, size int64, checksum string) error
	Allowed func(ctx context.Context, userID, hostID string) bool
	Record  func(userID, action, hostID, target string, err error)
	Now     func() time.Time

	mu      sync.Mutex
	running map[string]bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func newID(prefix string) string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	return prefix + hex.EncodeToString(raw)
}

func (s *Service) load(ctx context.Context) ([]Job, error) {
	if s.Store == nil {
		return nil, errors.New("distribution store unavailable")
	}
	raw, found, err := s.Store.Get(ctx, settingKey)
	if err != nil || !found || strings.TrimSpace(raw) == "" {
		return []Job{}, err
	}
	jobs := []Job{}
	if err := json.Unmarshal([]byte(raw), &jobs); err != nil {
		return nil, err
	}
	return jobs, nil
}

func (s *Service) save(ctx context.Context, jobs []Job) error {
	raw, err := json.Marshal(jobs)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{settingKey: string(raw)})
}

// update changes one job under the lock, read fresh from the store.
func (s *Service) update(ctx context.Context, id string, change func(*Job) error) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.load(ctx)
	if err != nil {
		return Job{}, err
	}
	for index := range jobs {
		if jobs[index].ID == id {
			if err := change(&jobs[index]); err != nil {
				return Job{}, err
			}
			return jobs[index], s.save(ctx, jobs)
		}
	}
	return Job{}, ErrUnknown
}

// List gives the jobs, with any run left "running" by a restart shown as stopped.
func (s *Service) List(ctx context.Context) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	for index := range jobs {
		if run := jobs[index].LastRun; run != nil && run.Status == "running" && !s.running[jobs[index].ID] {
			run.Status, run.Error = "failed", "面板重启，这次分发没有做完"
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].CreatedAt.Before(jobs[j].CreatedAt) })
	return jobs, nil
}

// cleanPath accepts an absolute Unix path without .. parts.
func cleanPath(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\n\r\x00") {
		return "", false
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(value)
	return cleaned, cleaned != "/"
}

// Save creates a job (empty id) or changes one.
func (s *Service) Save(ctx context.Context, userID string, input Job) (Job, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len([]rune(input.Name)) > 80 {
		return Job{}, invalid("名称要填，最多 80 个字")
	}
	source, ok := cleanPath(input.SourcePath)
	if !ok || input.SourceHostID == "" {
		return Job{}, invalid("来源要选主机并填完整路径")
	}
	destination, ok := cleanPath(input.Destination)
	if !ok {
		return Job{}, invalid("目标文件夹要填完整路径，不能是 /")
	}
	seen := map[string]bool{}
	targets := []string{}
	for _, id := range input.Targets {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 || len(targets) > MaxTargets {
		return Job{}, invalid("目标主机选 1 到 %d 台", MaxTargets)
	}
	if seen[input.SourceHostID] && destination == source {
		return Job{}, invalid("目标和来源是同一个位置")
	}
	if input.IntervalMinutes != 0 && (input.IntervalMinutes < MinInterval || input.IntervalMinutes > MaxInterval) {
		return Job{}, invalid("定时同步的间隔在 %d 分钟到 7 天之间", MinInterval)
	}
	for _, hostID := range append([]string{input.SourceHostID}, targets...) {
		if s.Allowed != nil && !s.Allowed(ctx, userID, hostID) {
			return Job{}, invalid("没有主机 %s 的权限", hostID)
		}
	}
	now := s.now()
	if input.ID == "" {
		job := Job{ID: newID("fd-"), Name: input.Name, UserID: userID, SourceHostID: input.SourceHostID, SourcePath: source, Targets: targets, Destination: destination, IntervalMinutes: input.IntervalMinutes, Paused: input.Paused, CreatedAt: now, UpdatedAt: now}
		s.mu.Lock()
		defer s.mu.Unlock()
		jobs, err := s.load(ctx)
		if err != nil {
			return Job{}, err
		}
		if len(jobs) >= 200 {
			return Job{}, invalid("最多保存 200 个分发")
		}
		return job, s.save(ctx, append(jobs, job))
	}
	return s.update(ctx, input.ID, func(job *Job) error {
		job.Name, job.SourceHostID, job.SourcePath, job.Targets, job.Destination = input.Name, input.SourceHostID, source, targets, destination
		job.IntervalMinutes, job.Paused, job.UpdatedAt = input.IntervalMinutes, input.Paused, now
		return nil
	})
}

// Delete removes a job; a run under way finishes.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.load(ctx)
	if err != nil {
		return err
	}
	kept := jobs[:0]
	for _, job := range jobs {
		if job.ID != id {
			kept = append(kept, job)
		}
	}
	if len(kept) == len(jobs) {
		return ErrUnknown
	}
	return s.save(ctx, kept)
}

// Start runs a job in the background and returns it with its run.
func (s *Service) Start(ctx context.Context, id, trigger string) (Job, error) {
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[id] {
		s.mu.Unlock()
		return Job{}, ErrRunning
	}
	s.running[id] = true
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}
	run := &Run{ID: newID("run-"), Trigger: trigger, Status: "running", StartedAt: s.now()}
	job, err := s.update(ctx, id, func(job *Job) error {
		for _, hostID := range job.Targets {
			run.Hosts = append(run.Hosts, HostResult{HostID: hostID, Status: "waiting"})
		}
		job.LastRun = run
		return nil
	})
	if err != nil {
		release()
		return Job{}, err
	}
	// The caller gets its own copy: the run goes on changing in the background.
	snapshot := *run
	snapshot.Hosts = append([]HostResult(nil), run.Hosts...)
	job.LastRun = &snapshot
	go func() {
		defer release()
		s.execute(job, run)
	}()
	return job, nil
}

// file is one file of the source, path relative to it.
type file struct {
	rel  string
	sum  string
	size int64
}

func (s *Service) execute(job Job, run *Run) {
	ctx, cancel := context.WithTimeout(context.Background(), copyTimeout)
	defer cancel()
	var progress sync.Mutex
	saveRun := func() {
		progress.Lock()
		snapshot := *run
		snapshot.Hosts = append([]HostResult(nil), run.Hosts...)
		progress.Unlock()
		_, _ = s.update(context.Background(), job.ID, func(stored *Job) error {
			if stored.LastRun != nil && stored.LastRun.ID == snapshot.ID {
				stored.LastRun = &snapshot
			}
			return nil
		})
	}
	finish := func(status, message string) {
		progress.Lock()
		at := s.now()
		run.Status, run.FinishedAt, run.Error = status, &at, message
		progress.Unlock()
		saveRun()
		var err error
		if status != "done" {
			err = errors.New(firstNonEmpty(message, status))
		}
		if s.Record != nil {
			s.Record(job.UserID, "file.distribute", job.SourceHostID, job.Name, err)
		}
	}
	if s.Allowed != nil && !s.Allowed(ctx, job.UserID, job.SourceHostID) {
		finish("failed", "创建这个分发的账号已经没有来源主机的权限")
		return
	}
	files, single, err := s.manifest(ctx, job)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	progress.Lock()
	run.Files = len(files)
	for _, item := range files {
		run.Bytes += item.size
	}
	progress.Unlock()
	saveRun()
	base := job.SourcePath
	if !single {
		base = strings.TrimSuffix(base, "/")
	}
	slots := make(chan struct{}, parallelHosts)
	var wait sync.WaitGroup
	for index := range run.Hosts {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			set := func(change func(*HostResult)) {
				progress.Lock()
				change(&run.Hosts[index])
				progress.Unlock()
				saveRun()
			}
			hostID := run.Hosts[index].HostID
			if s.Allowed != nil && !s.Allowed(ctx, job.UserID, hostID) {
				set(func(result *HostResult) { result.Status, result.Error = "failed", "没有这台主机的权限" })
				return
			}
			set(func(result *HostResult) { result.Status = "running" })
			copied, unchanged, failed, message := s.syncHost(ctx, job, run.ID, hostID, base, single, files)
			set(func(result *HostResult) {
				result.Copied, result.Unchanged, result.Failed, result.Error = copied, unchanged, failed, message
				result.Status = "done"
				if failed > 0 || message != "" {
					result.Status = "failed"
				}
			})
		}(index)
	}
	wait.Wait()
	failedHosts := 0
	for _, result := range run.Hosts {
		if result.Status == "failed" {
			failedHosts++
		}
	}
	switch {
	case failedHosts == 0:
		finish("done", "")
	case failedHosts == len(run.Hosts):
		finish("failed", "所有目标主机都没有同步成功")
	default:
		finish("partial", fmt.Sprintf("%d 台目标主机没有同步成功", failedHosts))
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// syncHost brings one target in step: what differs is copied to a temporary
// name and moved into place.
func (s *Service) syncHost(ctx context.Context, job Job, runID, hostID, base string, single bool, files []file) (copied, unchanged, failed int, message string) {
	output, err := s.Exec(ctx, hostID, targetScript(job.Destination, files), scriptTimeout)
	if err != nil {
		return 0, 0, 0, "读取目标文件失败：" + clip(err.Error())
	}
	have, _, _, problem := parseManifest(output)
	if problem != "" {
		return 0, 0, 0, problem
	}
	sums := map[string]string{}
	for _, item := range have {
		sums[item.rel] = item.sum
	}
	tag := ".sp-dist-" + strings.TrimPrefix(runID, "run-")
	var errs []string
	for _, item := range files {
		if sums[item.rel] == item.sum {
			unchanged++
			continue
		}
		source := base
		if !single {
			source = base + "/" + item.rel
		}
		target := strings.TrimSuffix(job.Destination, "/") + "/" + item.rel
		if err := s.Copy(ctx, job.UserID, job.SourceHostID, source, hostID, target+tag, item.size, item.sum); err != nil {
			failed++
			errs = append(errs, item.rel+"："+clip(err.Error()))
			_, _ = s.Exec(ctx, hostID, "rm -f -- "+quote(target+tag), scriptTimeout)
			continue
		}
		out, err := s.Exec(ctx, hostID, placeScript(target+tag, target, item.sum), scriptTimeout)
		if err != nil || !strings.Contains(out, "PLACED") {
			failed++
			errs = append(errs, item.rel+"："+clip(firstNonEmpty(strings.TrimSpace(out), errString(err))))
			continue
		}
		copied++
	}
	if len(errs) > 0 {
		message = errs[0]
		if len(errs) > 1 {
			message += fmt.Sprintf("（另有 %d 个文件失败）", len(errs)-1)
		}
	}
	return copied, unchanged, failed, message
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func clip(text string) string {
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return text
}

// manifest lists the source: one file, or every file of a folder.
func (s *Service) manifest(ctx context.Context, job Job) ([]file, bool, error) {
	output, err := s.Exec(ctx, job.SourceHostID, sourceScript(job.SourcePath), scriptTimeout)
	if err != nil {
		return nil, false, fmt.Errorf("读取来源失败：%s", clip(err.Error()))
	}
	files, kind, more, problem := parseManifest(output)
	switch {
	case problem != "":
		return nil, false, errors.New(problem)
	case kind == "none":
		return nil, false, errors.New("来源路径不存在")
	case more:
		return nil, false, fmt.Errorf("来源文件夹超过 %d 个文件，请分成几个分发", MaxFiles)
	case len(files) == 0:
		return nil, false, errors.New("来源文件夹是空的")
	}
	var total int64
	for _, item := range files {
		total += item.size
	}
	if total > MaxBytes {
		return nil, false, errors.New("来源超过 2 GB，请分成几个分发")
	}
	return files, kind == "file", nil
}

// parseManifest reads the lines the scripts print.
func parseManifest(output string) (files []file, kind string, more bool, problem string) {
	done := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "KIND "):
			kind = strings.TrimSpace(strings.TrimPrefix(line, "KIND "))
		case line == "MORE":
			more = true
		case line == "DONE":
			done = true
		case strings.HasPrefix(line, "FAILED "):
			problem = strings.TrimSpace(strings.TrimPrefix(line, "FAILED "))
		case strings.HasPrefix(line, "F|"):
			parts := strings.SplitN(line, "|", 4)
			if len(parts) != 4 || len(parts[1]) != 64 {
				continue
			}
			size, err := strconv.ParseInt(parts[2], 10, 64)
			rel := strings.TrimPrefix(parts[3], "./")
			if err != nil || !safeRel(rel) {
				continue
			}
			files = append(files, file{rel: rel, sum: parts[1], size: size})
		}
	}
	if problem == "" && !done {
		problem = "主机上的脚本没有跑完"
	}
	return files, kind, more, problem
}

// safeRel is a path inside the folder.
func safeRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, ".sp-dist-") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

// sourceScript lists the source. A folder's files are listed relative to it,
// up to MaxFiles; temporary copies of an earlier run are skipped.
func sourceScript(source string) string {
	return fmt.Sprintf(`P=%s
command -v sha256sum >/dev/null 2>&1 || { echo "FAILED 主机上没有 sha256sum"; exit 0; }
if [ -f "$P" ]; then
  echo "KIND file"
  printf 'F|%%s|%%s|%%s\n' "$(sha256sum -- "$P" | cut -d' ' -f1)" "$(stat -c %%s -- "$P")" "$(basename -- "$P")"
  echo DONE; exit 0
fi
[ -d "$P" ] || { echo "KIND none"; echo DONE; exit 0; }
echo "KIND dir"
cd "$P" || { echo "FAILED 进不去来源文件夹"; exit 0; }
n=0
find . -type f ! -name '*.sp-dist-*' | while IFS= read -r f; do
  n=$((n+1))
  if [ $n -gt %d ]; then echo MORE; break; fi
  printf 'F|%%s|%%s|%%s\n' "$(sha256sum -- "$f" | cut -d' ' -f1)" "$(stat -c %%s -- "$f")" "$f"
done
echo DONE
`, quote(source), MaxFiles)
}

// targetScript reads the hashes of the files the source has, makes the
// folders they need and clears temporary copies an earlier run left.
func targetScript(destination string, files []file) string {
	var list strings.Builder
	dirs := map[string]bool{}
	for _, item := range files {
		list.WriteString(item.rel + "\n")
		dirs[path.Dir(item.rel)] = true
	}
	var mkdirs strings.Builder
	keys := make([]string, 0, len(dirs))
	for dir := range dirs {
		keys = append(keys, dir)
	}
	sort.Strings(keys)
	for _, dir := range keys {
		mkdirs.WriteString(" " + quote(dir))
	}
	end := "SP_END_" + strings.ToUpper(hex.EncodeToString([]byte(fmt.Sprint(len(files), time.Now().UnixNano())))[:12])
	return fmt.Sprintf(`D=%s
command -v sha256sum >/dev/null 2>&1 || { echo "FAILED 主机上没有 sha256sum"; exit 0; }
mkdir -p -- "$D" || { echo "FAILED 建不了目标文件夹"; exit 0; }
cd "$D" || { echo "FAILED 进不去目标文件夹"; exit 0; }
mkdir -p --%s || { echo "FAILED 建不了目标里的子文件夹"; exit 0; }
find . -name '*.sp-dist-*' -type f -mmin +180 -delete 2>/dev/null
while IFS= read -r f; do
  [ -f "$f" ] && printf 'F|%%s|%%s|%%s\n' "$(sha256sum -- "$f" | cut -d' ' -f1)" "$(stat -c %%s -- "$f")" "$f"
done <<'%s'
%s%s
echo DONE
`, quote(destination), mkdirs.String(), end, list.String(), end)
}

// placeScript checks the copy and moves it over the file, keeping the old
// file's owner and mode when there was one.
func placeScript(temporary, target, sum string) string {
	return fmt.Sprintf(`T=%s; F=%s
[ "$(sha256sum -- "$T" | cut -d' ' -f1)" = %s ] || { rm -f -- "$T"; echo "复制后的文件校验不一致"; exit 0; }
if [ -e "$F" ]; then chown --reference="$F" -- "$T" 2>/dev/null; chmod --reference="$F" -- "$T" 2>/dev/null; fi
mv -f -- "$T" "$F" && echo PLACED
`, quote(temporary), quote(target), quote(sum))
}

// Due is the jobs whose schedule says to run now.
func Due(jobs []Job, now time.Time) []Job {
	due := []Job{}
	for _, job := range jobs {
		if job.IntervalMinutes <= 0 || job.Paused {
			continue
		}
		last := job.CreatedAt
		if job.LastRun != nil {
			if job.LastRun.Status == "running" {
				continue
			}
			last = job.LastRun.StartedAt
		}
		if !now.Before(last.Add(time.Duration(job.IntervalMinutes) * time.Minute)) {
			due = append(due, job)
		}
	}
	return due
}

// Tick starts the scheduled runs that are due; the panel calls it each minute.
func (s *Service) Tick(ctx context.Context) {
	jobs, err := s.List(ctx)
	if err != nil {
		return
	}
	for _, job := range Due(jobs, s.now()) {
		_, _ = s.Start(ctx, job.ID, "schedule")
	}
}
