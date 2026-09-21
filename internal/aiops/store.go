package aiops

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound       = errors.New("AI Ops plan not found")
	ErrDenied         = errors.New("AI Ops plan access denied")
	ErrInvalidPlan    = errors.New("AI Ops plan is invalid")
	ErrExpired        = errors.New("AI Ops plan has expired")
	ErrConfirmation   = errors.New("AI Ops plan confirmation is required")
	ErrInvalidState   = errors.New("AI Ops plan state does not allow this operation")
	ErrReadiness      = errors.New("AI Ops module is not ready")
	ErrTargetRequired = errors.New("a write operation requires an explicit host target")
	ErrTaskAccepted   = errors.New("the task was accepted and must be cancelled explicitly")
	ErrVerification   = errors.New("AI Ops verification failed")
)

type Store interface {
	Create(context.Context, Plan) (Plan, error)
	Get(context.Context, string, string) (Plan, error)
	Save(context.Context, Plan) (Plan, error)
}

// ClaimStore atomically claims a write plan before any side effect starts.
// Production uses this CAS hook so two panel instances cannot consume the
// same confirmation concurrently. Test and in-memory stores may fall back to
// Save, but the PostgreSQL PlanStore always implements the compare-and-swap.
type ClaimStore interface {
	Claim(context.Context, string, string, int, Plan) (Plan, error)
}

// PlanStore stores the complete versioned plan as JSON while indexing owner,
// state and expiry. The production constructor receives the already-migrated
// PostgreSQL database/sql bridge; it never opens SQLite or applies DDL.
type PlanStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewPlanStore(db *sql.DB) *PlanStore { return &PlanStore{DB: db, Now: time.Now} }

// NewServiceWithPlanStore wires the V8 AI Ops plan store to the already
// migrated runtime database. Schema application belongs to panel-migrate, so
// startup cannot silently create or mutate production tables.
func NewServiceWithPlanStore(ctx context.Context, db *sql.DB, cfg Config) (*Service, error) {
	if db == nil {
		return nil, ErrInvalidPlan
	}
	_ = ctx
	cfg.Store = NewPlanStore(db)
	return NewService(cfg), nil
}

// EnsurePlanSchema is reserved for isolated migration/fixture setup. The
// production panel uses the versioned PostgreSQL migration and never calls it.
func EnsurePlanSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("AI Ops plan store is unavailable")
	}
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_execution_plans (
plan_id TEXT PRIMARY KEY,
user_id TEXT NOT NULL,
state TEXT NOT NULL,
version INTEGER NOT NULL,
digest TEXT NOT NULL,
expires_at TEXT NOT NULL,
payload TEXT NOT NULL,
created_at TEXT NOT NULL,
updated_at TEXT NOT NULL,
FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
); CREATE INDEX IF NOT EXISTS ai_execution_plans_user_updated ON ai_execution_plans(user_id, updated_at DESC); CREATE INDEX IF NOT EXISTS ai_execution_plans_expiry ON ai_execution_plans(expires_at);`)
	return err
}

func (s *PlanStore) Create(ctx context.Context, plan Plan) (Plan, error) {
	if s == nil || s.DB == nil {
		return Plan{}, ErrInvalidPlan
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO ai_execution_plans(plan_id,user_id,state,version,digest,expires_at,payload,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, plan.PlanID, plan.Goal.UserID, plan.State, plan.Version, plan.Digest, plan.ExpiresAt.UTC().Format(time.RFC3339Nano), string(data), plan.CreatedAt.UTC().Format(time.RFC3339Nano), plan.UpdatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *PlanStore) Get(ctx context.Context, userID, planID string) (Plan, error) {
	if s == nil || s.DB == nil {
		return Plan{}, ErrNotFound
	}
	var payload string
	if err := s.DB.QueryRowContext(ctx, `SELECT payload FROM ai_execution_plans WHERE plan_id=? AND user_id=?`, strings.TrimSpace(planID), strings.TrimSpace(userID)).Scan(&payload); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Plan{}, ErrNotFound
		}
		return Plan{}, err
	}
	var plan Plan
	if err := json.Unmarshal([]byte(payload), &plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *PlanStore) Save(ctx context.Context, plan Plan) (Plan, error) {
	if s == nil || s.DB == nil {
		return Plan{}, ErrNotFound
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, err
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE ai_execution_plans SET state=?,version=?,digest=?,expires_at=?,payload=?,updated_at=? WHERE plan_id=? AND user_id=?`, plan.State, plan.Version, plan.Digest, plan.ExpiresAt.UTC().Format(time.RFC3339Nano), string(data), plan.UpdatedAt.UTC().Format(time.RFC3339Nano), plan.PlanID, plan.Goal.UserID)
	if err != nil {
		return Plan{}, err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return Plan{}, ErrNotFound
	}
	return plan, nil
}

func (s *PlanStore) Claim(ctx context.Context, userID, planID string, expectedVersion int, plan Plan) (Plan, error) {
	if s == nil || s.DB == nil {
		return Plan{}, ErrNotFound
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, err
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE ai_execution_plans SET state=?,version=?,digest=?,expires_at=?,payload=?,updated_at=? WHERE plan_id=? AND user_id=? AND version=?`, plan.State, plan.Version, plan.Digest, plan.ExpiresAt.UTC().Format(time.RFC3339Nano), string(data), plan.UpdatedAt.UTC().Format(time.RFC3339Nano), plan.PlanID, plan.Goal.UserID, expectedVersion)
	if err != nil {
		return Plan{}, err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return Plan{}, ErrInvalidState
	}
	return plan, nil
}
