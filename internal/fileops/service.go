package fileops

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// ExecFunc runs a shell command on a host as user.
type ExecFunc func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)

type Service struct {
	Exec ExecFunc
	// Stoppable runs archive jobs so cancelling them ends the process.
	Stoppable ExecFunc
	Hosts     interface {
		AuthorizeLevel(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error)
	}
	Versions *VersionStore
	Trash    Book
	Tasks    *taskcenter.Service
	// Room checks a path's size against the recycle bin's limits before it
	// is moved there (log-audit design LA7). It returns an error to refuse
	// (the caller asks for the name to be typed), or unprotected when the
	// name was typed: the path is then deleted without a recovery point.
	Room func(ctx context.Context, user hosts.User, username, hostID, path string, size int64) (unprotected bool, err error)

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

// Register lets the Task Center cancel archive jobs.
func (s *Service) Register() {
	if s != nil && s.Tasks != nil {
		s.Tasks.RegisterSourceAdapter(taskcenter.SourceFiles, adapter{s})
	}
}

// HostFailure is a path an operation could not handle.
type HostFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

func (s *Service) linuxHost(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error) {
	if s == nil || s.Hosts == nil || s.Exec == nil {
		return hosts.Host{}, errors.New("file operations are unavailable")
	}
	host, err := s.Hosts.AuthorizeLevel(user, hostID, need)
	if err != nil {
		return hosts.Host{}, err
	}
	if hostexec.IsWindows(host.OS) {
		return hosts.Host{}, ErrUnsupported
	}
	return host, nil
}

// run executes command and turns a non-zero exit into an error carrying
// the command's last output line.
func (s *Service) run(ctx context.Context, exec ExecFunc, user hosts.User, hostID, command string, timeout time.Duration) (string, error) {
	result, err := exec(ctx, user, hostID, command, timeout)
	if err != nil {
		return result.Output, err
	}
	if result.TimedOut {
		return result.Output, errors.New("timed out")
	}
	if result.ExitCode != 0 {
		return result.Output, fmt.Errorf("%s (exit %d)", lastLine(result.Output), result.ExitCode)
	}
	return result.Output, nil
}

func lastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return "command failed"
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// destructive refuses paths whose loss would break the host.
func destructive(target string) error {
	if target == "/" || fileaccess.Protected(target) || strings.Contains("/"+target+"/", "/"+TrashDir+"/") {
		return fmt.Errorf("%w: %s is protected", ErrInvalid, target)
	}
	return nil
}

// MoveToTrash moves paths into the recycle bin of their filesystem.
func (s *Service) MoveToTrash(ctx context.Context, user hosts.User, username, hostID string, paths []string) ([]TrashItem, []HostFailure, error) {
	if _, err := s.linuxHost(user, hostID, hosts.LevelManage); err != nil {
		return nil, nil, err
	}
	if len(paths) == 0 || len(paths) > 200 {
		return nil, nil, fmt.Errorf("%w: pick 1 to 200 paths", ErrInvalid)
	}
	moved, failed := []TrashItem{}, []HostFailure{}
	targets := []string{}
	for _, raw := range paths {
		target, err := CleanPath(raw)
		if err == nil {
			err = destructive(target)
		}
		if err != nil {
			failed = append(failed, HostFailure{Path: raw, Error: err.Error()})
			continue
		}
		targets = append(targets, target)
	}
	unprotected, sizes := map[string]bool{}, map[string]int64{}
	if s.Room != nil && len(targets) > 0 {
		sizes = s.sizes(ctx, user, hostID, targets)
		// Every path is checked before anything moves, so a refusal leaves
		// the request undone as a whole.
		for _, target := range targets {
			skip, err := s.Room(ctx, user, username, hostID, target, sizes[target])
			if err != nil {
				return nil, nil, err
			}
			unprotected[target] = skip
		}
	}
	for _, target := range targets {
		if unprotected[target] {
			if _, err := s.run(ctx, s.Exec, user, hostID, "rm -rf -- "+quote(target), 30*time.Minute); err != nil {
				failed = append(failed, HostFailure{Path: target, Error: err.Error()})
				continue
			}
			moved = append(moved, TrashItem{HostID: hostID, Original: target, Size: sizes[target], Username: username, DeletedAt: time.Now(), Unprotected: true})
			continue
		}
		id := newID()
		output, err := s.run(ctx, s.Exec, user, hostID, TrashCommand(target, id), 2*time.Minute)
		if err != nil {
			failed = append(failed, HostFailure{Path: target, Error: err.Error()})
			continue
		}
		isDir, size, trashPath, err := ParseTrash(output)
		if err != nil {
			failed = append(failed, HostFailure{Path: target, Error: err.Error()})
			continue
		}
		if measured := sizes[target]; measured > 0 {
			size = measured
		}
		item := TrashItem{ID: id, HostID: hostID, Original: target, TrashPath: trashPath, IsDir: isDir, Size: size, Username: username, UserID: user.ID, DeletedAt: time.Now()}
		if err = s.Trash.Add(ctx, item); err != nil {
			log.Printf("file trash: record %s on %s: %v", target, hostID, err)
			// The path sits in the bin without a record: put it back.
			if command, restoreErr := RestoreCommand(trashPath, target); restoreErr == nil {
				_, _ = s.run(context.WithoutCancel(ctx), s.Exec, user, hostID, command, time.Minute)
			}
			failed = append(failed, HostFailure{Path: target, Error: "could not record the deletion; nothing was deleted"})
			continue
		}
		moved = append(moved, item)
	}
	return moved, failed, nil
}

// ListTrash returns a host's recycle bin.
func (s *Service) ListTrash(ctx context.Context, user hosts.User, hostID string) ([]TrashItem, error) {
	if _, err := s.linuxHost(user, hostID, hosts.LevelView); err != nil {
		return nil, err
	}
	return s.Trash.List(ctx, hostID)
}

// Restore moves a path back from the recycle bin.
func (s *Service) Restore(ctx context.Context, user hosts.User, hostID, id string) (TrashItem, error) {
	if _, err := s.linuxHost(user, hostID, hosts.LevelOperate); err != nil {
		return TrashItem{}, err
	}
	item, err := s.Trash.Get(ctx, hostID, id)
	if err != nil {
		return TrashItem{}, err
	}
	command, err := RestoreCommand(item.TrashPath, item.Original)
	if err != nil {
		return TrashItem{}, err
	}
	if _, err = s.run(ctx, s.Exec, user, hostID, command, 2*time.Minute); err != nil {
		return TrashItem{}, err
	}
	return item, s.Trash.Remove(ctx, id)
}

// Purge deletes a recycle bin entry for good.
func (s *Service) Purge(ctx context.Context, user hosts.User, hostID, id string) error {
	if _, err := s.linuxHost(user, hostID, hosts.LevelManage); err != nil {
		return err
	}
	item, err := s.Trash.Get(ctx, hostID, id)
	if err != nil {
		return err
	}
	return s.purge(ctx, user, item)
}

func (s *Service) purge(ctx context.Context, user hosts.User, item TrashItem) error {
	command, err := PurgeCommand(item.TrashPath)
	if err != nil {
		return err
	}
	if _, err = s.run(ctx, s.Exec, user, item.HostID, command, 5*time.Minute); err != nil {
		return err
	}
	return s.Trash.Remove(ctx, item.ID)
}

// PurgeExpired empties what the recycle bins have held longer than the
// retention; entries of hosts that cannot be reached stay for next time.
func (s *Service) PurgeExpired(ctx context.Context, user hosts.User, now time.Time) int {
	if s == nil || s.Trash == nil {
		return 0
	}
	items, err := s.Trash.List(ctx, "")
	if err != nil {
		return 0
	}
	purged := 0
	for _, item := range items {
		if now.Sub(item.DeletedAt) < TrashRetention {
			continue
		}
		if s.purge(ctx, user, item) == nil {
			purged++
		}
	}
	return purged
}

// Forget drops recycle bin records of hosts that no longer exist.
func (s *Service) Forget(ctx context.Context, keep map[string]bool) {
	if s == nil || s.Trash == nil {
		return
	}
	items, err := s.Trash.List(ctx, "")
	if err != nil {
		return
	}
	for _, item := range items {
		if !keep[item.HostID] {
			_ = s.Trash.Remove(ctx, item.ID)
		}
	}
}

// Grep searches file contents under dir.
func (s *Service) Grep(ctx context.Context, user hosts.User, hostID, dir, query string, ignoreCase bool) ([]GrepHit, bool, error) {
	if _, err := s.linuxHost(user, hostID, hosts.LevelView); err != nil {
		return nil, false, err
	}
	dir, err := CleanPath(dir)
	if err != nil {
		return nil, false, err
	}
	command, err := GrepCommand(dir, query, ignoreCase)
	if err != nil {
		return nil, false, err
	}
	output, err := s.run(ctx, s.Exec, user, hostID, command, 90*time.Second)
	if err != nil {
		return nil, false, err
	}
	hits := ParseGrep(output)
	hits = s.visibleHits(user, hostID, hits)
	return hits, len(hits) >= grepMaxLines, nil
}

// Permissions changes mode and owner of paths.
func (s *Service) Permissions(ctx context.Context, user hosts.User, hostID string, paths []string, mode, owner, group string, recursive bool) error {
	if _, err := s.linuxHost(user, hostID, hosts.LevelOperate); err != nil {
		return err
	}
	clean := make([]string, 0, len(paths))
	for _, raw := range paths {
		target, err := CleanPath(raw)
		if err != nil {
			return err
		}
		if err = destructive(target); err != nil {
			return err
		}
		clean = append(clean, target)
	}
	command, err := PermissionsCommand(clean, mode, owner, group, recursive)
	if err != nil {
		return err
	}
	_, err = s.run(ctx, s.Exec, user, hostID, command, 5*time.Minute)
	return err
}

// StartArchive runs a compress or extract job as a Task Center task.
func (s *Service) StartArchive(user hosts.User, hostID string, request ArchiveRequest) (string, error) {
	host, err := s.linuxHost(user, hostID, hosts.LevelOperate)
	if err != nil {
		return "", err
	}
	request.Exclude = nil
	if request.Mode == "create" {
		if err := s.checkArchiveSources(user, hostID, &request); err != nil {
			return "", err
		}
	}
	command, err := ArchiveCommand(request)
	if err != nil {
		return "", err
	}
	if s.Tasks == nil {
		return "", errors.New("background tasks are unavailable")
	}
	name := "压缩 " + request.Name
	if request.Mode == "extract" {
		name = "解压 " + path.Base(request.Archive)
	}
	hostName := host.Name
	if hostName == "" {
		hostName = host.Address
	}
	background := context.Background()
	task, err := s.Tasks.Create(background, taskcenter.Task{UserID: user.ID, Source: taskcenter.SourceFiles, HostID: hostID, Name: clip(name+" · "+hostName, 200)})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(background)
	s.mu.Lock()
	if s.cancels == nil {
		s.cancels = map[string]context.CancelFunc{}
	}
	s.cancels[task.ID] = cancel
	s.mu.Unlock()
	exec := s.Stoppable
	if exec == nil {
		exec = s.Exec
	}
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.cancels, task.ID)
			s.mu.Unlock()
			cancel()
		}()
		_, _ = s.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Running, "正在执行")
		output, runErr := s.run(ctx, exec, user, hostID, command, hostexec.MaxTimeout)
		switch {
		case ctx.Err() != nil:
			_, _ = s.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Cancelling, "正在取消")
			_, _ = s.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Cancelled, "已取消")
		case runErr != nil:
			_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", task.ID, taskcenter.Running, 100, "失败", runErr.Error())
			_, _ = s.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Failed, runErr.Error())
		default:
			summary := "完成"
			if size := archiveSize(output, request.Mode); size != "" {
				summary += " · " + size
			}
			_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", task.ID, taskcenter.Running, 100, summary, "")
			_, _ = s.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Success, summary)
		}
	}()
	return task.ID, nil
}

func archiveSize(output, mode string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "SPARCHIVE ") {
			continue
		}
		value, err := strconv.ParseInt(strings.TrimPrefix(line, "SPARCHIVE "), 10, 64)
		if err != nil {
			return ""
		}
		if mode == "extract" {
			value *= 1024
		}
		return formatBytes(value)
	}
	return ""
}

func formatBytes(value int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", value)
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	runes := []rune(value)
	for len(string(runes)) > limit-3 {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

type adapter struct{ service *Service }

func (a adapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	a.service.mu.Lock()
	cancel := a.service.cancels[task.ID]
	a.service.mu.Unlock()
	if cancel == nil {
		if task.Terminal() {
			return taskcenter.Task{}, taskcenter.ErrInvalidTransition
		}
		return a.service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "任务已不在运行")
	}
	cancel()
	return task, nil
}

func (a adapter) Retry(context.Context, hosts.User, taskcenter.Task, taskcenter.Task) (taskcenter.Task, error) {
	return taskcenter.Task{}, taskcenter.ErrInvalidTransition
}

func (a adapter) RecoverInterrupted(ctx context.Context, _ hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	return a.service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "面板重启时任务正在执行，请检查结果")
}

// SaveVersion keeps a file's content as it was before an edit is saved.
func (s *Service) SaveVersion(ctx context.Context, user hosts.User, username, hostID, filePath, content string) (Version, bool, error) {
	if s == nil || s.Hosts == nil {
		return Version{}, false, errors.New("file versions are unavailable")
	}
	if _, err := s.Hosts.AuthorizeLevel(user, hostID, hosts.LevelOperate); err != nil {
		return Version{}, false, err
	}
	clean, err := cleanAnyPath(filePath)
	if err != nil {
		return Version{}, false, err
	}
	return s.Versions.Save(ctx, hostID, clean, content, username)
}

// ListVersions returns a file's kept versions, newest first.
func (s *Service) ListVersions(ctx context.Context, user hosts.User, hostID, filePath string) ([]Version, error) {
	if s == nil || s.Hosts == nil {
		return nil, errors.New("file versions are unavailable")
	}
	if _, err := s.Hosts.AuthorizeLevel(user, hostID, hosts.LevelView); err != nil {
		return nil, err
	}
	clean, err := cleanAnyPath(filePath)
	if err != nil {
		return nil, err
	}
	return s.Versions.List(ctx, hostID, clean)
}

// GetVersion returns one kept version with its content.
func (s *Service) GetVersion(ctx context.Context, user hosts.User, hostID, id string) (Version, error) {
	if s == nil || s.Hosts == nil {
		return Version{}, errors.New("file versions are unavailable")
	}
	if _, err := s.Hosts.AuthorizeLevel(user, hostID, hosts.LevelView); err != nil {
		return Version{}, err
	}
	return s.Versions.Get(ctx, hostID, id)
}

// cleanAnyPath accepts Linux paths and Windows drive paths, since editing
// works on both kinds of host.
func cleanAnyPath(value string) (string, error) {
	if len(value) >= 3 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		if strings.ContainsAny(value, "\x00\n\r") || len(value) > 4096 {
			return "", fmt.Errorf("%w: path %q", ErrInvalid, value)
		}
		return strings.ReplaceAll(value, "\\", "/"), nil
	}
	return CleanPath(value)
}

// sizes measures paths in bytes (du); a path that cannot be measured is
// left out (its size is unknown).
func (s *Service) sizes(ctx context.Context, user hosts.User, hostID string, targets []string) map[string]int64 {
	out := map[string]int64{}
	quoted := make([]string, len(targets))
	for i, target := range targets {
		quoted[i] = quote(target)
	}
	output, err := s.run(ctx, s.Exec, user, hostID, "for p in "+strings.Join(quoted, " ")+"; do printf 'SPSIZE %s ' \"$(du -sb -- \"$p\" 2>/dev/null | cut -f1)\"; printf '%s\n' \"$p\"; done", 5*time.Minute)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "SPSIZE ")
		if !ok {
			continue
		}
		value, target, ok := strings.Cut(rest, " ")
		if size, err := strconv.ParseInt(value, 10, 64); ok && err == nil {
			out[target] = size
		}
	}
	return out
}
