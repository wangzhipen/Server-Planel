package vmlab

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

type PowerOperation string

const (
	PowerStart   PowerOperation = "start"
	PowerStop    PowerOperation = "stop"
	PowerRestart PowerOperation = "restart"
)

type PowerOutcome string

const (
	PowerReady    PowerOutcome = "ready"
	PowerRunning  PowerOutcome = "running"
	PowerStopped  PowerOutcome = "stopped"
	PowerOrphaned PowerOutcome = "orphaned"
)

func (r *PostgresRepository) ActivePowerOperation(ctx context.Context, instanceID string) (string, PowerOperation, error) {
	if r == nil || r.DB == nil || instanceID == "" {
		return "", "", ErrInvalidInput
	}
	var taskID, operation string
	err := r.DB.QueryRowContext(ctx, `SELECT task_id,operation FROM vmlab_operations WHERE instance_id=$1 AND operation IN ('start','stop','restart') AND state='active' ORDER BY created_at DESC LIMIT 1`, instanceID).Scan(&taskID, &operation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if operation != string(PowerStart) && operation != string(PowerStop) && operation != string(PowerRestart) {
		return "", "", ErrConflict
	}
	return taskID, PowerOperation(operation), nil
}

func (r *PostgresRepository) FindPowerOperation(ctx context.Context, instanceID, taskID string, operation PowerOperation, idempotencyKey string) (bool, error) {
	if r == nil || r.DB == nil || instanceID == "" || taskID == "" || idempotencyKey == "" || (operation != PowerStart && operation != PowerStop && operation != PowerRestart) {
		return false, ErrInvalidInput
	}
	var existingInstanceID, existingTaskID, existingOperation string
	err := r.DB.QueryRowContext(ctx, `SELECT instance_id,task_id,operation FROM vmlab_operations WHERE idempotency_key=$1`, idempotencyKey).Scan(&existingInstanceID, &existingTaskID, &existingOperation)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if existingInstanceID != instanceID || existingTaskID != taskID || existingOperation != string(operation) {
		return false, ErrConflict
	}
	return true, nil
}

// BeginPowerOperation records the side-effect intent before libvirt is called.
// Updating the instance row serializes competing start/stop requests across
// Panel processes; Task Center remains the user-visible lifecycle authority.
func (r *PostgresRepository) BeginPowerOperation(ctx context.Context, instanceID, taskID, ownerID string, operation PowerOperation, idempotencyKey string, at time.Time) (Instance, bool, error) {
	if r == nil || r.DB == nil || ownerID == "" || idempotencyKey == "" || taskID == "" || (operation != PowerStart && operation != PowerStop && operation != PowerRestart) {
		return Instance{}, false, ErrInvalidInput
	}
	if _, err := uuid.Parse(instanceID); err != nil {
		return Instance{}, false, ErrInvalidInput
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Instance{}, false, err
	}
	defer tx.Rollback()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	// The no-op update obtains a row write lock on PostgreSQL and SQLite. This
	// prevents two different operation keys from claiming the same VM at once.
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET updated_at=updated_at WHERE id=$1`, instanceID); err != nil {
		return Instance{}, false, err
	}
	var existingInstanceID, existingTaskID, existingOperation string
	err = tx.QueryRowContext(ctx, `SELECT instance_id,task_id,operation FROM vmlab_operations WHERE idempotency_key=$1`, idempotencyKey).Scan(&existingInstanceID, &existingTaskID, &existingOperation)
	if err == nil {
		if existingInstanceID != instanceID || existingOperation != string(operation) || existingTaskID != taskID {
			return Instance{}, false, ErrConflict
		}
		item, getErr := scanInstance(tx.QueryRowContext(ctx, `SELECT id,user_id,COALESCE(host_id,''),task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,COALESCE(ipv4,''),credential_id,username,state,reason,created_at,updated_at FROM vmlab_instances WHERE id=$1`, instanceID))
		if getErr != nil {
			return Instance{}, false, getErr
		}
		if item.UserID != ownerID {
			return Instance{}, false, hosts.ErrDenied
		}
		if err := tx.Commit(); err != nil {
			return Instance{}, false, err
		}
		return item, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Instance{}, false, err
	}
	item, err := scanInstance(tx.QueryRowContext(ctx, `SELECT id,user_id,COALESCE(host_id,''),task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,COALESCE(ipv4,''),credential_id,username,state,reason,created_at,updated_at FROM vmlab_instances WHERE id=$1`, instanceID))
	if errors.Is(err, sql.ErrNoRows) {
		return Instance{}, false, ErrNotFound
	}
	if err != nil {
		return Instance{}, false, err
	}
	if item.UserID != ownerID {
		return Instance{}, false, hosts.ErrDenied
	}
	var activeTask string
	err = tx.QueryRowContext(ctx, `SELECT task_id FROM vmlab_operations WHERE instance_id=$1 AND state='active' LIMIT 1`, instanceID).Scan(&activeTask)
	if err == nil {
		return Instance{}, false, ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Instance{}, false, err
	}
	switch operation {
	case PowerStart:
		if item.State != StateStopped {
			return Instance{}, false, ErrConflict
		}
		result, reserveErr := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed+$1,memory_committed_bytes=memory_committed_bytes+$2,updated_at=$3 WHERE id='local' AND measured_at >= $4 AND cpu_committed <= cpu_total-cpu_host_reserve-$1 AND memory_committed_bytes <= memory_total_bytes-memory_host_reserve_bytes-$2`, item.VCPU, item.MemoryBytes, at.UTC(), at.Add(-2*time.Minute).UTC())
		if reserveErr != nil {
			return Instance{}, false, reserveErr
		}
		changed, rowsErr := result.RowsAffected()
		if rowsErr != nil {
			return Instance{}, false, rowsErr
		}
		if changed != 1 {
			return Instance{}, false, ErrNoCapacity
		}
	case PowerStop, PowerRestart:
		if item.State != StateReady && item.State != StateRunning {
			return Instance{}, false, ErrConflict
		}
	}
	operationID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:operation:"+taskID)).String()
	_, err = tx.ExecContext(ctx, `INSERT INTO vmlab_operations(id,instance_id,task_id,operation,idempotency_key,phase,checkpoint,state,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'accepted','accepted','active',$6,$6)`, operationID, instanceID, taskID, operation, idempotencyKey, at.UTC())
	if err != nil {
		return Instance{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Instance{}, false, err
	}
	return item, false, nil
}

// FinishPowerOperation reconciles the database only after the caller has
// independently inspected the libvirt domain. Orphaned results intentionally
// leave the operation active so an ambiguous mutation cannot be retried.
func (r *PostgresRepository) FinishPowerOperation(ctx context.Context, instanceID, taskID string, outcome PowerOutcome, reason string, at time.Time) error {
	if r == nil || r.DB == nil || at.IsZero() {
		return ErrUnavailable
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET updated_at=updated_at WHERE id=$1`, instanceID); err != nil {
		return err
	}
	var operation string
	var operationState string
	err = tx.QueryRowContext(ctx, `SELECT operation,state FROM vmlab_operations WHERE task_id=$1 AND instance_id=$2`, taskID, instanceID).Scan(&operation, &operationState)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if operationState == "settled" {
		return tx.Commit()
	}
	if operationState != "active" {
		return ErrConflict
	}
	var cpu uint32
	var memory uint64
	if err = tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes FROM vmlab_instances WHERE id=$1`, instanceID).Scan(&cpu, &memory); err != nil {
		return err
	}
	if outcome == PowerOrphaned {
		if _, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,updated_at=$3 WHERE id=$4`, StateOrphaned, reason, at.UTC(), instanceID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE vmlab_operations SET phase='reconcile',checkpoint='actual-state-unknown',reason=$1,updated_at=$2 WHERE task_id=$3 AND state='active'`, reason, at.UTC(), taskID); err != nil {
			return err
		}
		return tx.Commit()
	}
	var next InstanceState
	releaseCompute := false
	activateResources := false
	switch {
	case operation == string(PowerStart) && outcome == PowerReady:
		next, activateResources = StateReady, true
	case operation == string(PowerStart) && outcome == PowerRunning:
		next, activateResources = StateRunning, true
	case operation == string(PowerStart) && outcome == PowerStopped:
		next, releaseCompute = StateStopped, true
	case (operation == string(PowerStop) || operation == string(PowerRestart)) && outcome == PowerStopped:
		next, releaseCompute = StateStopped, true
	case (operation == string(PowerStop) || operation == string(PowerRestart)) && outcome == PowerReady:
		next = StateReady
	case (operation == string(PowerStop) || operation == string(PowerRestart)) && outcome == PowerRunning:
		next = StateRunning
	default:
		return fmt.Errorf("%w: outcome does not match VM power operation", ErrInvalidInput)
	}
	if releaseCompute {
		if _, err = tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=CASE WHEN cpu_committed >= $1 THEN cpu_committed-$1 ELSE 0 END,memory_committed_bytes=CASE WHEN memory_committed_bytes >= $2 THEN memory_committed_bytes-$2 ELSE 0 END,updated_at=$3 WHERE id='local'`, cpu, memory, at.UTC()); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,updated_at=$3 WHERE id=$4`, next, reason, at.UTC(), instanceID); err != nil {
		return err
	}
	if activateResources {
		if _, err = tx.ExecContext(ctx, `UPDATE vmlab_ip_leases SET state='active' WHERE instance_id=$1`, instanceID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE vmlab_disks SET retained=false,state='active',updated_at=$1 WHERE instance_id=$2`, at.UTC(), instanceID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE vmlab_operations SET phase='complete',checkpoint=$1,state='settled',reason=$2,updated_at=$3 WHERE task_id=$4 AND state='active'`, outcome, reason, at.UTC(), taskID); err != nil {
		return err
	}
	return tx.Commit()
}
