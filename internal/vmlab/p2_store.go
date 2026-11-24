package vmlab

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

const p2StateTable = `CREATE TABLE IF NOT EXISTS vmlab_p2_state (
	key text PRIMARY KEY,
	value text NOT NULL,
	updated_at timestamptz NOT NULL
)`

var p2TableReady sync.Map

type p2KVStore interface {
	GetP2KV(ctx context.Context, key string) (string, bool, error)
	SetP2KV(ctx context.Context, key, value string) error
}

type resizeStore interface {
	UpdateInstanceSize(ctx context.Context, instanceID string, newVCPU uint32, newMemBytes, newDiskBytes uint64, at time.Time) (Instance, error)
}

func (r *PostgresRepository) ensureP2State(ctx context.Context) error {
	if _, ok := p2TableReady.Load(r.DB); ok {
		return nil
	}
	if _, err := r.DB.ExecContext(ctx, p2StateTable); err != nil {
		return err
	}
	p2TableReady.Store(r.DB, true)
	return nil
}

func (r *PostgresRepository) GetP2KV(ctx context.Context, key string) (string, bool, error) {
	if err := r.ensureP2State(ctx); err != nil {
		return "", false, err
	}
	var value string
	err := r.DB.QueryRowContext(ctx, `SELECT value FROM vmlab_p2_state WHERE key=$1`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (r *PostgresRepository) SetP2KV(ctx context.Context, key, value string) error {
	if err := r.ensureP2State(ctx); err != nil {
		return err
	}
	_, err := r.DB.ExecContext(ctx, `INSERT INTO vmlab_p2_state (key,value,updated_at) VALUES ($1,$2,$3) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at`, key, value, time.Now().UTC())
	return err
}

// UpdateInstanceSize atomically updates vmlab_instances, vmlab_disks (system),
// and vmlab_capacity deltas after a stopped VM is resized on libvirt.
func (r *PostgresRepository) UpdateInstanceSize(ctx context.Context, instanceID string, newVCPU uint32, newMemBytes, newDiskBytes uint64, at time.Time) (Instance, error) {
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Instance{}, err
	}
	defer tx.Rollback()

	var curVCPU uint32
	var curMem, curDisk uint64
	if err := tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes,disk_bytes FROM vmlab_instances WHERE id=$1`, instanceID).Scan(&curVCPU, &curMem, &curDisk); err != nil {
		return Instance{}, err
	}
	if newVCPU == 0 {
		newVCPU = curVCPU
	}
	if newMemBytes == 0 {
		newMemBytes = curMem
	}
	if newDiskBytes == 0 {
		newDiskBytes = curDisk
	}
	var cpuTotal, cpuReserve, cpuCommitted uint32
	var memTotal, memReserve, memCommitted uint64
	var diskTotal, diskReserve, diskCommitted uint64
	if err := tx.QueryRowContext(ctx, `SELECT cpu_total,cpu_host_reserve,cpu_committed,memory_total_bytes,memory_host_reserve_bytes,memory_committed_bytes,disk_total_bytes,disk_host_reserve_bytes,disk_committed_bytes FROM vmlab_capacity WHERE id='local'`).Scan(&cpuTotal, &cpuReserve, &cpuCommitted, &memTotal, &memReserve, &memCommitted, &diskTotal, &diskReserve, &diskCommitted); err != nil {
		return Instance{}, err
	}

	nextCPU := int64(cpuCommitted) + int64(newVCPU) - int64(curVCPU)
	nextMem := int64(memCommitted) + int64(newMemBytes) - int64(curMem)
	nextDisk := int64(diskCommitted) + int64(newDiskBytes) - int64(curDisk)
	if nextCPU < 0 {
		nextCPU = 0
	}
	if nextMem < 0 {
		nextMem = 0
	}
	if nextDisk < 0 {
		nextDisk = 0
	}
	if newVCPU > curVCPU && uint64(nextCPU) > uint64(cpuTotal-cpuReserve) {
		return Instance{}, ErrNoCapacity
	}
	if newMemBytes > curMem && uint64(nextMem) > memTotal-memReserve {
		return Instance{}, ErrNoCapacity
	}
	if newDiskBytes > curDisk && uint64(nextDisk) > diskTotal-diskReserve {
		return Instance{}, ErrNoCapacity
	}

	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=$1,memory_committed_bytes=$2,disk_committed_bytes=$3,updated_at=$4 WHERE id='local'`, nextCPU, nextMem, nextDisk, at.UTC()); err != nil {
		return Instance{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET vcpu=$1,memory_bytes=$2,disk_bytes=$3,updated_at=$4 WHERE id=$5`, newVCPU, newMemBytes, newDiskBytes, at.UTC(), instanceID); err != nil {
		return Instance{}, err
	}
	if newDiskBytes != curDisk {
		_, _ = tx.ExecContext(ctx, `UPDATE vmlab_disks SET size_bytes=$1,updated_at=$2 WHERE instance_id=$3 AND role='system'`, newDiskBytes, at.UTC(), instanceID)
	}
	if err := tx.Commit(); err != nil {
		return Instance{}, err
	}
	return r.GetInstance(ctx, instanceID)
}
