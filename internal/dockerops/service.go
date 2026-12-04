package dockerops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type ExecFunc func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)

// Service runs the docker CLI on Linux hosts for administrators.
type Service struct {
	Exec  ExecFunc
	Hosts interface {
		AuthorizeLevel(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error)
	}
	// Record audits each change; it may be nil.
	Record func(user hosts.User, hostID, action, target string, err error)
	Now    func() time.Time
	// ScanStore keeps image scan results; it may be nil.
	ScanStore ScanStore

	scanOnce  sync.Once
	scanState *scanState
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) host(user hosts.User, hostID string, need hosts.Level) error {
	if s == nil || s.Exec == nil || s.Hosts == nil {
		return errors.New("docker tools are unavailable")
	}
	host, err := s.Hosts.AuthorizeLevel(user, hostID, need)
	if err != nil {
		return err
	}
	if hostexec.IsWindows(host.OS) {
		return ErrUnsupported
	}
	return nil
}

func (s *Service) run(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (string, error) {
	result, err := s.Exec(ctx, user, hostID, command, timeout)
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
		return "docker command failed"
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// change runs a command that alters the host and audits it.
func (s *Service) change(ctx context.Context, user hosts.User, hostID, action, target, command string, timeout time.Duration) (string, error) {
	if err := s.host(user, hostID, hosts.LevelManage); err != nil {
		return "", err
	}
	output, err := s.run(ctx, user, hostID, command, timeout)
	if s.Record != nil {
		s.Record(user, hostID, action, target, err)
	}
	return output, err
}

func (s *Service) Volumes(ctx context.Context, user hosts.User, hostID string) ([]Volume, error) {
	if err := s.host(user, hostID, hosts.LevelView); err != nil {
		return nil, err
	}
	output, err := s.run(ctx, user, hostID, VolumesCommand(), 2*time.Minute)
	if err != nil {
		return nil, err
	}
	return ParseVolumes(output), nil
}

func (s *Service) CreateVolume(ctx context.Context, user hosts.User, hostID, name, driver string) error {
	command, err := VolumeCreateCommand(name, driver)
	if err != nil {
		return err
	}
	_, err = s.change(ctx, user, hostID, "docker.volume_create", name, command, time.Minute)
	return err
}

func (s *Service) RemoveVolume(ctx context.Context, user hosts.User, hostID, name string) error {
	command, err := VolumeRemoveCommand(name)
	if err != nil {
		return err
	}
	_, err = s.change(ctx, user, hostID, "docker.volume_remove", name, command, 2*time.Minute)
	return err
}

func (s *Service) AttachNetwork(ctx context.Context, user hosts.User, hostID string, connect bool, network, container string) error {
	command, err := NetworkAttachCommand(connect, network, container)
	if err != nil {
		return err
	}
	action := "docker.network_disconnect"
	if connect {
		action = "docker.network_connect"
	}
	_, err = s.change(ctx, user, hostID, action, network+" "+container, command, time.Minute)
	return err
}

func (s *Service) Limits(ctx context.Context, user hosts.User, hostID, container string) (Limits, error) {
	if err := s.host(user, hostID, hosts.LevelView); err != nil {
		return Limits{}, err
	}
	command, err := LimitsCommand(container)
	if err != nil {
		return Limits{}, err
	}
	output, err := s.run(ctx, user, hostID, command, time.Minute)
	if err != nil {
		return Limits{}, err
	}
	return ParseLimits(output)
}

func (s *Service) UpdateLimits(ctx context.Context, user hosts.User, hostID, container string, limits Limits) error {
	command, err := UpdateCommand(container, limits)
	if err != nil {
		return err
	}
	_, err = s.change(ctx, user, hostID, "docker.container_limits", container, command, time.Minute)
	return err
}

func (s *Service) CleanupPreview(ctx context.Context, user hosts.User, hostID string) (Cleanup, error) {
	if err := s.host(user, hostID, hosts.LevelView); err != nil {
		return Cleanup{}, err
	}
	output, err := s.run(ctx, user, hostID, CleanupPreviewCommand(), 2*time.Minute)
	if err != nil {
		return Cleanup{}, err
	}
	return ParseCleanup(output), nil
}

func (s *Service) Prune(ctx context.Context, user hosts.User, hostID string, kinds []string, allImages bool) ([]string, string, error) {
	command, err := PruneCommand(kinds, allImages)
	if err != nil {
		return nil, "", err
	}
	output, err := s.change(ctx, user, hostID, "docker.prune", strings.Join(kinds, ","), command, hostexec.MaxTimeout)
	return Reclaimed(output), clip(output, 8000), err
}

// Events returns the engine events in a window that ends now and starts at
// since, at most one day back.
func (s *Service) Events(ctx context.Context, user hosts.User, hostID string, since time.Time) ([]Event, error) {
	if err := s.host(user, hostID, hosts.LevelView); err != nil {
		return nil, err
	}
	now := s.now()
	if since.IsZero() || since.Before(now.Add(-24*time.Hour)) {
		since = now.Add(-24 * time.Hour)
	}
	output, err := s.run(ctx, user, hostID, EventsCommand(since, now), time.Minute)
	if err != nil {
		return nil, err
	}
	return ParseEvents(output), nil
}

func (s *Service) ListFiles(ctx context.Context, user hosts.User, hostID, container, dir string) ([]ContainerEntry, string, error) {
	if err := s.host(user, hostID, hosts.LevelOperate); err != nil {
		return nil, "", err
	}
	command, clean, err := ListCommand(container, dir)
	if err != nil {
		return nil, "", err
	}
	output, err := s.run(ctx, user, hostID, command, time.Minute)
	if err != nil {
		return nil, "", err
	}
	return ParseList(clean, output), clean, nil
}

// ReadFile returns the start of a text file inside a container.
func (s *Service) ReadFile(ctx context.Context, user hosts.User, hostID, container, file string) (string, bool, error) {
	if err := s.host(user, hostID, hosts.LevelOperate); err != nil {
		return "", false, err
	}
	command, err := ReadCommand(container, file)
	if err != nil {
		return "", false, err
	}
	output, err := s.run(ctx, user, hostID, command, time.Minute)
	if err != nil {
		return "", false, err
	}
	truncated := len(output) > MaxReadBytes
	if truncated {
		output = output[:MaxReadBytes]
	}
	if !utf8.ValidString(strings.ToValidUTF8(output, "")) || strings.ContainsRune(output, 0) {
		return "", false, fmt.Errorf("%w: this is not a text file; copy it to the host to download it", ErrInvalid)
	}
	return strings.ToValidUTF8(output, "�"), truncated, nil
}

// CopyOut copies a path out of a container to a folder on the host.
func (s *Service) CopyOut(ctx context.Context, user hosts.User, hostID, container, source string) (string, error) {
	command, target, err := CopyOutCommand(container, source, s.now().UTC().Format("20060102-150405"))
	if err != nil {
		return "", err
	}
	output, err := s.change(ctx, user, hostID, "docker.copy_out", container+":"+source, command, 5*time.Minute)
	if err != nil {
		return "", err
	}
	if !strings.Contains(output, "SPCOPY "+target) {
		return "", errors.New("the copy did not finish")
	}
	return target, nil
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
