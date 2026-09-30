package web

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
)

func TestClassifyVMLabGuestReadinessError(t *testing.T) {
	tests := []struct {
		name  string
		input error
		want  error
	}{
		{name: "ready", want: nil},
		{name: "pinned host key", input: remote.ErrSSHHostKey, want: vmlab.ErrGuestHostKeyUnverified},
		{name: "login key rejected", input: remote.ErrSSHAuth, want: vmlab.ErrGuestAuthenticationFailed},
		{name: "cloud init incomplete", input: remote.ErrCloudInit, want: vmlab.ErrGuestCloudInitIncomplete},
		{name: "remote command failed", input: errors.Join(remote.ErrSSHConnect, remote.ErrSSHRemoteCommand), want: vmlab.ErrGuestCloudInitIncomplete},
		{name: "deadline", input: context.DeadlineExceeded, want: vmlab.ErrGuestVerifyTimeout},
		{name: "cancelled", input: context.Canceled, want: vmlab.ErrGuestVerifyTimeout},
		{name: "ssh unreachable", input: remote.ErrSSHConnect, want: vmlab.ErrGuestSSHUnavailable},
		{name: "unknown", input: errors.New("sensitive raw diagnostic"), want: vmlab.ErrGuestSSHUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := classifyVMLabGuestReadinessError(test.input)
			if test.want == nil {
				if got != nil {
					t.Fatalf("classification = %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, test.want) {
				t.Fatalf("classification = %v, want %v", got, test.want)
			}
		})
	}
}
