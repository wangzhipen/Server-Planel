package alerts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("alert object does not exist")

type Repository interface {
	CreateRule(context.Context, Rule) (Rule, error)
	GetRule(context.Context, string) (Rule, error)
	ListRules(context.Context, string) ([]Rule, error)
	UpdateRule(context.Context, Rule) (Rule, error)
	DeleteRule(context.Context, string) error
	GetActive(context.Context, string, string, string) (Instance, error)
	LatestResolved(context.Context, string, string, string) (Instance, error)
	CreateInstance(context.Context, Instance) (Instance, error)
	UpdateInstance(context.Context, Instance) (Instance, error)
	ListInstances(context.Context, Filter) ([]Instance, int, error)
	GetInstance(context.Context, string) (Instance, error)
	AppendEvent(context.Context, Event) error
	Events(context.Context, string) ([]Event, error)
}

type SQLiteRepository struct {
	db  *sql.DB
	now func() time.Time
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db, now: time.Now}
}

func (r *SQLiteRepository) CreateRule(ctx context.Context, rule Rule) (Rule, error) {
	if r == nil || r.db == nil {
		return Rule{}, errors.New("alert repository unavailable")
	}
	if rule.ID == "" {
		rule.ID = uuid.NewString()
	}
	if rule.CreatedAt.IsZero() {
		rule.CreatedAt = r.now().UTC()
	}
	if rule.UpdatedAt.IsZero() {
		rule.UpdatedAt = rule.CreatedAt
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO alert_rules (id,name,host_id,metric,operator,threshold,severity,duration_seconds,recovery_duration_seconds,cooldown_seconds,channel_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, rule.ID, rule.Name, rule.HostID, rule.Metric, rule.Operator, rule.Threshold, rule.Severity, rule.DurationSeconds, rule.RecoveryDurationSeconds, rule.CooldownSeconds, nullString(rule.ChannelID), rule.Enabled, formatTime(rule.CreatedAt), formatTime(rule.UpdatedAt))
	if err != nil {
		return Rule{}, err
	}
	return r.GetRule(ctx, rule.ID)
}

func (r *SQLiteRepository) GetRule(ctx context.Context, id string) (Rule, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,name,host_id,metric,operator,threshold,severity,duration_seconds,recovery_duration_seconds,cooldown_seconds,COALESCE(channel_id,''),enabled,created_at,updated_at FROM alert_rules WHERE id=?`, id)
	return scanRule(row)
}

func (r *SQLiteRepository) ListRules(ctx context.Context, hostID string) ([]Rule, error) {
	query := `SELECT id,name,host_id,metric,operator,threshold,severity,duration_seconds,recovery_duration_seconds,cooldown_seconds,COALESCE(channel_id,''),enabled,created_at,updated_at FROM alert_rules`
	args := []any{}
	if strings.TrimSpace(hostID) != "" {
		query += ` WHERE host_id=?`
		args = append(args, hostID)
	}
	query += ` ORDER BY created_at DESC,id DESC`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Rule{}
	for rows.Next() {
		item, scanErr := scanRule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *SQLiteRepository) UpdateRule(ctx context.Context, rule Rule) (Rule, error) {
	rule.UpdatedAt = r.now().UTC()
	result, err := r.db.ExecContext(ctx, `UPDATE alert_rules SET name=?,host_id=?,metric=?,operator=?,threshold=?,severity=?,duration_seconds=?,recovery_duration_seconds=?,cooldown_seconds=?,channel_id=?,enabled=?,updated_at=? WHERE id=?`, rule.Name, rule.HostID, rule.Metric, rule.Operator, rule.Threshold, rule.Severity, rule.DurationSeconds, rule.RecoveryDurationSeconds, rule.CooldownSeconds, nullString(rule.ChannelID), rule.Enabled, formatTime(rule.UpdatedAt), rule.ID)
	if err != nil {
		return Rule{}, err
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		return Rule{}, ErrNotFound
	}
	return r.GetRule(ctx, rule.ID)
}

func (r *SQLiteRepository) DeleteRule(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM alert_rules WHERE id=?`, id)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) GetActive(ctx context.Context, ruleID, hostID, mountPoint string) (Instance, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,rule_id,host_id,mount_point,state,host_name_snapshot,host_address_snapshot,rule_name_snapshot,metric,operator,threshold,severity,first_observed_at,fired_at,last_observed_at,normal_observed_at,resolved_at,COALESCE(resolved_reason,''),current_value,peak_value,created_at,updated_at FROM alert_instances WHERE rule_id=? AND host_id=? AND mount_point=? AND state IN ('pending','firing') ORDER BY created_at DESC LIMIT 1`, ruleID, hostID, mountPoint)
	return scanInstance(row)
}

func (r *SQLiteRepository) LatestResolved(ctx context.Context, ruleID, hostID, mountPoint string) (Instance, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,rule_id,host_id,mount_point,state,host_name_snapshot,host_address_snapshot,rule_name_snapshot,metric,operator,threshold,severity,first_observed_at,fired_at,last_observed_at,normal_observed_at,resolved_at,COALESCE(resolved_reason,''),current_value,peak_value,created_at,updated_at FROM alert_instances WHERE rule_id=? AND host_id=? AND mount_point=? AND state='resolved' ORDER BY resolved_at DESC LIMIT 1`, ruleID, hostID, mountPoint)
	return scanInstance(row)
}

func (r *SQLiteRepository) CreateInstance(ctx context.Context, item Instance) (Instance, error) {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = r.now().UTC()
	}
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = item.CreatedAt
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO alert_instances (id,rule_id,host_id,mount_point,state,host_name_snapshot,host_address_snapshot,rule_name_snapshot,metric,operator,threshold,severity,first_observed_at,fired_at,last_observed_at,normal_observed_at,resolved_at,resolved_reason,current_value,peak_value,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.RuleID, item.HostID, item.MountPoint, item.State, item.HostName, item.HostAddress, item.RuleName, item.Metric, item.Operator, item.Threshold, item.Severity, formatTime(item.FirstObservedAt), nullableTime(item.FiredAt), formatTime(item.LastObservedAt), nullableTime(item.NormalObservedAt), nullableTime(item.ResolvedAt), item.ResolvedReason, item.CurrentValue, item.PeakValue, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return Instance{}, err
	}
	return r.GetInstance(ctx, item.ID)
}

func (r *SQLiteRepository) UpdateInstance(ctx context.Context, item Instance) (Instance, error) {
	item.UpdatedAt = r.now().UTC()
	_, err := r.db.ExecContext(ctx, `UPDATE alert_instances SET state=?,host_name_snapshot=?,host_address_snapshot=?,fired_at=?,last_observed_at=?,normal_observed_at=?,resolved_at=?,resolved_reason=?,current_value=?,peak_value=?,updated_at=? WHERE id=?`, item.State, item.HostName, item.HostAddress, nullableTime(item.FiredAt), formatTime(item.LastObservedAt), nullableTime(item.NormalObservedAt), nullableTime(item.ResolvedAt), item.ResolvedReason, item.CurrentValue, item.PeakValue, formatTime(item.UpdatedAt), item.ID)
	if err != nil {
		return Instance{}, err
	}
	return r.GetInstance(ctx, item.ID)
}

func (r *SQLiteRepository) ListInstances(ctx context.Context, filter Filter) ([]Instance, int, error) {
	if filter.Limit <= 0 {
		filter.Limit = 100
	} else if filter.Limit > 5000 {
		filter.Limit = 5000
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if filter.HostID != "" {
		where = append(where, "host_id=?")
		args = append(args, filter.HostID)
	}
	if filter.State != "" {
		where = append(where, "state=?")
		args = append(args, filter.State)
	}
	if filter.Severity != "" {
		where = append(where, "severity=?")
		args = append(args, filter.Severity)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM alert_instances WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,rule_id,host_id,mount_point,state,host_name_snapshot,host_address_snapshot,rule_name_snapshot,metric,operator,threshold,severity,first_observed_at,fired_at,last_observed_at,normal_observed_at,resolved_at,COALESCE(resolved_reason,''),current_value,peak_value,created_at,updated_at FROM alert_instances WHERE `+clause+` ORDER BY COALESCE(fired_at,first_observed_at) DESC,id DESC LIMIT ? OFFSET ?`, append(args, filter.Limit, filter.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Instance{}
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (r *SQLiteRepository) GetInstance(ctx context.Context, id string) (Instance, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,rule_id,host_id,mount_point,state,host_name_snapshot,host_address_snapshot,rule_name_snapshot,metric,operator,threshold,severity,first_observed_at,fired_at,last_observed_at,normal_observed_at,resolved_at,COALESCE(resolved_reason,''),current_value,peak_value,created_at,updated_at FROM alert_instances WHERE id=?`, id)
	return scanInstance(row)
}

func (r *SQLiteRepository) AppendEvent(ctx context.Context, event Event) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO alert_events (alert_instance_id,event_type,message,occurred_at,created_at) VALUES (?,?,?,?,?)`, event.InstanceID, event.Type, event.Message, formatTime(event.OccurredAt), formatTime(event.CreatedAt))
	return err
}

func (r *SQLiteRepository) Events(ctx context.Context, id string) ([]Event, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,alert_instance_id,event_type,message,occurred_at,created_at FROM alert_events WHERE alert_instance_id=? ORDER BY occurred_at ASC,id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Event{}
	for rows.Next() {
		var item Event
		var occurred, created string
		if err := rows.Scan(&item.ID, &item.InstanceID, &item.Type, &item.Message, &occurred, &created); err != nil {
			return nil, err
		}
		item.OccurredAt, _ = time.Parse(time.RFC3339Nano, occurred)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		items = append(items, item)
	}
	return items, rows.Err()
}

type scanner interface{ Scan(...any) error }

func scanRule(row scanner) (Rule, error) {
	var item Rule
	var created, updated string
	if err := row.Scan(&item.ID, &item.Name, &item.HostID, &item.Metric, &item.Operator, &item.Threshold, &item.Severity, &item.DurationSeconds, &item.RecoveryDurationSeconds, &item.CooldownSeconds, &item.ChannelID, &item.Enabled, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Rule{}, ErrNotFound
		}
		return Rule{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}
func scanInstance(row scanner) (Instance, error) {
	var item Instance
	var state string
	var first, last, created, updated string
	// Nullable timestamps: Postgres returns time values, SQLite text.
	var fired, normal, resolved sql.NullString
	if err := row.Scan(&item.ID, &item.RuleID, &item.HostID, &item.MountPoint, &state, &item.HostName, &item.HostAddress, &item.RuleName, &item.Metric, &item.Operator, &item.Threshold, &item.Severity, &first, &fired, &last, &normal, &resolved, &item.ResolvedReason, &item.CurrentValue, &item.PeakValue, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Instance{}, ErrNotFound
		}
		return Instance{}, err
	}
	item.State = State(state)
	item.FirstObservedAt, _ = time.Parse(time.RFC3339Nano, first)
	item.LastObservedAt, _ = time.Parse(time.RFC3339Nano, last)
	item.FiredAt = parseOptional(fired.String)
	item.NormalObservedAt = parseOptional(normal.String)
	item.ResolvedAt = parseOptional(resolved.String)
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}
func parseOptional(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, _ := time.Parse(time.RFC3339Nano, value)
	return parsed
}
func formatTime(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return formatTime(value)
}
func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
