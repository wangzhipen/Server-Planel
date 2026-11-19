package recovery

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

// ExecFunc runs a shell command on a host as root.
type ExecFunc func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)

// Handler restores one kind of point.
type Handler interface {
	// Preview lists what a restore puts back and how it differs from what
	// is there now.
	Preview(ctx context.Context, user hosts.User, point Point, payload []byte) (Preview, error)
	// Restore puts the point back as options say. It may change point
	// (a recycle bin entry that was moved back has no location any more).
	Restore(ctx context.Context, user hosts.User, point *Point, payload []byte, options Options) (Restoration, error)
	// Revert undoes a restore (the trial's way back).
	Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error
	// Discard removes a host-side point's content; panel-side handlers
	// return nil.
	Discard(ctx context.Context, point Point) error
}

// Signaller is a handler that names what a restore's trial watches.
type Signaller interface {
	Signals(point Point) []healthwatch.Signal
}

// Options of a restore.
type Options struct {
	Mode string `json:"mode"`
	// Name is the new name of a database restored beside the original.
	Name string `json:"name,omitempty"`
}

// PreviewItem is one thing a restore puts back.
type PreviewItem struct {
	Name string `json:"name"`
	// State: "missing" (nothing there now), "exists" (something there now:
	// restored beside it unless overwritten), "same" (identical).
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

// Preview is what a restore would do.
type Preview struct {
	Point       Point         `json:"point"`
	Items       []PreviewItem `json:"items"`
	Conflicts   int           `json:"conflicts"`
	DefaultMode string        `json:"defaultMode"`
	// SideTarget is where a side restore goes; NewName the database name
	// a database is restored under by default.
	SideTarget string   `json:"sideTarget,omitempty"`
	NewName    string   `json:"newName,omitempty"`
	Modes      []string `json:"modes"`
	Diff       string   `json:"diff,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

// Capture is a recovery point about to be taken before a delete.
type Capture struct {
	HostID    string
	ClusterID string
	Kind      Kind
	Object    string
	Label     string
	// Storage is StorageHost or StoragePanel.
	Storage string
	// Estimate is the expected size in bytes (-1 when unknown).
	Estimate int64
	// Take keeps the point.
	Take func(ctx context.Context) (Taken, error)
}

// Taken is what a capture kept.
type Taken struct {
	Location string
	Payload  []byte
	Size     int64
	Manifest Manifest
	Meta     map[string]string
}

// Service is the protection layer and the recycle bin.
type Service struct {
	Store *Store
	// Seal and Open encrypt panel-side content with the panel key.
	Seal, Open func(string) (string, error)
	Exec       ExecFunc
	Hosts      interface {
		AuthorizeLevel(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error)
	}
	Audit  audit.Recorder
	Trials *trial.Service
	// Free returns the free bytes of the host's recovery directory's disk
	// (-1 when unknown).
	Free func(ctx context.Context, hostID string) int64
	// LatestBackup returns the newest backup of a host.
	LatestBackup func(ctx context.Context, hostID string) (time.Time, bool)
	ItemLimit    int64
	TotalLimit   int64
	Now          func() time.Time
	// Held says a legal hold keeps a point (LA5): it is never emptied.
	Held func(Point) bool

	mu       sync.Mutex
	handlers map[Kind]Handler
}

// TrialKind is the trial kind of a restore.
const TrialKind = "recovery_restore"

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) itemLimit() int64 {
	if s.ItemLimit > 0 {
		return s.ItemLimit
	}
	return DefaultItemLimit
}

func (s *Service) totalLimit(ctx context.Context, hostID, storage string) int64 {
	limit := s.TotalLimit
	if limit <= 0 {
		limit = DefaultTotalLimit
	}
	if storage == StorageHost && hostID != "" && s.Free != nil {
		if free := s.Free(ctx, hostID); free >= 0 {
			if share := int64(float64(free) * FreeShare); share < limit {
				limit = share
			}
		}
	}
	return limit
}

// Register sets the handler of a kind.
func (s *Service) Register(kind Kind, handler Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handlers == nil {
		s.handlers = map[Kind]Handler{}
	}
	s.handlers[kind] = handler
}

func (s *Service) handler(kind Kind) (Handler, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	handler, ok := s.handlers[kind]
	return handler, ok
}

// Ticket is a point taken before a delete; Done keeps or drops it.
type Ticket struct {
	service *Service
	ctx     context.Context
	point   *Point
}

// PointID is the point's ID ("" when the delete keeps none).
func (t *Ticket) PointID() string {
	if t == nil || t.point == nil {
		return ""
	}
	return t.point.ID
}

// Done is called with the delete's outcome: a delete that failed leaves
// nothing behind.
func (t *Ticket) Done(deleteErr error) {
	if t == nil || t.service == nil || t.point == nil {
		return
	}
	s, ctx := t.service, context.WithoutCancel(t.ctx)
	if deleteErr != nil {
		s.drop(ctx, *t.point)
		return
	}
	t.point.State = StateKept
	if err := s.Store.Update(ctx, *t.point); err != nil {
		log.Printf("recovery: keep %s: %v", t.point.ID, err)
	}
	collect(t.ctx, t.point.ID)
	s.record(ctx, hosts.User{ID: t.point.ActorID}, t.point.Actor, "recovery.point_kept", *t.point, "success", fmt.Sprintf("point %s, %d bytes, until %s", t.point.ID, t.point.Size, t.point.ExpiresAt.Format(time.DateOnly)))
}

func (s *Service) drop(ctx context.Context, point Point) {
	if handler, ok := s.handler(point.Kind); ok && point.Storage == StorageHost {
		if err := handler.Discard(ctx, point); err != nil {
			log.Printf("recovery: discard %s: %v", point.ID, err)
		}
	}
	_ = s.Store.Delete(ctx, point.ID)
}

// Protect keeps a recovery point before a delete. It returns
// *UnprotectedError when none can be kept and the user did not type the
// object's name; with the name typed it returns an empty ticket. A nil
// service protects nothing.
func (s *Service) Protect(ctx context.Context, user hosts.User, username string, capture Capture) (*Ticket, error) {
	if s == nil || s.Store == nil || capture.Take == nil || skipped(ctx) {
		return &Ticket{}, nil
	}
	if capture.Storage == "" {
		capture.Storage = StoragePanel
	}
	unprotected := func(reason, detail string, size, limit int64) (*Ticket, error) {
		if err := s.refuse(ctx, user, username, capture, reason, detail, size, limit); err != nil {
			return nil, err
		}
		return &Ticket{}, nil
	}
	item := s.itemLimit()
	if skip, err := s.admit(ctx, user, username, capture); err != nil || skip {
		if err != nil {
			return nil, err
		}
		return &Ticket{}, nil
	}
	taken, err := capture.Take(ctx)
	if errors.Is(err, ErrNothing) {
		return &Ticket{}, nil
	}
	if err != nil {
		return unprotected("capture_failed", err.Error(), capture.Estimate, item)
	}
	now := s.now()
	point := Point{ID: newID(), HostID: capture.HostID, ClusterID: capture.ClusterID, Kind: capture.Kind, Object: capture.Object, Label: capture.Label,
		Source: sourceOf(ctx), ActorID: user.ID, Actor: username, Storage: capture.Storage, Location: taken.Location, Size: taken.Size,
		Manifest: taken.Manifest, Meta: taken.Meta, State: StatePending, CreatedAt: now, ExpiresAt: now.Add(Retention(capture.Kind))}
	if point.Label == "" {
		point.Label = taken.Meta["label"]
	}
	if point.Label == "" {
		point.Label = point.Object
	}
	if point.Size <= 0 {
		point.Size = int64(len(taken.Payload))
	}
	if point.Size > item {
		s.drop(ctx, point)
		return unprotected("item_limit", "", point.Size, item)
	}
	payload := ""
	if len(taken.Payload) > 0 {
		payload = base64.StdEncoding.EncodeToString(taken.Payload)
		if s.Seal != nil {
			sealed, sealErr := s.Seal(payload)
			if sealErr != nil {
				s.drop(ctx, point)
				return unprotected("capture_failed", "the recovery point could not be encrypted", point.Size, item)
			}
			payload, point.Encrypted = sealed, true
		}
	}
	if err := s.Store.Add(ctx, point, payload); err != nil {
		s.drop(ctx, point)
		return unprotected("capture_failed", "the recovery point could not be recorded", point.Size, item)
	}
	return &Ticket{service: s, ctx: ctx, point: &point}, nil
}

// Keep records a point that the delete itself made (the file recycle bin
// moves the path there), already kept.
func (s *Service) Keep(ctx context.Context, user hosts.User, username string, point Point) (Point, error) {
	if s == nil || s.Store == nil {
		return Point{}, ErrUnavailable
	}
	now := s.now()
	if point.ID == "" {
		point.ID = newID()
	}
	if point.Label == "" {
		point.Label = point.Object
	}
	if point.CreatedAt.IsZero() {
		point.CreatedAt = now
	}
	point.Source, point.ActorID, point.Actor = sourceOf(ctx), user.ID, username
	point.State, point.ExpiresAt = StateKept, point.CreatedAt.Add(Retention(point.Kind))
	if err := s.Store.Add(ctx, point, ""); err != nil {
		return Point{}, err
	}
	collect(ctx, point.ID)
	s.record(ctx, user, username, "recovery.point_kept", point, "success", fmt.Sprintf("point %s, %d bytes, until %s", point.ID, point.Size, point.ExpiresAt.Format(time.DateOnly)))
	return point, nil
}

// KeepData records a panel-side point from content the caller already has
// (a K8s hourly export turned into a recovery point), encrypted with the
// panel key like any other.
func (s *Service) KeepData(ctx context.Context, user hosts.User, username string, point Point, data []byte) (Point, error) {
	if s == nil || s.Store == nil {
		return Point{}, ErrUnavailable
	}
	if len(data) == 0 {
		return Point{}, fmt.Errorf("%w: nothing to keep", ErrInvalid)
	}
	if int64(len(data)) > s.itemLimit() {
		return Point{}, fmt.Errorf("%w: larger than the recycle bin keeps", ErrInvalid)
	}
	now := s.now()
	point.ID, point.Storage, point.Size = newID(), StoragePanel, int64(len(data))
	if point.Label == "" {
		point.Label = point.Object
	}
	if point.CreatedAt.IsZero() {
		point.CreatedAt = now
	}
	point.Source, point.ActorID, point.Actor = sourceOf(ctx), user.ID, username
	point.State, point.ExpiresAt = StateKept, now.Add(Retention(point.Kind))
	payload := base64.StdEncoding.EncodeToString(data)
	if s.Seal != nil {
		sealed, err := s.Seal(payload)
		if err != nil {
			return Point{}, errors.New("the recovery point could not be encrypted")
		}
		payload, point.Encrypted = sealed, true
	}
	if err := s.Store.Add(ctx, point, payload); err != nil {
		return Point{}, err
	}
	s.record(ctx, user, username, "recovery.point_kept", point, "success", fmt.Sprintf("point %s, %d bytes, until %s", point.ID, point.Size, point.ExpiresAt.Format(time.DateOnly)))
	return point, nil
}

// Room asks for space for a point the caller keeps itself (the file
// recycle bin): it clears the oldest points when needed and returns
// *UnprotectedError when size cannot be kept, or nil with the name typed
// (then unprotected is true and nothing should be kept).
func (s *Service) Room(ctx context.Context, user hosts.User, username, hostID string, kind Kind, object string, size int64) (unprotected bool, err error) {
	if s == nil || s.Store == nil || skipped(ctx) {
		return false, nil
	}
	return s.admit(ctx, user, username, Capture{HostID: hostID, Kind: kind, Object: object, Storage: StorageHost, Estimate: size})
}

// admit checks a capture's estimate against the limits and clears the
// oldest points to make room. skip means: keep no point, the user typed
// the name.
func (s *Service) admit(ctx context.Context, user hosts.User, username string, capture Capture) (skip bool, err error) {
	item := s.itemLimit()
	if capture.Estimate > item {
		return true, s.refuse(ctx, user, username, capture, "item_limit", "", capture.Estimate, item)
	}
	total := s.totalLimit(ctx, capture.HostID, capture.Storage)
	if capture.Estimate > total {
		return true, s.refuse(ctx, user, username, capture, "total_limit", "", capture.Estimate, total)
	}
	if capture.Estimate > 0 {
		s.makeRoom(ctx, capture.HostID, capture.Storage, capture.Estimate, total)
	}
	return false, nil
}

// refuse returns *UnprotectedError, or nil (and audits the unprotected
// delete) when the user typed the object's name.
func (s *Service) refuse(ctx context.Context, user hosts.User, username string, capture Capture, reason, detail string, size, limit int64) error {
	if Confirmed(ctx, capture.Object) {
		s.recordUnprotected(ctx, user, username, capture, reason)
		return nil
	}
	failure := &UnprotectedError{Kind: capture.Kind, Object: capture.Object, Size: size, Limit: limit, Reason: reason, Detail: detail}
	if s.LatestBackup != nil && capture.HostID != "" {
		if at, ok := s.LatestBackup(ctx, capture.HostID); ok {
			failure.LatestBackup = &at
		}
	}
	noteRefusal(ctx, failure)
	return failure
}

// makeRoom clears the oldest points of a host's storage until need fits
// under limit.
func (s *Service) makeRoom(ctx context.Context, hostID, storage string, need, limit int64) {
	points, err := s.Store.List(ctx, Filter{HostID: hostID})
	if err != nil {
		return
	}
	used := int64(0)
	var kept []Point
	for _, point := range points {
		if point.Storage != storage {
			continue
		}
		used += point.Size
		if point.State == StateKept {
			kept = append(kept, point)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].CreatedAt.Before(kept[j].CreatedAt) })
	for _, point := range kept {
		if used+need <= limit {
			return
		}
		if s.purge(ctx, point, "total_limit") == nil {
			used -= point.Size
		}
	}
}

// purge empties a point and keeps its record (state purged) for the log.
func (s *Service) purge(ctx context.Context, point Point, why string) error {
	if s.Held != nil && s.Held(point) {
		return ErrHeld
	}
	if handler, ok := s.handler(point.Kind); ok && point.Storage == StorageHost && point.Location != "" {
		if err := handler.Discard(ctx, point); err != nil {
			return err
		}
	}
	point.State = StatePurged
	if err := s.Store.Update(ctx, point); err != nil {
		return err
	}
	_ = s.Store.ClearPayload(ctx, point.ID)
	s.record(ctx, hosts.User{ID: "system", Role: "system"}, "system", "recovery.purge", point, "success", "point "+point.ID+" emptied: "+why)
	return nil
}

// Expire empties the points past their retention and drops pending
// points a crash left behind. It returns how many were emptied.
func (s *Service) Expire(ctx context.Context) int {
	if s == nil || s.Store == nil {
		return 0
	}
	now := s.now()
	count := 0
	expired, err := s.Store.List(ctx, Filter{AnyHost: true, States: []string{StateKept, StateRestored}, ExpiredBy: now})
	if err == nil {
		for _, point := range expired {
			if point.Restore != nil && point.Restore.TrialID != "" && s.Trials != nil {
				if item, err := s.Trials.Get(ctx, point.Restore.TrialID); err == nil && item.State.Open() {
					continue
				}
			}
			if s.purge(ctx, point, "expired") == nil {
				count++
			}
		}
	}
	stale, err := s.Store.List(ctx, Filter{AnyHost: true, States: []string{StatePending}})
	if err == nil {
		for _, point := range stale {
			if now.Sub(point.CreatedAt) > 24*time.Hour {
				s.drop(ctx, point)
			}
		}
	}
	return count
}

// Run empties expired points every hour until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
		if n := s.Expire(runCtx); n > 0 {
			log.Printf("recycle bin: emptied %d expired recovery points", n)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Forget drops the points of hosts that no longer exist.
func (s *Service) Forget(ctx context.Context, keep map[string]bool) {
	if s == nil || s.Store == nil {
		return
	}
	points, err := s.Store.List(ctx, Filter{AnyHost: true, States: []string{StatePending, StateKept, StateRestored, StatePurged}})
	if err != nil {
		return
	}
	for _, point := range points {
		if point.HostID != "" && !keep[point.HostID] {
			_ = s.Store.Delete(ctx, point.ID)
		}
	}
}

// authorize checks the caller may see (need view) or restore (need
// operate) a point: host points by host level, cluster and panel points
// are admin's.
func (s *Service) authorize(user hosts.User, point Point, need hosts.Level) error {
	if point.HostID == "" || point.ClusterID != "" {
		if !strings.EqualFold(user.Role, "admin") {
			return ErrDenied
		}
		return nil
	}
	if s.Hosts == nil {
		return ErrUnavailable
	}
	if _, err := s.Hosts.AuthorizeLevel(user, point.HostID, need); err != nil {
		return ErrDenied
	}
	return nil
}

// Usage is the recycle bin's use of a host.
type Usage struct {
	Used       int64 `json:"used"`
	Limit      int64 `json:"limit"`
	ItemLimit  int64 `json:"itemLimit"`
	PanelUsed  int64 `json:"panelUsed"`
	PanelLimit int64 `json:"panelLimit"`
}

// List returns the points a user can see: one host's, or with hostID ""
// the panel's and clusters' (admin only).
func (s *Service) List(ctx context.Context, user hosts.User, hostID string, kind Kind) ([]Point, Usage, error) {
	if s == nil || s.Store == nil {
		return nil, Usage{}, ErrUnavailable
	}
	usage := Usage{ItemLimit: s.itemLimit()}
	if hostID != "" {
		if s.Hosts == nil {
			return nil, usage, ErrUnavailable
		}
		if _, err := s.Hosts.AuthorizeLevel(user, hostID, hosts.LevelView); err != nil {
			return nil, usage, ErrDenied
		}
	} else if !strings.EqualFold(user.Role, "admin") {
		return nil, usage, ErrDenied
	}
	points, err := s.Store.List(ctx, Filter{HostID: hostID, Kind: kind, Limit: 1000})
	if err != nil {
		return nil, usage, err
	}
	for _, point := range points {
		if point.State == StatePending {
			continue
		}
		if point.Storage == StorageHost {
			usage.Used += point.Size
		} else {
			usage.PanelUsed += point.Size
		}
	}
	usage.Limit = s.totalLimit(ctx, hostID, StorageHost)
	usage.PanelLimit = s.totalLimit(ctx, "", StoragePanel)
	visible := []Point{}
	for _, point := range points {
		if point.State != StatePending {
			visible = append(visible, point)
		}
	}
	return visible, usage, nil
}

func (s *Service) load(ctx context.Context, user hosts.User, id string, need hosts.Level) (Point, Handler, []byte, error) {
	if s == nil || s.Store == nil {
		return Point{}, nil, nil, ErrUnavailable
	}
	point, err := s.Store.Get(ctx, id)
	if err != nil {
		return Point{}, nil, nil, err
	}
	if err := s.authorize(user, point, need); err != nil {
		return Point{}, nil, nil, err
	}
	handler, ok := s.handler(point.Kind)
	if !ok {
		return point, nil, nil, ErrUnsupported
	}
	payload, err := s.payload(ctx, point)
	return point, handler, payload, err
}

func (s *Service) payload(ctx context.Context, point Point) ([]byte, error) {
	if point.Storage != StoragePanel || point.State == StatePurged {
		return nil, nil
	}
	stored, err := s.Store.Payload(ctx, point.ID)
	if err != nil || stored == "" {
		return nil, err
	}
	if point.Encrypted {
		if s.Open == nil {
			return nil, errors.New("the panel key is unavailable")
		}
		if stored, err = s.Open(stored); err != nil {
			return nil, errors.New("the recovery point could not be decrypted")
		}
	}
	return base64.StdEncoding.DecodeString(stored)
}

// Get returns one point the caller can see.
func (s *Service) Get(ctx context.Context, user hosts.User, id string) (Point, error) {
	if s == nil || s.Store == nil {
		return Point{}, ErrUnavailable
	}
	point, err := s.Store.Get(ctx, id)
	if err != nil {
		return Point{}, err
	}
	return point, s.authorize(user, point, hosts.LevelView)
}

// Preview shows what restoring a point would do. Opening a point is
// audited: its content can hold secrets.
func (s *Service) Preview(ctx context.Context, user hosts.User, username, id string) (Preview, error) {
	point, handler, payload, err := s.load(ctx, user, id, hosts.LevelOperate)
	if err != nil {
		return Preview{}, err
	}
	if point.State != StateKept {
		return Preview{}, ErrGone
	}
	preview, err := handler.Preview(ctx, user, point, payload)
	if err != nil {
		return Preview{}, err
	}
	preview.Point = point
	if len(preview.Modes) == 0 {
		preview.Modes = []string{ModeAuto, ModeSide, ModeOverwrite}
	}
	if preview.DefaultMode == "" {
		preview.DefaultMode = ModeAuto
	}
	// The conflict count is the items that exist now (handlers may have
	// counted them already, so count again rather than add).
	conflicts := 0
	for _, item := range preview.Items {
		if item.State == "exists" {
			conflicts++
		}
	}
	if len(preview.Items) > 0 {
		preview.Conflicts = conflicts
	}
	s.record(ctx, user, username, "recovery.preview", point, "success", "point "+point.ID)
	return preview, nil
}

// Restore puts a point back as an L2 change on trial: the restore can be
// reverted from the duty card or the trial list. The restore is audited
// and linked to the delete by the point ID.
func (s *Service) Restore(ctx context.Context, user hosts.User, username, id string, options Options) (Point, error) {
	if strings.EqualFold(user.Role, "readonly") {
		return Point{}, ErrDenied
	}
	switch options.Mode {
	case "":
		options.Mode = ModeAuto
	case ModeAuto, ModeSide, ModeOverwrite:
	default:
		return Point{}, fmt.Errorf("%w: mode %q", ErrInvalid, options.Mode)
	}
	point, handler, payload, err := s.load(ctx, user, id, hosts.LevelOperate)
	if err != nil {
		return Point{}, err
	}
	if point.State != StateKept {
		return Point{}, ErrGone
	}
	trialID := ""
	if s.Trials != nil {
		actorKind := trial.ActorUser
		if sourceOf(ctx) == SourceAI {
			actorKind = trial.ActorAI
		}
		started, startErr := s.Trials.Start(ctx, trial.Begin{Kind: TrialKind, Target: trial.Target{HostID: point.HostID, ClusterID: point.ClusterID, Object: point.ID, Label: restoreLabel(point)}, ActorKind: actorKind, ActorID: user.ID})
		if startErr != nil {
			return Point{}, startErr
		}
		trialID = started.ID
	}
	restoration, err := handler.Restore(ctx, user, &point, payload, options)
	if err != nil {
		if trialID != "" {
			_ = s.Trials.Discard(context.WithoutCancel(ctx), trialID)
		}
		s.record(ctx, user, username, "recovery.restore", point, "failed", "point "+point.ID+": "+err.Error())
		return Point{}, err
	}
	restoration.By, restoration.At, restoration.TrialID = firstNonEmpty(username, user.ID), s.now(), trialID
	if restoration.Mode == "" {
		restoration.Mode = options.Mode
	}
	point.State, point.Restore = StateRestored, &restoration
	if err := s.Store.Update(context.WithoutCancel(ctx), point); err != nil {
		log.Printf("recovery: record restore of %s: %v", point.ID, err)
	}
	verified := "verified"
	if !restoration.Verified {
		verified = "NOT verified"
	}
	message := fmt.Sprintf("point %s restored (%s) to %s, %s", point.ID, restoration.Mode, restoration.Target, verified)
	if restoration.Detail != "" {
		message += ": " + restoration.Detail
	}
	s.record(ctx, user, username, "recovery.restore", point, "success", message)
	return point, nil
}

func restoreLabel(point Point) string {
	return "恢复 / Restore " + string(point.Kind) + " " + point.Label
}

// revert undoes a restore: the trial's Restore.
func (s *Service) revert(ctx context.Context, id string) error {
	point, err := s.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if point.State != StateRestored || point.Restore == nil {
		return ErrGone
	}
	handler, ok := s.handler(point.Kind)
	if !ok {
		return ErrUnsupported
	}
	system := hosts.User{ID: "system", Role: "admin"}
	if err := handler.Revert(ctx, system, &point, *point.Restore); err != nil {
		s.record(ctx, system, "system", "recovery.restore_revert", point, "failed", "point "+point.ID+": "+err.Error())
		return err
	}
	point.Restore.Reverted = true
	point.State = StateKept
	if err := s.Store.Update(ctx, point); err != nil {
		return err
	}
	s.record(ctx, system, "system", "recovery.restore_revert", point, "success", "point "+point.ID+" back in the recycle bin")
	return nil
}

// Purge empties a point by hand.
func (s *Service) Purge(ctx context.Context, user hosts.User, username, id string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	point, err := s.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.authorize(user, point, hosts.LevelManage); err != nil {
		return err
	}
	if point.State == StatePurged {
		return ErrGone
	}
	if point.Restore != nil && point.Restore.TrialID != "" && s.Trials != nil && point.State == StateRestored {
		if item, err := s.Trials.Get(ctx, point.Restore.TrialID); err == nil && item.State.Open() {
			return fmt.Errorf("%w: the restore is still on trial; keep or revert it first", ErrInvalid)
		}
	}
	if err := s.purge(ctx, point, "emptied by "+firstNonEmpty(username, user.ID)); err != nil {
		return err
	}
	s.record(ctx, user, username, "recovery.purge", point, "success", "point "+point.ID+" emptied by hand")
	return nil
}

func (s *Service) record(ctx context.Context, user hosts.User, username, action string, point Point, outcome, message string) {
	if s == nil || s.Audit == nil {
		return
	}
	target := string(point.Kind) + ":" + point.Object
	if point.ClusterID != "" {
		target = "cluster " + point.ClusterID + " " + target
	}
	if point.Source == SourceAI && action == "recovery.point_kept" {
		message += " (deleted by the AI assistant)"
	}
	audit.RecordBestEffort(context.WithoutCancel(ctx), s.Audit, audit.Event{UserID: user.ID, Username: username, Role: user.Role, Action: action, HostID: point.HostID, Target: target, Outcome: outcome, Message: message})
}

func (s *Service) recordUnprotected(ctx context.Context, user hosts.User, username string, capture Capture, reason string) {
	s.record(ctx, user, username, "recovery.unprotected_delete", Point{HostID: capture.HostID, ClusterID: capture.ClusterID, Kind: capture.Kind, Object: capture.Object}, "success", "deleted without a recovery point ("+reason+"); the name was typed to confirm")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// Trialable puts restores on trial (design F2).
type Trialable struct{ Service *Service }

func (t Trialable) Kind() string { return TrialKind }

// Capture: the point itself is how things were; the ref is its ID.
func (t Trialable) Capture(_ context.Context, target trial.Target) (string, error) {
	return target.Object, nil
}

func (t Trialable) Restore(ctx context.Context, _ trial.Target, ref string) error {
	return t.Service.revert(ctx, ref)
}

func (t Trialable) Signals(target trial.Target, ref string) healthwatch.Spec {
	spec := healthwatch.Spec{Target: healthwatch.Target{Kind: "host", HostID: target.HostID, ClusterID: target.ClusterID, Object: target.Object}}
	if point, err := t.Service.Store.Get(context.Background(), ref); err == nil {
		if handler, ok := t.Service.handler(point.Kind); ok {
			if signaller, ok := handler.(Signaller); ok {
				spec.Signals = signaller.Signals(point)
			}
		}
	}
	return spec
}

func (t Trialable) CutsConnection() bool { return false }
