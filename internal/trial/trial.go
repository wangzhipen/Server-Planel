// Package trial runs a change on probation (design F2): the panel saves how
// things were, the change is made, and for the next few minutes healthwatch
// compares the object with itself before the change. Worse means it is put
// back by itself; steady means it is kept; no data means a person decides.
//
// State lives in the database, so a panel restart in the middle of a trial
// carries on and judges on time. A change that can cut the panel off from
// the host (firewall, SSH, network) cannot be timed here: those use the
// host-side timer (later batch) and are refused by Begin.
package trial

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
)

// State of a trial.
type State string

const (
	Watching     State = "watching"
	Kept         State = "kept"
	Reverted     State = "reverted"
	RevertFailed State = "revert_failed"
	Undecided    State = "undecided"
)

// Open reports whether the trial still waits for something.
func (s State) Open() bool { return s == Watching || s == Undecided || s == RevertFailed }

// Who started it.
const (
	ActorUser   = "user"
	ActorAI     = "ai"
	ActorPolicy = "policy"
)

// Defaults and bounds for the watch length.
const (
	DefaultMinutes = 10
	MaxMinutes     = 60
)

var (
	ErrNotFound      = errors.New("trial not found")
	ErrUnknownKind   = errors.New("this kind of change cannot be put on trial")
	ErrBusy          = errors.New("this object already has a change on trial; keep or revert it first")
	ErrHostSide      = errors.New("this change can cut the panel off from the host and needs the host-side timer")
	ErrNotOpen       = errors.New("this trial has already finished")
	ErrNothingToKeep = errors.New("only a trial that is watching or waiting for you can be kept")
)

// Target is the object a change touches.
type Target struct {
	HostID    string `json:"hostId,omitempty"`
	ClusterID string `json:"clusterId,omitempty"`
	Object    string `json:"object"`
	// Label is how people name the object ("Nginx", a unit, a file); it
	// is shown on the duty card. Object when empty.
	Label string `json:"label,omitempty"`
	// Service is the systemd service a file belongs to, when known: it is
	// reloaded after a revert and watched meanwhile (Capture keeps it).
	Service string `json:"service,omitempty"`
}

// Trialable is one kind of change that can be put on trial.
type Trialable interface {
	Kind() string
	// Capture saves how the object is now; the returned reference is what
	// Restore needs (a backup path, an image digest, an object revision).
	Capture(ctx context.Context, target Target) (string, error)
	Restore(ctx context.Context, target Target, ref string) error
	// Signals is what to watch after the change; ref is what Capture
	// returned (a service already down before the change is not watched).
	Signals(target Target, ref string) healthwatch.Spec
	// CutsConnection: the change can cut the panel off from the host.
	CutsConnection() bool
}

// Registry holds the kinds of change that can be put on trial.
type Registry struct {
	mu    sync.RWMutex
	kinds map[string]Trialable
}

func (r *Registry) Register(trialable Trialable) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kinds == nil {
		r.kinds = map[string]Trialable{}
	}
	r.kinds[trialable.Kind()] = trialable
}

func (r *Registry) Get(kind string) (Trialable, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	trialable, ok := r.kinds[kind]
	return trialable, ok
}

// Kinds lists the registered kinds, sorted.
func (r *Registry) Kinds() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.kinds))
	for kind := range r.kinds {
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}

// Trial is one change on probation.
type Trial struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	HostID    string    `json:"hostId,omitempty"`
	ClusterID string    `json:"clusterId,omitempty"`
	Object    string    `json:"object"`
	Label     string    `json:"label,omitempty"`
	ActorKind string    `json:"actorKind"`
	ActorID   string    `json:"actorId"`
	StartedAt time.Time `json:"startedAt"`
	EndsAt    time.Time `json:"endsAt"`
	State     State     `json:"state"`
	// RestoreRef is what Capture returned; never shown in the page.
	RestoreRef    string           `json:"-"`
	BaselineFrom  time.Time        `json:"baselineFrom"`
	VerdictReason string           `json:"verdictReason,omitempty"`
	ReasonEN      string           `json:"verdictReasonEn,omitempty"`
	TaskID        string           `json:"taskId,omitempty"`
	Spec          healthwatch.Spec `json:"spec"`
	DecidedAt     *time.Time       `json:"decidedAt,omitempty"`
	DecidedBy     string           `json:"decidedBy,omitempty"`
}

func (t Trial) target() Target {
	return Target{HostID: t.HostID, ClusterID: t.ClusterID, Object: t.Object, Label: t.Label}
}

func (t Trial) sameObject(other Trial) bool {
	return t.Kind == other.Kind && t.HostID == other.HostID && t.ClusterID == other.ClusterID && t.Object == other.Object
}

// Filter narrows a listing.
type Filter struct {
	HostID string
	Open   bool // only watching, undecided and revert_failed
	Since  time.Time
	Limit  int
}

// Store keeps trials.
type Store interface {
	Create(ctx context.Context, trial Trial) error
	Get(ctx context.Context, id string) (Trial, error)
	Update(ctx context.Context, trial Trial) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, filter Filter) ([]Trial, error)
}

// Begin asks for a trial: the caller makes the change after it returns.
type Begin struct {
	Kind      string
	Target    Target
	ActorKind string
	ActorID   string
	Minutes   int
	TaskID    string
}

// Service starts, watches and finishes trials.
type Service struct {
	Store    Store
	Registry *Registry
	Reader   healthwatch.Reader
	// Online reports whether the host can be reached now; nil means yes.
	Online func(ctx context.Context, hostID string) bool
	// Changed is told after every state change (to refresh the duty card,
	// write the audit log and notify).
	Changed func(ctx context.Context, trial Trial)
	Now     func() time.Time

	mu sync.Mutex
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Start captures the object and records a watching trial. If making the
// change then fails, the caller calls Discard.
func (s *Service) Start(ctx context.Context, request Begin) (Trial, error) {
	trialable, ok := s.Registry.Get(request.Kind)
	if !ok {
		return Trial{}, ErrUnknownKind
	}
	if trialable.CutsConnection() {
		return Trial{}, ErrHostSide
	}
	minutes := request.Minutes
	if minutes <= 0 {
		minutes = DefaultMinutes
	}
	if minutes > MaxMinutes {
		minutes = MaxMinutes
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate := Trial{Kind: request.Kind, HostID: request.Target.HostID, ClusterID: request.Target.ClusterID, Object: request.Target.Object}
	open, err := s.Store.List(ctx, Filter{HostID: request.Target.HostID, Open: true})
	if err != nil {
		return Trial{}, err
	}
	for _, existing := range open {
		if existing.sameObject(candidate) {
			return Trial{}, ErrBusy
		}
	}
	ref, err := trialable.Capture(ctx, request.Target)
	if err != nil {
		return Trial{}, err
	}
	spec := trialable.Signals(request.Target, ref)
	spec.Window = time.Duration(minutes) * time.Minute
	if spec.Baseline <= 0 {
		spec.Baseline = healthwatch.DefaultBaseline
	}
	now := s.now()
	candidate.ID = newID()
	candidate.Label = request.Target.Label
	if candidate.Label == "" {
		candidate.Label = request.Target.Object
	}
	candidate.ActorKind, candidate.ActorID = request.ActorKind, request.ActorID
	if candidate.ActorKind == "" {
		candidate.ActorKind = ActorUser
	}
	candidate.StartedAt, candidate.EndsAt = now, now.Add(spec.Window)
	candidate.BaselineFrom = now.Add(-spec.Baseline)
	candidate.State, candidate.RestoreRef, candidate.TaskID, candidate.Spec = Watching, ref, request.TaskID, spec
	if err := s.Store.Create(ctx, candidate); err != nil {
		return Trial{}, err
	}
	s.changed(ctx, candidate)
	return candidate, nil
}

// KindHostTimed is a change the host timed itself (firewall, SSH,
// network): confirmed from a new session or restored by the host.
const KindHostTimed = "host_timed"

// Record stores a host-timed change, already finished, so it shows with
// the other trials.
func (s *Service) Record(ctx context.Context, hostID, object string, kept bool, reason, reasonEN string) (Trial, error) {
	now := s.now()
	state := Kept
	if !kept {
		state = Reverted
	}
	record := Trial{ID: newID(), Kind: KindHostTimed, HostID: hostID, Object: object, Label: object, ActorKind: ActorUser, StartedAt: now, EndsAt: now, State: state, BaselineFrom: now, VerdictReason: reason, ReasonEN: reasonEN, DecidedAt: &now, DecidedBy: "system"}
	if err := s.Store.Create(ctx, record); err != nil {
		return Trial{}, err
	}
	s.changed(ctx, record)
	return record, nil
}

// Discard drops a trial whose change was never made.
func (s *Service) Discard(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Store.Delete(ctx, id)
}

// ActiveFor returns the open trial on an object, if any (so automatic
// fixes only suggest, never act, on an object on trial).
func (s *Service) ActiveFor(ctx context.Context, kind string, target Target) (Trial, bool) {
	open, err := s.Store.List(ctx, Filter{HostID: target.HostID, Open: true})
	if err != nil {
		return Trial{}, false
	}
	probe := Trial{Kind: kind, HostID: target.HostID, ClusterID: target.ClusterID, Object: target.Object}
	for _, existing := range open {
		if existing.sameObject(probe) {
			return existing, true
		}
	}
	return Trial{}, false
}

func (s *Service) List(ctx context.Context, filter Filter) ([]Trial, error) {
	return s.Store.List(ctx, filter)
}

func (s *Service) Get(ctx context.Context, id string) (Trial, error) {
	return s.Store.Get(ctx, id)
}

// Keep ends a trial early (or settles an undecided one) as kept.
func (s *Service) Keep(ctx context.Context, id, by string) (Trial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trial, err := s.Store.Get(ctx, id)
	if err != nil {
		return Trial{}, err
	}
	if trial.State != Watching && trial.State != Undecided {
		return trial, ErrNothingToKeep
	}
	reason, reasonEN := "手动转正", "Kept by hand"
	if trial.VerdictReason != "" {
		reason, reasonEN = trial.VerdictReason+"；手动转正", trial.ReasonEN+"; kept by hand"
	}
	return s.finish(ctx, trial, Kept, reason, reasonEN, by)
}

// Revert puts the object back now. A kept trial can be reverted too while
// its saved copy is there.
func (s *Service) Revert(ctx context.Context, id, by string) (Trial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trial, err := s.Store.Get(ctx, id)
	if err != nil {
		return Trial{}, err
	}
	if trial.State == Reverted {
		return trial, ErrNotOpen
	}
	if trial.Kind == KindHostTimed {
		return trial, ErrHostSide
	}
	return s.revert(ctx, trial, "手动退回", "Reverted by hand", by)
}

// RevertWith reverts now with a stated reason (a change that failed to
// take effect is reverted by the code that made it).
func (s *Service) RevertWith(ctx context.Context, id, reason, reasonEN, by string) (Trial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trial, err := s.Store.Get(ctx, id)
	if err != nil {
		return Trial{}, err
	}
	if trial.State == Reverted {
		return trial, ErrNotOpen
	}
	if trial.Kind == KindHostTimed {
		return trial, ErrHostSide
	}
	return s.revert(ctx, trial, reason, reasonEN, by)
}

func (s *Service) revert(ctx context.Context, trial Trial, reason, reasonEN, by string) (Trial, error) {
	trialable, ok := s.Registry.Get(trial.Kind)
	if !ok {
		return s.finish(ctx, trial, RevertFailed, reason+"；这类改动已无法退回", reasonEN+"; this kind of change can no longer be reverted", by)
	}
	if s.Online != nil && trial.HostID != "" && !s.Online(ctx, trial.HostID) {
		return trial, errors.New("the host is offline; revert it once it is back")
	}
	if err := trialable.Restore(ctx, trial.target(), trial.RestoreRef); err != nil {
		finished, saveErr := s.finish(ctx, trial, RevertFailed, reason+"；退回失败："+err.Error(), reasonEN+"; revert failed: "+err.Error(), by)
		if saveErr != nil {
			return finished, saveErr
		}
		return finished, err
	}
	return s.finish(ctx, trial, Reverted, reason, reasonEN, by)
}

func (s *Service) finish(ctx context.Context, trial Trial, state State, reason, reasonEN, by string) (Trial, error) {
	now := s.now()
	trial.State, trial.VerdictReason, trial.ReasonEN = state, reason, reasonEN
	trial.DecidedAt, trial.DecidedBy = &now, by
	if err := s.Store.Update(ctx, trial); err != nil {
		return trial, err
	}
	s.changed(ctx, trial)
	return trial, nil
}

func (s *Service) changed(ctx context.Context, trial Trial) {
	if s.Changed != nil {
		s.Changed(ctx, trial)
	}
}

// Tick judges every watching trial once. Worse at any point reverts it at
// once; at the end steady keeps it, and no data or an offline host leaves
// it for a person.
func (s *Service) Tick(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	open, err := s.Store.List(ctx, Filter{Open: true})
	if err != nil {
		return err
	}
	now := s.now()
	var firstErr error
	for _, trial := range open {
		if trial.State != Watching {
			continue
		}
		err = nil
		ended := !now.Before(trial.EndsAt)
		online := s.Online == nil || trial.HostID == "" || s.Online(ctx, trial.HostID)
		if !online {
			if ended {
				_, err = s.finish(ctx, trial, Undecided, "试用期内主机离线，无法判断，也无法自动退回；上线后可一键退回", "The host went offline during the trial, so it could not be judged or reverted; revert it once it is back", "system")
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		verdict := healthwatch.Observe(ctx, trial.Spec, s.Reader, trial.StartedAt, now)
		switch {
		case verdict.State == healthwatch.Worse:
			_, err = s.revert(ctx, trial, verdict.Reason+"，已自动退回", verdict.ReasonEN+"; reverted automatically", "system")
		case !ended:
			// Keep the latest reason so the card can show how it is going.
			if trial.VerdictReason != verdict.Reason {
				trial.VerdictReason, trial.ReasonEN = verdict.Reason, verdict.ReasonEN
				err = s.Store.Update(ctx, trial)
			}
		case verdict.State == healthwatch.Steady:
			_, err = s.finish(ctx, trial, Kept, verdict.Reason+"，已自动转正", verdict.ReasonEN+"; kept automatically", "system")
		default:
			_, err = s.finish(ctx, trial, Undecided, verdict.Reason, verdict.ReasonEN, "system")
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Run ticks until ctx ends. Trials already in the store are picked up on
// the first tick, which is how a restart carries on.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 30 * time.Second
	}
	_ = s.Tick(ctx)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.Tick(ctx)
		}
	}
}

func newID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return "trial-" + hex.EncodeToString(buffer)
}
