//go:build !windows

package agentclient

import "context"

type ProvisionResult struct {
	State          string
	ManagedByPanel bool
}

type RemoteDesktopProvisioner struct{}

func (RemoteDesktopProvisioner) Provision(ctx context.Context) ProvisionResult {
	return ProvisionRemoteDesktop(ctx)
}

func ProvisionRemoteDesktop(context.Context) ProvisionResult {
	return ProvisionResult{State: "not_required"}
}

// ProvisionRemoteDesktopConfirmed keeps the cross-platform privileged
// operation contract explicit. Non-Windows Agents have no provisioning work.
func ProvisionRemoteDesktopConfirmed(context.Context) ProvisionResult {
	return ProvisionResult{State: "not_required"}
}
