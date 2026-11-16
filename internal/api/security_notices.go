package api

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

// Security notices from administrator actions and self-service changes
// (account plan A5). Sending happens in the background; a nil notifier
// sends nothing.

// managedUser finds one account as the user list shows it, for comparing
// an administrator's change with what was there before.
func managedUser(ctx context.Context, service *auth.Service, id string) (auth.ManagedUser, bool) {
	if service == nil {
		return auth.ManagedUser{}, false
	}
	users, err := service.ListUsers(ctx)
	if err != nil {
		return auth.ManagedUser{}, false
	}
	for _, user := range users {
		if user.ID == id {
			return user, true
		}
	}
	return auth.ManagedUser{}, false
}

// notifyAccountChange tells the owner when an administrator disabled the
// account or changed its role; actor names the administrator.
func notifyAccountChange(ctx context.Context, notices *secnotice.Notifier, before, after auth.ManagedUser, actor string) {
	if after.ID == "" {
		return
	}
	if before.Status == "active" && after.Status != "active" {
		notices.Notify(ctx, after.ID, after.Username, sysmail.EventAccountDisabled, "", actor)
	}
	if before.Role != "" && before.Role != after.Role {
		notices.Notify(ctx, after.ID, after.Username, sysmail.EventRoleChanged, "", before.Role+" → "+after.Role)
	}
}
