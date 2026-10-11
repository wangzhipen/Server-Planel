//go:build linux

package dockerbroker

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func (h *handler) executeManagedCreate(ctx context.Context, r protocol.DockerRequest) protocol.DockerResponse {
	fail := func(message string) protocol.DockerResponse { return protocol.DockerResponse{Error: message} }
	if prepareProjectRoot() != nil {
		return fail("Protected container storage is unavailable")
	}
	lock, err := os.OpenFile(projectRoot+"/operations.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fail("Managed operation lock is unavailable")
	}
	defer lock.Close()
	if protectedProjectPath(projectRoot+"/operations.lock") != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return fail("Another managed operation is active")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	policy, err := projectPolicy()
	if err != nil {
		return fail("Administrator image and resource policy is unavailable")
	}
	args, budget, dir, err := ManagedContainerPlan(r, policy, projectRoot)
	if err != nil {
		return fail("Container exceeds the approved image, resource, port or data directory policy")
	}
	// Inspect the name before pulling or preparing data. Never replace a container.
	existing, err := h.runner.Run(ctx, "ps", "-aq", "--filter", "name=^/"+r.ContainerName+"$")
	if err != nil || strings.TrimSpace(existing) != "" {
		return fail("Container name is already used or could not be checked")
	}
	if h.requireProjectBudget(ctx, budget, "standalone-container", policy) != nil {
		return fail("Live memory or cumulative managed resource budget is insufficient")
	}
	if r.DataTarget != "" {
		for _, path := range []string{filepath.Dir(dir), dir} {
			if err = os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
				return fail("Managed container directory preparation failed")
			}
			if protectedProjectPath(path) != nil {
				return fail("Managed container directory is unprotected")
			}
		}
		if err = os.Mkdir(dir+"/data", 0700); err != nil && !os.IsExist(err) {
			return fail("Managed container data preparation failed")
		}
		if prepareProjectData(dir+"/data") != nil {
			return fail("Managed container data directory is unprotected")
		}
	}
	present, err := h.runner.Run(ctx, "images", "-q", r.ImageRef)
	if err != nil {
		return fail("Approved image availability could not be checked")
	}
	if strings.TrimSpace(present) == "" {
		if output, pullErr := h.runner.Run(ctx, "pull", r.ImageRef); pullErr != nil {
			return fail(safeDockerOperationFailure("pull", output, pullErr))
		}
		present, err = h.runner.Run(ctx, "images", "-q", r.ImageRef)
		if err != nil || strings.TrimSpace(present) == "" {
			return fail("Approved image is unavailable after pull")
		}
	}
	output, err := h.runner.Run(ctx, args...)
	if err != nil {
		return fail(safeDockerOperationFailure("create", output, err))
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}
