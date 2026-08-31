package backupcenter

import (
	"context"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// DatabaseExecutor is the V8 database boundary. The browser only supplies a
// typed Source; credentials, remote paths and commands stay inside the
// executor implementation.
type DatabaseExecutor interface {
	Preflight(context.Context, hosts.User, Source) (map[string]string, error)
	Backup(context.Context, hosts.User, Source, string) (DatabaseBackupResult, error)
	Restore(context.Context, hosts.User, Source, string, string) error
	VerifyRestore(context.Context, hosts.User, Source, string) error
}

type DatabaseBackupResult struct {
	Size     int64
	Checksum string
	Format   string
	Metadata map[string]string
}

// ApplicationSourceReader exposes only the hydrated application metadata
// needed by Backup Center. It does not expose secrets or arbitrary commands.
type ApplicationSourceReader interface {
	GetInstance(context.Context, hosts.User, string) (coreapp.AppInstance, error)
	GetTemplate(context.Context, string) (coreapp.AppTemplate, error)
}

type ApplicationHealthChecker interface {
	VerifyHealth(context.Context, hosts.User, string) error
}

// ApplicationConfigurationRestorer applies only the public configuration
// values captured in an application artifact. Secret values are intentionally
// not part of the artifact and therefore remain managed by the existing vault.
type ApplicationConfigurationRestorer interface {
	RestoreConfiguration(context.Context, hosts.User, string, map[string]any) error
}

// ApplicationQuiescer provides a reversible application stop/start boundary
// for templates that declare backup consistency requires a quiesced workload.
// The returned resume function must be called by the executor after staging or
// restoring data; a no-op function represents an instance that was already
// stopped before the operation.
type ApplicationQuiescer interface {
	Quiesce(context.Context, hosts.User, string) (func() error, error)
}

type ApplicationExecutor interface {
	Preflight(context.Context, hosts.User, Source) (map[string]string, error)
	Backup(context.Context, hosts.User, Source, string) (ApplicationBackupResult, error)
	Restore(context.Context, hosts.User, Source, string) error
	VerifyRestore(context.Context, hosts.User, Source) error
}

type ApplicationBackupResult struct {
	Size     int64
	Checksum string
	Format   string
	Metadata map[string]string
}
