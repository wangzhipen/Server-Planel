package software

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// MarketExecutor runs software-market jobs (tasks whose software is
// "market:<id>"). Stage reports a workflow stage; the returned summary
// becomes the task message.
type MarketExecutor interface {
	ExecuteMarket(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(stream, message string) error, stage func(stage string) error) (string, error)
}

// MarketResumer re-attaches to a market job that kept running on its host
// while the panel restarted. Replay is the number of host output lines the
// task log already holds; they are read again but not logged twice.
type MarketResumer interface {
	ResumeMarket(ctx context.Context, user hosts.User, host hosts.Host, task Task, replay int, log func(stream, message string) error, stage func(stage string) error) (string, error)
}

type marketResumeKey struct{}

// withMarketResume marks an execution as a resume of a running host job.
func withMarketResume(ctx context.Context, replay int) context.Context {
	return context.WithValue(ctx, marketResumeKey{}, replay)
}

func marketResume(ctx context.Context) (int, bool) {
	replay, ok := ctx.Value(marketResumeKey{}).(int)
	return replay, ok
}

// MarketHostStreams are the log streams that carry host job output; the
// resume replay counts them.
var MarketHostStreams = map[string]bool{"stdout": true, "stderr": true, "warning": true, "stage": true}

// IsMarketTask reports tasks that belong to the software market.
func IsMarketTask(softwareID string) bool {
	return strings.HasPrefix(softwareID, market.SoftwarePrefix)
}

var stageProgress = map[string]int{
	string(StagePreflight): 8, string(StageResolvingDependencies): 18, string(StageDownloading): 30,
	string(StageVerifyingArtifact): 45, string(StageInstalling): 55, string(StageConfiguring): 75,
	string(StageStarting): 82, string(StageHealthCheck): 88, string(StageVerifyingRuntime): 95,
}

func (s *Service) newMarketTask(user hosts.User, hostID, operation, softwareID, version string) (Task, error) {
	// "purge" is an uninstall that also deletes the app's data directory.
	if operation != "install" && operation != "uninstall" && operation != "purge" {
		return Task{}, ErrInvalidTask
	}
	appID := strings.TrimPrefix(softwareID, market.SoftwarePrefix)
	if _, _, err := market.ValidateVersion(appID, version); err != nil {
		if errors.Is(err, market.ErrUnknownApp) {
			return Task{}, ErrUnsupportedSoftware
		}
		return Task{}, ErrInvalidVersion
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Task{}, hosts.ErrDenied
	}
	// Installing operates the host; uninstalling and purging manage it.
	need := hosts.LevelOperate
	if operation != "install" {
		need = hosts.LevelManage
	}
	if err := hosts.RequireLevel(s.Hosts, user, host.ID, need); err != nil {
		return Task{}, hosts.ErrDenied
	}
	if !host.Enabled || strings.Contains(strings.ToLower(host.OS), "windows") {
		return Task{}, fmt.Errorf("%w: the software market needs a Linux host", ErrUnavailable)
	}
	// A purge is stored as an uninstall whose target is the data root, which
	// keeps the task table's operation constraint unchanged.
	target := market.AppsRoot
	if operation == "purge" {
		operation, target = "uninstall", market.DataRoot
	}
	return Task{UserID: user.ID, HostID: host.ID, HostName: host.Name, HostAddress: host.Address, Operation: operation, Software: market.SoftwarePrefix + appID, Version: strings.TrimSpace(version), TargetDir: target, Status: Pending, Phase: "queued"}, nil
}

// executeMarket runs a market task and returns the completion summary.
func (s *Service) executeMarket(ctx context.Context, user hosts.User, host hosts.Host, task Task, appendLog func(stream, message string) error) (string, error) {
	if s.Market == nil {
		return "", fmt.Errorf("%w: software market executor is not configured", ErrUnavailable)
	}
	stage := func(stage string) error {
		progress, ok := stageProgress[stage]
		if !ok {
			return nil
		}
		updated, err := s.Store.UpdateProgress(context.Background(), task.ID, stage, progress, s.now())
		if err != nil {
			return err
		}
		return s.syncLifecycle(context.Background(), updated)
	}
	if replay, ok := marketResume(ctx); ok {
		resumer, can := s.Market.(MarketResumer)
		if !can {
			return "", fmt.Errorf("%w: market tasks cannot be resumed", ErrUnavailable)
		}
		return resumer.ResumeMarket(ctx, user, host, task, replay, appendLog, stage)
	}
	return s.Market.ExecuteMarket(ctx, user, host, task, appendLog, stage)
}

// resumeMarketTasks re-attaches to running market tasks after a restart:
// their host jobs run detached and usually outlive the panel process. It
// returns the IDs it took over; the caller marks the rest interrupted.
func (s *Service) resumeMarketTasks(ctx context.Context, running []Task) map[string]bool {
	resumed := map[string]bool{}
	if _, ok := s.Market.(MarketResumer); !ok || s.Hosts == nil {
		return resumed
	}
	for _, task := range running {
		if !IsMarketTask(task.Software) || task.CancelRequested {
			continue
		}
		replay, err := s.countHostLines(ctx, task.ID)
		if err != nil {
			continue
		}
		user := hosts.User{ID: task.UserID, Role: "admin"}
		if _, err := s.Hosts.AuthorizeHost(user, task.HostID); err != nil {
			continue
		}
		timeout := s.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Minute
		}
		left := timeout - s.now().Sub(task.StartedAt)
		if task.StartedAt.IsZero() || left < time.Minute {
			left = time.Minute
		}
		worker, cancel := context.WithTimeout(withMarketResume(context.Background(), replay), left)
		s.mu.Lock()
		s.running[task.ID] = cancel
		s.mu.Unlock()
		resumed[task.ID] = true
		_ = s.Store.AppendLog(context.Background(), task.ID, "system", "面板已重启，继续跟踪主机上的任务 / the panel restarted; following the host job again", s.now())
		go func(task Task) {
			defer func() {
				cancel()
				s.mu.Lock()
				delete(s.running, task.ID)
				s.mu.Unlock()
			}()
			s.executeWithContext(worker, user, task)
		}(task)
	}
	return resumed
}

func (s *Service) countHostLines(ctx context.Context, id string) (int, error) {
	count, after := 0, 0
	for {
		logs, err := s.Store.Logs(ctx, id, after, 500)
		if err != nil {
			return 0, err
		}
		for _, item := range logs {
			if MarketHostStreams[item.Stream] {
				count++
			}
			after = item.Sequence
		}
		if len(logs) < 500 {
			return count, nil
		}
	}
}

// Resuming reports a task that this process is executing (fresh or resumed),
// so Task Center recovery leaves its mirror alone.
func (s *Service) Resuming(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id] != nil
}

// taskName is the task-center title: "安装 Docker CE · insp-ubuntu" rather
// than the internal "install market:docker-ce" (U-12).
func taskName(task Task) string {
	verbs := map[string]string{"install": "安装", "uninstall": "卸载", "upgrade": "升级", "repair": "修复"}
	verb := verbs[task.Operation]
	if verb == "" {
		verb = task.Operation
	}
	name := task.Software
	if IsMarketTask(task.Software) {
		if entry, ok := market.Get(strings.TrimPrefix(task.Software, market.SoftwarePrefix)); ok && entry.Name != "" {
			name = entry.Name
		}
	} else {
		for _, item := range catalog {
			if item.ID == task.Software && item.DisplayName != "" {
				name = item.DisplayName
				break
			}
		}
	}
	if task.HostName != "" {
		return verb + " " + name + " · " + task.HostName
	}
	return verb + " " + name
}
