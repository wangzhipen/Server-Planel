package web

import (
	"context"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
)

// newHostSoft runs the software tools through the host command channel, as
// the requesting user so host access is checked on every call.
func newHostSoft(exec *hostexec.Executor) *hostsoft.Service {
	if exec == nil {
		return nil
	}
	return &hostsoft.Service{
		Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		},
		Files: hostSoftFiles{exec},
	}
}

type hostSoftFiles struct{ exec *hostexec.Executor }

func (f hostSoftFiles) Read(ctx context.Context, user hosts.User, hostID, path string) ([]byte, bool, error) {
	state, err := f.exec.ReadFile(ctx, user, hostID, path)
	return state.Data, state.Exists, err
}

func (f hostSoftFiles) Write(ctx context.Context, user hosts.User, hostID, path string, data []byte) error {
	return f.exec.WriteFile(ctx, user, hostID, path, data)
}
