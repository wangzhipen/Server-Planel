// Package recovery is the deletion protection layer (log-audit design LA7,
// section 10.2): before the panel deletes something it keeps a recovery
// point, and every recovery point is listed in one recycle bin per host,
// where it can be previewed and restored.
//
// A recovery point lives in one of two places:
//   - on the host (the file recycle bin, a database dump, a volume archive),
//     when it is large and belongs with the data;
//   - in the panel's database, encrypted with the panel key, when it is a
//     small text snapshot (configs, container settings, K8s YAML, the rows of
//     a panel object).
//
// A point bigger than the item limit, or one that does not fit the total
// limit after the oldest points are cleared, is not kept: the delete then
// needs the object's name typed to confirm that it cannot be restored.
package recovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Kind is what a recovery point holds.
type Kind string

const (
	KindFile      Kind = "file"
	KindWebsite   Kind = "website"
	KindDatabase  Kind = "database"
	KindDBUser    Kind = "db_user"
	KindContainer Kind = "container"
	KindCompose   Kind = "compose"
	KindVolume    Kind = "volume"
	KindCron      Kind = "cron"
	KindFirewall  Kind = "firewall"
	KindSysUser   Kind = "system_user"
	KindUnit      Kind = "service_unit"
	KindNginx     Kind = "nginx"
	KindK8s       Kind = "k8s"
	KindPanel     Kind = "panel"
	KindAppData   Kind = "app_data"
)

// Kinds lists every kind in the order the recycle bin groups them.
var Kinds = []Kind{KindFile, KindWebsite, KindAppData, KindGuard, KindDatabase, KindDBUser, KindContainer, KindCompose, KindVolume, KindCron, KindFirewall, KindSysUser, KindUnit, KindNginx, KindK8s, KindPanel}

// Retention is how long a kind is kept (design decision 9): data 7 days,
// configuration and panel objects 30 days.
func Retention(kind Kind) time.Duration {
	switch kind {
	case KindFile, KindWebsite, KindAppData, KindGuard, KindDatabase, KindVolume:
		return 7 * 24 * time.Hour
	}
	return 30 * 24 * time.Hour
}

// Storage says where a point's content is.
const (
	StorageHost  = "host"
	StoragePanel = "panel"
)

// States of a point.
const (
	StatePending  = "pending"  // taken, the delete has not finished yet
	StateKept     = "kept"     // waiting in the recycle bin
	StateRestored = "restored" // put back (a restore on trial can be reverted)
	StatePurged   = "purged"   // emptied by hand, by the limits or on expiry
)

// Limits (design decision 9).
const (
	DefaultItemLimit  int64 = 2 << 30
	DefaultTotalLimit int64 = 20 << 30
	// FreeShare is the share of the host's free disk the points may use.
	FreeShare = 0.10
)

// Manifest is what a restore is checked against: file count, bytes and a
// hash for paths; tables and their row counts for a database.
type Manifest struct {
	Files  int              `json:"files,omitempty"`
	Bytes  int64            `json:"bytes,omitempty"`
	Hash   string           `json:"hash,omitempty"`
	Tables map[string]int64 `json:"tables,omitempty"`
	// Items is the number of objects (K8s objects, panel rows, lines).
	Items int `json:"items,omitempty"`
}

// Point is one recovery point.
type Point struct {
	ID        string `json:"id"`
	HostID    string `json:"hostId,omitempty"`
	ClusterID string `json:"clusterId,omitempty"`
	Kind      Kind   `json:"kind"`
	// Object is the name that identifies it (path, domain, database …);
	// Label is how it is shown.
	Object string `json:"object"`
	Label  string `json:"label"`
	// Source is "panel" or "ai"; ActorID / Actor name who deleted it.
	Source    string            `json:"source"`
	ActorID   string            `json:"actorId,omitempty"`
	Actor     string            `json:"actor,omitempty"`
	Storage   string            `json:"storage"`
	Location  string            `json:"-"`
	Size      int64             `json:"size"`
	Encrypted bool              `json:"encrypted"`
	Manifest  Manifest          `json:"manifest"`
	Meta      map[string]string `json:"meta,omitempty"`
	State     string            `json:"state"`
	CreatedAt time.Time         `json:"createdAt"`
	ExpiresAt time.Time         `json:"expiresAt"`
	Restore   *Restoration      `json:"restore,omitempty"`
}

// Restoration is the latest restore of a point.
type Restoration struct {
	Mode     string    `json:"mode"`
	Target   string    `json:"target"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
	TrialID  string    `json:"trialId,omitempty"`
	Verified bool      `json:"verified"`
	Detail   string    `json:"detail,omitempty"`
	Reverted bool      `json:"reverted,omitempty"`
	// Undo is what Revert needs (kind-specific, never shown).
	Undo map[string]string `json:"-"`
}

// Restore modes. Auto restores in place when nothing is there and beside it
// otherwise; a database is always restored under a new name unless
// overwrite is asked for.
const (
	ModeAuto      = "auto"
	ModeSide      = "side"
	ModeOverwrite = "overwrite"
)

// Sources of a delete.
const (
	SourcePanel = "panel"
	SourceAI    = "ai"
)

var (
	ErrNotFound    = errors.New("recovery point not found")
	ErrInvalid     = errors.New("invalid recovery request")
	ErrDenied      = errors.New("recovery point access denied")
	ErrUnavailable = errors.New("the recycle bin is unavailable")
	ErrGone        = errors.New("this recovery point was already restored or emptied")
	ErrUnsupported = errors.New("this recovery point cannot be restored here")
	// ErrHeld: a legal hold keeps the point; it is not emptied (LA5).
	ErrHeld = errors.New("a legal hold keeps this recovery point")
)

// UnprotectedError means the delete would keep no recovery point; it goes
// ahead only when the caller typed the object's name (ConfirmUnprotected).
type UnprotectedError struct {
	Kind   Kind   `json:"kind"`
	Object string `json:"object"`
	Size   int64  `json:"size"`
	Limit  int64  `json:"limit"`
	// Reason is "item_limit", "total_limit" or "capture_failed".
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	// LatestBackup is the newest backup of the host, if any.
	LatestBackup *time.Time `json:"latestBackupAt,omitempty"`
}

func (e *UnprotectedError) Error() string {
	switch e.Reason {
	case "capture_failed":
		return fmt.Sprintf("no recovery point could be kept for %s (%s); type its name to delete it without one", e.Object, e.Detail)
	case "total_limit":
		return fmt.Sprintf("%s does not fit in the recycle bin's space; type its name to delete it without a recovery point", e.Object)
	}
	return fmt.Sprintf("%s is larger than the recycle bin keeps (%d MB); type its name to delete it without a recovery point", e.Object, e.Limit>>20)
}

// AsUnprotected unwraps an UnprotectedError.
func AsUnprotected(err error) (*UnprotectedError, bool) {
	var target *UnprotectedError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// ConfirmHeader carries the typed name of an object deleted without a
// recovery point (URL-encoded).
const ConfirmHeader = "X-Recovery-Confirm"

type contextKey int

const (
	confirmKey contextKey = iota
	sourceKey
	collectorKey
)

// WithConfirm records the name the user typed to delete without a point.
func WithConfirm(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, confirmKey, strings.TrimSpace(name))
}

// Confirmed reports whether the user typed object's name.
func Confirmed(ctx context.Context, object string) bool {
	typed, _ := ctx.Value(confirmKey).(string)
	if typed == "" || object == "" {
		return false
	}
	if typed == object {
		return true
	}
	// A path may be confirmed by its last element.
	if i := strings.LastIndex(object, "/"); i >= 0 && i < len(object)-1 && typed == object[i+1:] {
		return true
	}
	return false
}

// WithSource marks deletes made under ctx as the AI's.
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey, source)
}

func sourceOf(ctx context.Context) string {
	if source, _ := ctx.Value(sourceKey).(string); source != "" {
		return source
	}
	return SourcePanel
}

// Collector gathers the points kept under one context, so the AI change
// record can point its undo at them.
type Collector struct{ IDs []string }

// WithCollector attaches a collector.
func WithCollector(ctx context.Context) (context.Context, *Collector) {
	collector := &Collector{}
	return context.WithValue(ctx, collectorKey, collector), collector
}

func collect(ctx context.Context, id string) {
	if collector, _ := ctx.Value(collectorKey).(*Collector); collector != nil {
		collector.IDs = append(collector.IDs, id)
	}
}

type actorKey struct{}

type actor struct {
	user     hosts.User
	username string
}

// WithActor records who makes the request, for deletes in services that
// are not handed the user.
func WithActor(ctx context.Context, user hosts.User, username string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor{user: user, username: username})
}

// ActorFrom returns the request's user.
func ActorFrom(ctx context.Context) (hosts.User, string, bool) {
	value, ok := ctx.Value(actorKey{}).(actor)
	return value.user, value.username, ok
}

type refusalKey struct{}

// Refusal holds the delete a request refused for want of a recovery
// point, so the transport can answer with the details whatever the
// handler wrote.
type Refusal struct{ Err *UnprotectedError }

// WithRefusal attaches an empty refusal slot.
func WithRefusal(ctx context.Context) (context.Context, *Refusal) {
	slot := &Refusal{}
	return context.WithValue(ctx, refusalKey{}, slot), slot
}

func noteRefusal(ctx context.Context, err *UnprotectedError) {
	if slot, _ := ctx.Value(refusalKey{}).(*Refusal); slot != nil && slot.Err == nil {
		slot.Err = err
	}
}

type skipKey struct{}

// WithoutProtection marks deletes that undo a restore: they keep no new
// recovery point.
func WithoutProtection(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipKey{}, true)
}

func skipped(ctx context.Context) bool {
	skip, _ := ctx.Value(skipKey{}).(bool)
	return skip
}

// ErrNothing means there is nothing to keep (the object is already gone):
// the delete needs no recovery point.
var ErrNothing = errors.New("nothing to keep")
