// Package audit stores a small operator activity history; secret values are
// masked before they are stored.
package audit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrInvalidEvent = errors.New("audit event is invalid")
var ErrInvalidRetention = errors.New("audit retention is invalid")

type Event struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	Username    string     `json:"username"`
	Role        string     `json:"role"`
	Action      string     `json:"action"`
	HostID      string     `json:"hostId,omitempty"`
	Target      string     `json:"target,omitempty"`
	Outcome     string     `json:"outcome"`
	Message     string     `json:"message,omitempty"`
	ProviderID  string     `json:"providerId,omitempty"`
	Model       string     `json:"model,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

type Filter struct {
	UserID, HostID, Action, Outcome string
	// ExcludeAction hides one high-volume action (e.g. per-request gateway
	// audit rows) so operator-facing views are not drowned out.
	ExcludeAction string
	// Since/Until bound created_at; Category is a key of Categories; Query
	// matches action, target, message or username; IncludeSystem also
	// returns the high-volume records systemNoise lists.
	Since, Until  time.Time
	Category      string
	Query         string
	IncludeSystem bool
	// Sensitive keeps only actions matching SensitivePatterns.
	Sensitive     bool
	Limit, Offset int
}

type Store interface {
	Record(context.Context, Event) error
	List(context.Context, Filter) ([]Event, error)
	Summary(context.Context, Filter) (Summary, error)
}

type RetentionReport struct {
	Cutoff     time.Time  `json:"cutoff"`
	Oldest     *time.Time `json:"oldestRecord,omitempty"`
	Candidates int        `json:"candidates"`
	Deleted    int        `json:"deleted"`
}

type RetentionStatus struct {
	LastRunAt  time.Time
	Candidates int
	Deleted    int
	LastError  string
}

type retentionStore interface {
	Prune(context.Context, time.Time, int, bool) (RetentionReport, error)
}

// Recorder is the narrow audit dependency used at transport boundaries.
type Recorder interface {
	Record(context.Context, Event) error
}

// RecordBestEffort keeps audit persistence from changing the outcome of a
// successful user operation. The Event validation still lives in Service.
func RecordBestEffort(ctx context.Context, recorder Recorder, event Event) {
	if recorder != nil {
		_ = recorder.Record(ctx, event)
	}
}

type Service struct {
	// HoldFrom is the earliest moment a legal hold covers (zero for none);
	// retention never removes records from then on (LA5).
	HoldFrom   func() time.Time
	store      Store
	metricsMu  sync.RWMutex
	lastRunAt  time.Time
	lastReport RetentionReport
	lastRunErr string
}

func NewService(store Store) *Service { return &Service{store: store} }

// SetChainKey keys the hash chain (see ChainKey); call it before the first
// record.
func (s *Service) SetChainKey(key []byte) {
	if keyed, ok := s.store.(interface{ setChainKey([]byte) }); ok {
		keyed.setChainKey(key)
	}
}

// ErrNoChain means the store keeps no hash chain.
var ErrNoChain = errors.New("this audit store keeps no hash chain")

// Verify checks the audit hash chain from the retention anchor to the head.
func (s *Service) Verify(ctx context.Context) (Verification, error) {
	if s == nil || s.store == nil {
		return Verification{}, errors.New("audit service is not configured")
	}
	verifier, ok := s.store.(interface {
		Verify(context.Context) (Verification, error)
	})
	if !ok {
		return Verification{}, ErrNoChain
	}
	return verifier.Verify(ctx)
}

func (s *Service) Record(ctx context.Context, event Event) error {
	if s == nil || s.store == nil {
		return errors.New("audit service is not configured")
	}
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	// Planning is a first-class, non-terminal audit outcome used by the
	// server-owned AI Ops confirmation boundary. It must be persisted so a
	// plan can be traced without treating it as an executed mutation.
	outcome, ok := NormalizeOutcome(event.Outcome)
	if event.UserID == "" || strings.TrimSpace(event.Action) == "" || !ok {
		return ErrInvalidEvent
	}
	event.Outcome = outcome
	// Secret values are masked, not grounds for dropping the event: an
	// operation on a K8s Secret or a password reset must still be audited.
	event.Target = Redact(event.Target)
	event.Message = Redact(event.Message)
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	return s.store.Record(ctx, event)
}

// NormalizeOutcome maps an outcome to the stored set. Callers used several
// spellings ("failure", "succeeded", "timeout", "accepted"); rejecting them
// silently dropped those events, so they are folded into the canonical words.
// Failures are "failed", "denied" and "unverified"; "planned", "started" and
// "cancelled" are neither success nor failure.
func NormalizeOutcome(outcome string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "success", "succeeded", "ok":
		return "success", true
	case "failed", "failure", "error", "timeout", "failed_data_retained":
		return "failed", true
	case "denied", "rejected", "forbidden":
		return "denied", true
	case "unverified":
		return "unverified", true
	case "planned":
		return "planned", true
	case "started", "accepted", "running":
		return "started", true
	case "cancelled", "canceled":
		return "cancelled", true
	default:
		return "", false
	}
}

// FailedOutcomes are the outcomes counted and filtered as failures.
var FailedOutcomes = []string{"failed", "denied", "unverified"}

func (s *Service) List(ctx context.Context, filter Filter) ([]Event, error) {
	if s == nil || s.store == nil {
		return nil, errors.New("audit service is not configured")
	}
	if filter.Limit <= 0 || filter.Limit > 501 {
		filter.Limit = 100
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.store.List(ctx, filter)
}

// Prune is explicit and dry-run capable. Retention is never applied merely
// because a default setting exists; callers must provide a positive duration.
func (s *Service) Prune(ctx context.Context, keepFor time.Duration, batchSize int, dryRun bool) (RetentionReport, error) {
	if s == nil || s.store == nil {
		return RetentionReport{}, errors.New("audit service is not configured")
	}
	if keepFor <= 0 || keepFor > 10*365*24*time.Hour {
		return RetentionReport{}, ErrInvalidRetention
	}
	if batchSize <= 0 || batchSize > 1000 {
		batchSize = 100
	}
	store, ok := s.store.(retentionStore)
	if !ok {
		return RetentionReport{}, errors.New("audit retention is unavailable")
	}
	cutoff := time.Now().UTC().Add(-keepFor)
	if s.HoldFrom != nil {
		if from := s.HoldFrom(); !from.IsZero() && from.Before(cutoff) {
			cutoff = from
		}
	}
	report, err := store.Prune(ctx, cutoff, batchSize, dryRun)
	s.metricsMu.Lock()
	s.lastRunAt = time.Now().UTC()
	s.lastReport = report
	s.lastRunErr = ""
	if err != nil {
		s.lastRunErr = err.Error()
	}
	s.metricsMu.Unlock()
	return report, err
}

func (s *Service) RetentionStatus() RetentionStatus {
	if s == nil {
		return RetentionStatus{}
	}
	s.metricsMu.RLock()
	defer s.metricsMu.RUnlock()
	return RetentionStatus{LastRunAt: s.lastRunAt, Candidates: s.lastReport.Candidates, Deleted: s.lastReport.Deleted, LastError: s.lastRunErr}
}

type sqliteStore struct {
	database *sql.DB
	key      []byte
	dialect  chainDialect
}

func NewSQLiteStore(database *sql.DB) Store {
	return &sqliteStore{database: database, dialect: chainDialect{lock: &sync.Mutex{}}}
}

func (s *sqliteStore) setChainKey(key []byte) { s.key = key }

func (s *sqliteStore) Record(ctx context.Context, event Event) error {
	return recordChained(ctx, s.database, s.dialect, s.key, event)
}

func (s *sqliteStore) Verify(ctx context.Context) (Verification, error) {
	return verifyChain(ctx, s.database, s.dialect, s.key)
}

func (s *sqliteStore) List(ctx context.Context, filter Filter) ([]Event, error) {
	clauses, args := filter.conditions(sqliteTime)
	query := `SELECT id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,started_at,completed_at,created_at FROM audit_events WHERE 1=1` + clauses + " ORDER BY created_at DESC LIMIT ? OFFSET ?"
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Event{}
	for rows.Next() {
		var event Event
		var hostID, providerID, model, startedAt, completedAt sql.NullString
		var created string
		if err := rows.Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action, &hostID, &event.Target, &event.Outcome, &event.Message, &providerID, &model, &startedAt, &completedAt, &created); err != nil {
			return nil, err
		}
		event.HostID = hostID.String
		event.ProviderID = providerID.String
		event.Model = model.String
		if startedAt.Valid {
			parsed, parseErr := time.Parse(time.RFC3339Nano, startedAt.String)
			if parseErr != nil {
				return nil, parseErr
			}
			event.StartedAt = &parsed
		}
		if completedAt.Valid {
			parsed, parseErr := time.Parse(time.RFC3339Nano, completedAt.String)
			if parseErr != nil {
				return nil, parseErr
			}
			event.CompletedAt = &parsed
		}
		event.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

func (s *sqliteStore) Prune(ctx context.Context, cutoff time.Time, batchSize int, dryRun bool) (RetentionReport, error) {
	if s == nil || s.database == nil {
		return RetentionReport{}, errors.New("audit store is unavailable")
	}
	if batchSize <= 0 || batchSize > 1000 {
		batchSize = 100
	}
	cutoff = cutoff.UTC()
	cutoffValue := cutoff.Format(time.RFC3339Nano)
	var candidates int
	if err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE created_at < ?`, cutoffValue).Scan(&candidates); err != nil {
		return RetentionReport{}, err
	}
	var oldest sql.NullString
	if err := s.database.QueryRowContext(ctx, `SELECT MIN(created_at) FROM audit_events`).Scan(&oldest); err != nil {
		return RetentionReport{}, err
	}
	report := RetentionReport{Cutoff: cutoff, Candidates: candidates}
	if oldest.Valid && strings.TrimSpace(oldest.String) != "" {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, oldest.String); parseErr == nil {
			report.Oldest = &parsed
		}
	}
	if dryRun || candidates == 0 {
		return report, nil
	}
	deleted, err := pruneChained(ctx, s.database, s.dialect, cutoff, batchSize)
	report.Deleted = deleted
	return report, err
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

// excludedActions splits a comma-separated ExcludeAction (at most 10 names).
func excludedActions(value string) []string {
	out := []string{}
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" && len(out) < 10 {
			out = append(out, part)
		}
	}
	return out
}

func sqliteTime(value time.Time) any { return value.UTC().Format(time.RFC3339Nano) }

func (s *sqliteStore) Summary(ctx context.Context, filter Filter) (Summary, error) {
	clauses, args := filter.conditions(sqliteTime)
	var summary Summary
	err := s.database.QueryRowContext(ctx, summarySelect+clauses, args...).Scan(&summary.Total, &summary.Failed, &summary.Logins, &summary.Users, &summary.Hosts, &summary.Changes, &summary.Sensitive)
	return summary, err
}

// Summary counts the events a filter matches (paging is ignored).
func (s *Service) Summary(ctx context.Context, filter Filter) (Summary, error) {
	if s == nil || s.store == nil {
		return Summary{}, errors.New("audit service is not configured")
	}
	return s.store.Summary(ctx, filter)
}

// IsFailedOutcome reports whether a stored outcome counts as a failure.
func IsFailedOutcome(outcome string) bool {
	for _, failed := range FailedOutcomes {
		if outcome == failed {
			return true
		}
	}
	return false
}
