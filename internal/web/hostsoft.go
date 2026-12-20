package web

import (
	"context"
	"errors"
	"strings"
	"time"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/settings"

	"github.com/dapenginfo/server-panel-v4/internal/hostaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/hostapps"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/hoststorage"
)

// newHostSoft runs the software tools through the host command channel, as
// the requesting user so host access is checked on every call.
func newHostSoft(exec *hostexec.Executor) *hostsoft.Service {
	if exec == nil {
		return nil
	}
	svc := &hostsoft.Service{
		Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		},
		Files: hostSoftFiles{exec},
	}
	if exec.Hosts != nil {
		svc.OS = func(user hosts.User, hostID string) (string, error) {
			host, err := exec.Hosts.AuthorizeHost(user, hostID)
			if err != nil {
				return "", hosts.ErrDenied
			}
			return host.OS, nil
		}
	}
	return svc
}

type hostSoftFiles struct{ exec *hostexec.Executor }

func (f hostSoftFiles) Read(ctx context.Context, user hosts.User, hostID, path string) ([]byte, bool, error) {
	state, err := f.exec.ReadFile(ctx, user, hostID, path)
	return state.Data, state.Exists, err
}

func (f hostSoftFiles) Write(ctx context.Context, user hosts.User, hostID, path string, data []byte) error {
	return f.exec.WriteFile(ctx, user, hostID, path, data)
}

// newHostStorage runs disk, mount and swap work through the host command
// channel as the requesting user; the host's recorded OS keeps Windows out.
func newHostStorage(exec *hostexec.Executor) *hoststorage.Service {
	if exec == nil {
		return nil
	}
	service := &hoststorage.Service{
		Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		},
	}
	if exec.Hosts != nil {
		service.OS = func(user hosts.User, hostID string) (string, error) {
			host, err := exec.Hosts.AuthorizeHost(user, hostID)
			if err != nil {
				return "", hosts.ErrDenied
			}
			return host.OS, nil
		}
	}
	return service
}

// newHostApps runs projects and commands as systemd services through the
// host command channel.
func newHostApps(exec *hostexec.Executor) *hostapps.Service {
	if exec == nil {
		return nil
	}
	return &hostapps.Service{Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
		result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
		return result.Output, result.ExitCode, err
	}}
}

// wireHostMoves gives the backup center what its move-to-a-new-host wizard
// asks of hosts: a probe through the host command channel and the database
// connections users saved on the Databases page.
func wireHostMoves(center *backupcenter.Service, exec *hostexec.Executor, store settings.Store, resolver *credentials.Resolver) {
	if center == nil {
		return
	}
	if store != nil && resolver != nil {
		center.DatabaseConnection = v8api.SavedDatabaseConnection(store, resolver)
	}
	if exec == nil {
		return
	}
	center.ProbeHost = func(ctx context.Context, user hosts.User, hostID string, _ bool) (backupcenter.HostFacts, error) {
		facts := backupcenter.HostFacts{Tools: []string{}}
		if exec.Hosts != nil {
			host, err := exec.Hosts.AuthorizeHost(user, hostID)
			if err != nil {
				return facts, hosts.ErrDenied
			}
			facts.Name, facts.OS = host.Name, host.OS
			if strings.Contains(strings.ToLower(host.OS), "windows") {
				facts.Family = "windows"
				facts.Online = true
				return facts, nil
			}
		}
		result, err := exec.RunRoot(ctx, user, hostID, backupcenter.HostFactsScript, 30*time.Second)
		if err != nil {
			facts.Error = err.Error()
			return facts, nil
		}
		probed := backupcenter.ParseHostFacts(result.Output)
		probed.Name = facts.Name
		if probed.OS == "" {
			probed.OS = facts.OS
		}
		return probed, nil
	}
}

// newHostAccounts gives the host accounts page a service acting as the
// signed-in admin: scripts run as root over the host command channel, and
// the host's recorded OS keeps Windows hosts out.
func newHostAccounts(exec *hostexec.Executor) func(hosts.User) *hostaccounts.Service {
	if exec == nil || exec.Hosts == nil {
		return nil
	}
	return func(user hosts.User) *hostaccounts.Service {
		return &hostaccounts.Service{
			Platform: func(_ context.Context, hostID string) (string, error) {
				host, err := exec.Hosts.AuthorizeHost(user, hostID)
				if err != nil {
					if _, lookup := exec.Hosts.ManagedHost(user, hostID); errors.Is(lookup, hosts.ErrHostNotFound) {
						return "", hosts.ErrHostNotFound
					}
					return "", hosts.ErrDenied
				}
				return host.OS, nil
			},
			Runner: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
				result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
				return result.Output, result.ExitCode, err
			},
		}
	}
}
