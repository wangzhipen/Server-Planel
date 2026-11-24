package vmlab

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

type DeleteMode string

const (
	DeleteKeepDisks DeleteMode = "keep-disks"
	DeletePurge     DeleteMode = "purge"
)

type DeleteOutcome string

const (
	DeleteRetained DeleteOutcome = "retained"
	DeletePurged   DeleteOutcome = "purged"
	DeleteUnknown  DeleteOutcome = "unknown"
)

type deletePayload struct {
	Mode            DeleteMode    `json:"mode"`
	PreviousState   InstanceState `json:"previousState"`
	ComputeReleased bool          `json:"computeReleased,omitempty"`
}

// BeginDeleteOperation records an idempotent delete intent and reserves the
// instance row before a libvirt side effect. The Service validates that an
// orphaned create has a matching terminal Task Center record; the executor
// still verifies actual domain state before it performs deletion.
func (r *PostgresRepository) BeginDeleteOperation(ctx context.Context, instanceID, taskID, ownerID string, mode DeleteMode, idempotencyKey string, at time.Time) (Instance, bool, error) {
	if r == nil || r.DB == nil || ownerID == "" || taskID == "" || !idempotencyPattern.MatchString(idempotencyKey) || !validDeleteMode(mode) {
		return Instance{}, false, ErrInvalidInput
	}
	if parsed, err := uuid.Parse(instanceID); err != nil || parsed.String() != instanceID {
		return Instance{}, false, ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Instance{}, false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET updated_at=updated_at WHERE id=$1`, instanceID); err != nil {
		return Instance{}, false, err
	}
	var existingInstance, existingTask, existingOperation string
	err = tx.QueryRowContext(ctx, `SELECT instance_id,task_id,operation FROM vmlab_operations WHERE idempotency_key=$1`, idempotencyKey).Scan(&existingInstance, &existingTask, &existingOperation)
	if err == nil {
		if existingInstance != instanceID || existingTask != taskID || existingOperation != deleteOperationName(mode) {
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
	allowedState := item.State == StateReady || item.State == StateRunning || item.State == StateStopped || item.State == StateFailed || item.State == StateOrphaned
	if mode == DeletePurge && item.State == StateRetained {
		allowedState = true
	}
	if !allowedState {
		return Instance{}, false, ErrConflict
	}
	var active string
	err = tx.QueryRowContext(ctx, `SELECT task_id FROM vmlab_operations WHERE instance_id=$1 AND state='active' LIMIT 1`, instanceID).Scan(&active)
	if err == nil {
		return Instance{}, false, ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Instance{}, false, err
	}
	payload, err := json.Marshal(deletePayload{Mode: mode, PreviousState: item.State})
	if err != nil {
		return Instance{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason='Deletion task is checking the actual libvirt state',updated_at=$2 WHERE id=$3`, StateDeleting, at.UTC(), instanceID); err != nil {
		return Instance{}, false, err
	}
	opID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:operation:"+taskID)).String()
	if _, err := tx.ExecContext(ctx, `INSERT INTO vmlab_operations(id,instance_id,task_id,operation,idempotency_key,phase,checkpoint,state,payload_json,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'accepted','accepted','active',$6,$7,$7)`, opID, instanceID, taskID, deleteOperationName(mode), idempotencyKey, string(payload), at.UTC()); err != nil {
		return Instance{}, false, err
	}
	if err := tx.Commit(); err != nil {
		if isUniqueViolation(err) {
			return Instance{}, false, ErrConflict
		}
		return Instance{}, false, err
	}
	item.State = StateDeleting
	item.Reason = "Deletion task is checking the actual libvirt state"
	return item, false, nil
}

func (r *PostgresRepository) FindDeleteOperation(ctx context.Context, instanceID, taskID string, mode DeleteMode, idempotencyKey string) (bool, error) {
	if r == nil || r.DB == nil || instanceID == "" || taskID == "" || !validDeleteMode(mode) || !idempotencyPattern.MatchString(idempotencyKey) {
		return false, ErrInvalidInput
	}
	var existingInstance, existingTask, operation string
	err := r.DB.QueryRowContext(ctx, `SELECT instance_id,task_id,operation FROM vmlab_operations WHERE idempotency_key=$1`, idempotencyKey).Scan(&existingInstance, &existingTask, &operation)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if existingInstance != instanceID || existingTask != taskID || operation != deleteOperationName(mode) {
		return false, ErrConflict
	}
	return true, nil
}

func (r *PostgresRepository) ActiveDeleteOperation(ctx context.Context, instanceID string) (string, DeleteMode, error) {
	if r == nil || r.DB == nil || instanceID == "" {
		return "", "", ErrInvalidInput
	}
	var taskID, operation, payloadText string
	err := r.DB.QueryRowContext(ctx, `SELECT task_id,operation,payload_json FROM vmlab_operations WHERE instance_id=$1 AND operation IN ('delete','retain-delete') AND state='active' ORDER BY created_at DESC LIMIT 1`, instanceID).Scan(&taskID, &operation, &payloadText)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	var payload deletePayload
	if json.Unmarshal([]byte(payloadText), &payload) != nil || operation != deleteOperationName(payload.Mode) {
		return "", "", ErrUnavailable
	}
	return taskID, payload.Mode, nil
}

func (r *PostgresRepository) CancelDeleteOperation(ctx context.Context, instanceID, taskID string, at time.Time) error {
	if r == nil || r.DB == nil || instanceID == "" || taskID == "" {
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var payloadText, state string
	err = tx.QueryRowContext(ctx, `SELECT payload_json,state FROM vmlab_operations WHERE instance_id=$1 AND task_id=$2 AND operation IN ('delete','retain-delete')`, instanceID, taskID).Scan(&payloadText, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state != "active" {
		return ErrConflict
	}
	var payload deletePayload
	if json.Unmarshal([]byte(payloadText), &payload) != nil || payload.PreviousState == "" {
		return ErrUnavailable
	}
	instanceResult, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason='Deletion was cancelled before executor work began',updated_at=$2 WHERE id=$3 AND state='deleting'`, payload.PreviousState, at.UTC(), instanceID)
	if err != nil {
		return err
	}
	instanceChanged, err := instanceResult.RowsAffected()
	if err != nil || instanceChanged != 1 {
		return ErrConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE vmlab_operations SET phase='cancelled',checkpoint='before-side-effect',state='settled',reason='cancelled before executor work',updated_at=$1 WHERE task_id=$2 AND state='active'`, at.UTC(), taskID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func (r *PostgresRepository) UnlinkWorkspaceHost(ctx context.Context, instanceID, hostID string, at time.Time) error {
	if r == nil || r.DB == nil || instanceID == "" || hostID == "" {
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET updated_at=updated_at WHERE id=$1`, instanceID); err != nil {
		return err
	}
	var active string
	err = tx.QueryRowContext(ctx, `SELECT task_id FROM vmlab_operations WHERE instance_id=$1 AND state='active' LIMIT 1`, instanceID).Scan(&active)
	if err == nil {
		return ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET host_id=NULL,state=CASE WHEN state='ready' THEN 'running' ELSE state END,reason='Host workspace record removed; VM remains intact',updated_at=$1 WHERE id=$2 AND host_id=$3 AND state IN ('ready','running','stopped')`, at.UTC(), instanceID, hostID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func (r *PostgresRepository) RestoreWorkspaceHostLink(ctx context.Context, instanceID, hostID string, state InstanceState, at time.Time) error {
	if r == nil || r.DB == nil || instanceID == "" || hostID == "" || state != StateReady && state != StateRunning && state != StateStopped {
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	result, err := r.DB.ExecContext(ctx, `UPDATE vmlab_instances SET host_id=$1,state=$2,reason='',updated_at=$3 WHERE id=$4 AND COALESCE(host_id,'')='' AND state IN ('running','stopped')`, hostID, state, at.UTC(), instanceID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return ErrConflict
	}
	return nil
}

// FinishDeleteOperation changes accounting only after the restricted executor
// has returned a verified retained/purged result. Unknown outcomes keep every
// reservation and the active operation for explicit reconciliation.
func (r *PostgresRepository) FinishDeleteOperation(ctx context.Context, instanceID, taskID string, outcome DeleteOutcome, reason string, at time.Time) error {
	if r == nil || r.DB == nil || at.IsZero() {
		return ErrUnavailable
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET updated_at=updated_at WHERE id=$1`, instanceID); err != nil {
		return err
	}
	var operationName, opState, checkpoint, payloadText string
	err = tx.QueryRowContext(ctx, `SELECT operation,state,checkpoint,payload_json FROM vmlab_operations WHERE instance_id=$1 AND task_id=$2`, instanceID, taskID).Scan(&operationName, &opState, &checkpoint, &payloadText)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if opState == "settled" {
		var payload deletePayload
		if json.Unmarshal([]byte(payloadText), &payload) != nil || !validDeleteMode(payload.Mode) || operationName != deleteOperationName(payload.Mode) {
			return ErrUnavailable
		}
		var expected DeleteOutcome
		if payload.Mode == DeleteKeepDisks {
			expected = DeleteRetained
		} else {
			expected = DeletePurged
		}
		if checkpoint != string(expected) || outcome != expected {
			return ErrConflict
		}
		return tx.Commit()
	}
	if opState != "active" {
		return ErrConflict
	}
	var payload deletePayload
	if json.Unmarshal([]byte(payloadText), &payload) != nil || operationName != deleteOperationName(payload.Mode) {
		return ErrUnavailable
	}
	if outcome == DeleteUnknown {
		if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,updated_at=$3 WHERE id=$4`, StateOrphaned, reason, at.UTC(), instanceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vmlab_operations SET phase='reconcile',checkpoint='executor-outcome-unknown',reason=$1,updated_at=$2 WHERE task_id=$3 AND state='active'`, reason, at.UTC(), taskID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if payload.Mode == DeleteKeepDisks && outcome != DeleteRetained || payload.Mode == DeletePurge && outcome != DeletePurged {
		return ErrConflict
	}
	var cpu uint32
	var memory, disk uint64
	if err := tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes,disk_bytes FROM vmlab_instances WHERE id=$1`, instanceID).Scan(&cpu, &memory, &disk); err != nil {
		return err
	}
	if payload.PreviousState == StateReady || payload.PreviousState == StateRunning || payload.PreviousState == StateOrphaned {
		result, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed-$1,memory_committed_bytes=memory_committed_bytes-$2,updated_at=$3 WHERE id='local' AND cpu_committed >= $1 AND memory_committed_bytes >= $2`, cpu, memory, at.UTC())
		if err != nil {
			return err
		}
		if changed, rowsErr := result.RowsAffected(); rowsErr != nil {
			return rowsErr
		} else if changed != 1 {
			return ErrNoCapacity
		}
	}
	payload.ComputeReleased = true
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if payload.Mode == DeleteKeepDisks {
		if _, err := tx.ExecContext(ctx, `UPDATE vmlab_disks SET retained=true,state='retained',updated_at=$1 WHERE instance_id=$2`, at.UTC(), instanceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, instanceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason='VM definition and Host record removed; disks retained and IP released',host_id=NULL,ssh_host_key='',ssh_host_key_private_enc='',updated_at=$2 WHERE id=$3`, StateRetained, at.UTC(), instanceID); err != nil {
			return err
		}
	} else {
		var remainingDisk uint64
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM vmlab_disks WHERE instance_id=$1`, instanceID).Scan(&remainingDisk)
		if payload.PreviousState != StateFailed || remainingDisk > 0 {
			releaseDisk := disk
			if payload.PreviousState == StateFailed && remainingDisk < releaseDisk {
				releaseDisk = remainingDisk
			}
			if _, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET disk_committed_bytes=CASE WHEN disk_committed_bytes >= $1 THEN disk_committed_bytes-$1 ELSE 0 END,updated_at=$2 WHERE id='local'`, releaseDisk, at.UTC()); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, instanceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_disks WHERE instance_id=$1`, instanceID); err != nil {
			return err
		}
		_, _ = tx.ExecContext(ctx, `DELETE FROM vmlab_instance_labels WHERE instance_id=$1`, instanceID)
		if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason='VM, Host record, and managed disks were purged',host_id=NULL,ssh_host_key='',ssh_host_key_private_enc='',updated_at=$2 WHERE id=$3`, StateDeleted, at.UTC(), instanceID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_operations SET phase='complete',checkpoint=$1,state='settled',payload_json=$2,reason='',updated_at=$3 WHERE task_id=$4 AND state='active'`, outcome, string(payloadBytes), at.UTC(), taskID); err != nil {
		return err
	}
	return tx.Commit()
}

func validDeleteMode(mode DeleteMode) bool { return mode == DeleteKeepDisks || mode == DeletePurge }

func deleteOperationName(mode DeleteMode) string {
	if mode == DeleteKeepDisks {
		return "retain-delete"
	}
	return "delete"
}
