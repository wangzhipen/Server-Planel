package guard

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ExecFunc runs a command on a host as root.
type ExecFunc func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)

// System is the account the guard runs host commands as.
var System = hosts.User{ID: "system", Role: "admin"}

// Service runs the snapshots and checks.
type Service struct {
	Store *Store
	Exec  ExecFunc
	// Hosts lists the hosts to guard (Linux ones are used); Online says a
	// host's Agent is up.
	Hosts  func(ctx context.Context) []hosts.Host
	Online func(ctx context.Context, hostID string) bool
	// DataRoot is the panel's data root on hosts (site roots under www).
	DataRoot string
	// Found is told about a bulk delete (the panel records the host event
	// and keeps a recovery point for the snapshot before it).
	Found func(ctx context.Context, found BulkDelete)
	// Pinned names snapshots a recovery point still needs ("dir|stamp"),
	// which pruning keeps.
	Pinned func(ctx context.Context, hostID string) map[string]bool
	Now    func() time.Time

	mu      sync.Mutex
	running map[string]bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) run(ctx context.Context, hostID, command string, timeout time.Duration) (string, error) {
	if s.Exec == nil {
		return "", ErrUnavailable
	}
	result, err := s.Exec(ctx, System, hostID, command, timeout)
	if err != nil {
		return result.Output, err
	}
	if result.TimedOut {
		return result.Output, errors.New("timed out")
	}
	if result.ExitCode != 0 {
		return result.Output, fmt.Errorf("exit %d", result.ExitCode)
	}
	return result.Output, nil
}

// Linux reports whether a host's OS is one the guard runs on.
func Linux(host hosts.Host) bool {
	return !hostexec.IsWindows(host.OS)
}

// Settings is a host's guard page.
type Settings struct {
	Host      Host       `json:"host"`
	Dirs      []Dir      `json:"dirs"`
	Snapshots []Snapshot `json:"snapshots"`
	// Rsync / AuditdInstalled are what discovery found (nil when unknown).
	Rsync           *bool `json:"rsync,omitempty"`
	AuditdInstalled *bool `json:"auditdInstalled,omitempty"`
}

// Settings returns a host's guard settings, discovering its defaults the
// first time.
func (s *Service) Settings(ctx context.Context, hostID string) (Settings, error) {
	if s == nil || s.Store == nil {
		return Settings{}, ErrUnavailable
	}
	host, err := s.ensureHost(ctx, hostID)
	if err != nil {
		return Settings{}, err
	}
	dirs, err := s.Store.Dirs(ctx, hostID)
	if err != nil {
		return Settings{}, err
	}
	snapshots, err := s.Store.Snapshots(ctx, hostID, "")
	if err != nil {
		return Settings{}, err
	}
	return Settings{Host: host, Dirs: dirs, Snapshots: snapshots}, nil
}

// ensureHost discovers a host's default directories once.
func (s *Service) ensureHost(ctx context.Context, hostID string) (Host, error) {
	host, _, err := s.Store.Host(ctx, hostID)
	if err != nil || host.Discovered {
		return host, err
	}
	if s.Online != nil && !s.Online(ctx, hostID) {
		return host, nil
	}
	found, err := s.Discover(ctx, hostID)
	if err != nil {
		return host, nil
	}
	now := s.now()
	for _, dir := range found {
		dir.HostID, dir.Default, dir.CreatedAt = hostID, true, now
		if err := s.Store.AddDir(ctx, dir); err != nil {
			return host, err
		}
	}
	host.Discovered, host.UpdatedAt = true, now
	return host, s.Store.SaveHost(ctx, host)
}

// Discover lists the directories a host should guard by default.
func (s *Service) Discover(ctx context.Context, hostID string) ([]Dir, error) {
	output, err := s.run(ctx, hostID, discoverScript(s.dataRoot()), time.Minute)
	if err != nil {
		return nil, err
	}
	return defaults(lines(output, "DIR"), len(lines(output, "ETC")) > 0), nil
}

func (s *Service) dataRoot() string {
	if s.DataRoot != "" {
		return s.DataRoot
	}
	return "/opt/server-panel/data"
}

// defaults keeps valid, distinct directories that are not inside another
// one, under the limit, plus /etc text-only.
func defaults(found []string, etc bool) []Dir {
	paths := []string{}
	seen := map[string]bool{}
	for _, item := range found {
		item = strings.TrimSpace(item)
		if !ValidPath(item) || seen[item] || strings.HasPrefix(item, "/usr/") || strings.HasPrefix(item, "/etc/") || item == "/etc" {
			continue
		}
		seen[item] = true
		paths = append(paths, item)
	}
	sort.Strings(paths)
	out := []Dir{}
	for _, item := range paths {
		if inside(item, out) {
			continue
		}
		out = append(out, Dir{Path: item})
		if len(out) >= MaxDirs-1 {
			break
		}
	}
	if etc {
		out = append(out, Dir{Path: "/etc", TextOnly: true})
	}
	return out
}

func inside(dir string, dirs []Dir) bool {
	for _, item := range dirs {
		if strings.HasPrefix(dir, item.Path+"/") || dir == item.Path {
			return true
		}
	}
	return false
}

// AddDir guards one more directory.
func (s *Service) AddDir(ctx context.Context, hostID, dir string, textOnly bool) (Dir, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if !ValidPath(dir) {
		return Dir{}, fmt.Errorf("%w: %s", ErrInvalid, dir)
	}
	dirs, err := s.Store.Dirs(ctx, hostID)
	if err != nil {
		return Dir{}, err
	}
	if len(dirs) >= MaxDirs {
		return Dir{}, fmt.Errorf("%w: at most %d directories", ErrInvalid, MaxDirs)
	}
	for _, item := range dirs {
		if item.Path == dir || strings.HasPrefix(dir, item.Path+"/") || strings.HasPrefix(item.Path, dir+"/") {
			return Dir{}, fmt.Errorf("%w: %s overlaps %s", ErrInvalid, dir, item.Path)
		}
	}
	output, err := s.run(ctx, hostID, `[ -d `+quote(dir)+` ] && echo "@@YES"; exit 0`, 30*time.Second)
	if err != nil {
		return Dir{}, err
	}
	if len(lines(output, "YES")) == 0 {
		return Dir{}, fmt.Errorf("%w: %s is not a directory on the host", ErrInvalid, dir)
	}
	item := Dir{HostID: hostID, Path: dir, TextOnly: textOnly, CreatedAt: s.now()}
	if err := s.Store.AddDir(ctx, item); err != nil {
		return Dir{}, err
	}
	s.syncAuditd(ctx, hostID)
	return item, nil
}

// RemoveDir stops guarding a directory and removes its snapshots on the
// host.
func (s *Service) RemoveDir(ctx context.Context, hostID, dir string) error {
	if !ValidPath(dir) {
		return ErrInvalid
	}
	if err := s.Store.RemoveDir(ctx, hostID, dir); err != nil {
		return err
	}
	if _, err := s.run(ctx, hostID, `rm -rf -- `+quote(StoreDir(dir)), 10*time.Minute); err != nil {
		log.Printf("guard: removing snapshots of %s on %s: %v", dir, hostID, err)
	}
	s.syncAuditd(ctx, hostID)
	return nil
}

// SetHost turns the guard or the auditd watches on or off.
func (s *Service) SetHost(ctx context.Context, hostID string, enabled, auditd bool) (Host, error) {
	host, err := s.ensureHost(ctx, hostID)
	if err != nil {
		return Host{}, err
	}
	host.Enabled, host.Auditd, host.UpdatedAt = enabled, auditd, s.now()
	host.AuditdError = s.applyAuditd(ctx, host)
	if host.AuditdError != "" && auditd {
		// Kept on: the card says what is missing until it works.
		log.Printf("guard: auditd on %s: %s", hostID, host.AuditdError)
	}
	return host, s.Store.SaveHost(ctx, host)
}

func (s *Service) syncAuditd(ctx context.Context, hostID string) {
	host, found, err := s.Store.Host(ctx, hostID)
	if err != nil || !found || !host.Auditd {
		return
	}
	host.AuditdError = s.applyAuditd(ctx, host)
	_ = s.Store.SaveHost(ctx, host)
}

// applyAuditd writes the host's watches and returns what went wrong.
func (s *Service) applyAuditd(ctx context.Context, host Host) string {
	dirs := []string{}
	if host.Enabled && host.Auditd {
		items, err := s.Store.Dirs(ctx, host.HostID)
		if err != nil {
			return err.Error()
		}
		for _, item := range items {
			dirs = append(dirs, item.Path)
		}
	}
	output, err := s.run(ctx, host.HostID, auditdScript(dirs), 2*time.Minute)
	if err != nil {
		return err.Error()
	}
	if problems := lines(output, "ERROR"); len(problems) > 0 && len(dirs) > 0 {
		return problems[0]
	}
	return ""
}

// Run takes snapshots and checks until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.Store == nil || s.Hosts == nil {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick looks at every host once; a host still busy from the last tick is
// skipped.
func (s *Service) Tick(ctx context.Context) {
	limit := make(chan struct{}, 4)
	var wait sync.WaitGroup
	for _, host := range s.Hosts(ctx) {
		if !host.Enabled || !Linux(host) || (s.Online != nil && !s.Online(ctx, host.ID)) || !s.claim(host.ID) {
			continue
		}
		wait.Add(1)
		limit <- struct{}{}
		go func(hostID string) {
			defer func() { <-limit; s.release(hostID); wait.Done() }()
			hostCtx, cancel := context.WithTimeout(ctx, 50*time.Minute)
			defer cancel()
			if err := s.Host(hostCtx, hostID); err != nil && ctx.Err() == nil {
				log.Printf("guard: %s: %v", hostID, err)
			}
		}(host.ID)
	}
	wait.Wait()
}

func (s *Service) claim(hostID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[hostID] {
		return false
	}
	s.running[hostID] = true
	return true
}

func (s *Service) release(hostID string) {
	s.mu.Lock()
	delete(s.running, hostID)
	s.mu.Unlock()
}

// Host runs whatever is due on one host: the check every five minutes,
// then snapshots of directories whose last one is an hour old.
func (s *Service) Host(ctx context.Context, hostID string) error {
	host, err := s.ensureHost(ctx, hostID)
	if err != nil || !host.Enabled {
		return err
	}
	dirs, err := s.Store.Dirs(ctx, hostID)
	if err != nil || len(dirs) == 0 {
		return err
	}
	now := s.now()
	due := false
	for _, dir := range dirs {
		if now.Sub(dir.LastCheck) >= CheckEvery-10*time.Second {
			due = true
		}
	}
	if due {
		if err := s.check(ctx, host, dirs); err != nil {
			return err
		}
	}
	for _, dir := range dirs {
		if now.Sub(dir.LastSnapshot) < SnapshotEvery-30*time.Second {
			continue
		}
		if err := s.Snapshot(ctx, hostID, dir.Path); err != nil {
			log.Printf("guard: snapshot of %s on %s: %v", dir.Path, hostID, err)
		}
	}
	return nil
}

// check counts every directory and reports a bulk delete.
func (s *Service) check(ctx context.Context, host Host, dirs []Dir) error {
	paths := make([]string, len(dirs))
	for i, dir := range dirs {
		paths[i] = dir.Path
	}
	output, err := s.run(cmdledger.WithRoutine(ctx, true), host.HostID, countScript(paths), 10*time.Minute)
	if err != nil {
		return err
	}
	now := s.now()
	for _, line := range lines(output, "COUNT") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		index, err := strconv.Atoi(fields[0])
		if err != nil || index < 0 || index >= len(dirs) {
			continue
		}
		files, _ := strconv.ParseInt(fields[1], 10, 64)
		bytes, _ := strconv.ParseInt(fields[2], 10, 64)
		dir := dirs[index]
		previous := Count{Files: dir.Files, Bytes: dir.Bytes, At: dir.LastCheck}
		current := Count{Files: files, Bytes: bytes, At: now}
		if IsBulk(previous, current) {
			s.report(ctx, host, dir, previous, current)
		}
		dir.Files, dir.Bytes, dir.LastCheck = files, bytes, now
		if err := s.Store.SaveDir(ctx, dir); err != nil {
			return err
		}
	}
	return nil
}

// report finds what went and who, and tells Found.
func (s *Service) report(ctx context.Context, host Host, dir Dir, previous, current Count) {
	found := BulkDelete{HostID: host.HostID, Path: dir.Path, Files: previous.Files - current.Files, Bytes: previous.Bytes - current.Bytes, Since: previous.At, At: current.At}
	if found.Files < 0 {
		found.Files = 0
	}
	if found.Bytes < 0 {
		found.Bytes = 0
	}
	snapshots, _ := s.Store.Snapshots(ctx, host.HostID, dir.Path)
	if latest, ok := Before(snapshots, current.At); ok {
		found.Snapshot = latest.Stamp
	}
	if found.Snapshot != "" || host.Auditd {
		if output, err := s.run(ctx, host.HostID, goneScript(dir.Path, found.Snapshot, host.Auditd), 10*time.Minute); err == nil {
			found.Sample = lines(output, "DEL")
			if total := lines(output, "DELTOTAL"); len(total) > 0 {
				if n, err := strconv.ParseInt(strings.TrimSpace(total[0]), 10, 64); err == nil && n > found.Files {
					found.Files = n
				}
			}
			found.Actors = parseActors(output)
		}
	}
	if s.Found != nil {
		s.Found(ctx, found)
	}
}

// Snapshot takes one snapshot of a directory now and prunes old ones.
func (s *Service) Snapshot(ctx context.Context, hostID, dir string) error {
	dirs, err := s.Store.Dirs(ctx, hostID)
	if err != nil {
		return err
	}
	var item *Dir
	for i := range dirs {
		if dirs[i].Path == dir {
			item = &dirs[i]
		}
	}
	if item == nil {
		return fmt.Errorf("%w: %s is not guarded", ErrInvalid, dir)
	}
	now := s.now()
	stamp := now.Format(StampLayout)
	output, runErr := s.run(ctx, hostID, snapshotScript(dir, stamp, item.TextOnly), 45*time.Minute)
	item.LastSnapshot, item.Error = now, ""
	switch {
	case runErr != nil:
		item.Error = runErr.Error()
	case len(lines(output, "ERROR")) > 0:
		item.Error = lines(output, "ERROR")[0]
	}
	for _, line := range lines(output, "SNAP") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == stamp {
			files, _ := strconv.ParseInt(fields[1], 10, 64)
			bytes, _ := strconv.ParseInt(fields[2], 10, 64)
			if err := s.Store.AddSnapshot(ctx, Snapshot{HostID: hostID, Path: dir, Stamp: stamp, At: now, Files: files, Bytes: bytes}); err != nil {
				return err
			}
		}
	}
	if err := s.Store.SaveDir(ctx, *item); err != nil {
		return err
	}
	if item.Error != "" {
		return errors.New(item.Error)
	}
	return s.prune(ctx, hostID, dir, lines(output, "HAVE"))
}

// prune removes snapshots past the retention (unless a recovery point
// pins them) and forgets records the host no longer has.
func (s *Service) prune(ctx context.Context, hostID, dir string, have []string) error {
	records, err := s.Store.Snapshots(ctx, hostID, dir)
	if err != nil {
		return err
	}
	onHost := map[string]bool{}
	stamps := []string{}
	for _, stamp := range have {
		stamp = strings.TrimSpace(stamp)
		if stampPattern.MatchString(stamp) {
			onHost[stamp] = true
			stamps = append(stamps, stamp)
		}
	}
	keep := Keep(stamps, s.now())
	pinned := map[string]bool{}
	if s.Pinned != nil {
		pinned = s.Pinned(ctx, hostID)
	}
	drop := []string{}
	for _, stamp := range stamps {
		if !keep[stamp] && !pinned[dir+"|"+stamp] && !pinned["*"] {
			drop = append(drop, stamp)
		}
	}
	if len(drop) > 0 {
		if _, err := s.run(ctx, hostID, pruneScript(dir, drop), 30*time.Minute); err != nil {
			return err
		}
	}
	gone := append([]string{}, drop...)
	for _, record := range records {
		if !onHost[record.Stamp] {
			gone = append(gone, record.Stamp)
		}
	}
	return s.Store.RemoveSnapshots(ctx, hostID, dir, gone)
}
