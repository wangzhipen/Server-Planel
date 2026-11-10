package vmlab

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

type InstanceState string

const (
	StateReserved     InstanceState = "reserved"
	StateProvisioning InstanceState = "provisioning"
	StateRunning      InstanceState = "running"
	StateReady        InstanceState = "ready"
	StateStopped      InstanceState = "stopped"
	StateFailed       InstanceState = "failed"
	StateDeleting     InstanceState = "deleting"
	StateOrphaned     InstanceState = "orphaned"
	StateRetained     InstanceState = "retained"
	StateDeleted      InstanceState = "deleted"
)

type Instance struct {
	ID                 string        `json:"id"`
	UserID             string        `json:"userId"`
	HostID             string        `json:"hostId,omitempty"`
	TaskID             string        `json:"taskId"`
	Name               string        `json:"name"`
	ImageID            string        `json:"imageId"`
	VCPU               uint32        `json:"vCpu"`
	MemoryBytes        uint64        `json:"memoryBytes"`
	DiskBytes          uint64        `json:"diskBytes"`
	NetworkID          string        `json:"networkId"`
	IPv4               string        `json:"ipv4,omitempty"`
	CredentialID       string        `json:"credentialId"`
	Username           string        `json:"username"`
	State              InstanceState `json:"state"`
	Reason             string        `json:"reason,omitempty"`
	ReconcileAvailable bool          `json:"reconcileAvailable"`
	Group              string        `json:"group,omitempty"`
	Note               string        `json:"note,omitempty"`
	CreatedAt          time.Time     `json:"createdAt"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}

var (
	ErrConflict                  = errors.New("virtual machine resource conflicts with an existing reservation")
	ErrNetworkDefinitionConflict = fmt.Errorf("%w: managed libvirt network definition differs", ErrConflict)
	ErrNetworkRouteConflict      = fmt.Errorf("%w: host route overlaps managed network", ErrConflict)
	ErrNetworkInterfaceConflict  = fmt.Errorf("%w: host interface overlaps managed network", ErrConflict)
	ErrNetworkBridgeConflict     = fmt.Errorf("%w: managed bridge address differs", ErrConflict)
	ErrOtherNetworkConflict      = fmt.Errorf("%w: another libvirt network overlaps managed network", ErrConflict)
	ErrAddressRace               = errors.New("virtual machine address was concurrently reserved")
	ErrNotFound                  = errors.New("virtual machine was not found")
	ErrCapacityStale             = errors.New("virtual machine host capacity observation is stale")
)

// Repository is the durable seam for host capacity, leases and VM intent.
// ReserveInstance serializes reservations in one database transaction and
// persists the idempotency key before any libvirt side effect is permitted.
type Repository interface {
	ObserveCapacity(context.Context, HostCapacity, time.Time) error
	GetCapacity(context.Context) (HostCapacity, time.Time, error)
	ReserveInstance(context.Context, Instance, CreateRequest) (Instance, bool, error)
	GetInstance(context.Context, string) (Instance, error)
	ListInstances(context.Context, string) ([]Instance, error)
	SetInstanceState(context.Context, string, InstanceState, string, time.Time) error
	ReleaseReservation(context.Context, string, bool) error
	ReleaseUnstartedReservation(context.Context, string, string, time.Time) error
	MarkOrphanedCreateFailedPreservingData(context.Context, string, string, time.Time) error
	CreateNetwork(context.Context, NetworkSpec) (Network, error)
	GetNetwork(context.Context, string) (Network, error)
	ListNetworks(context.Context) ([]Network, error)
	SetNetworkState(context.Context, string, string, string, time.Time) error
	SetInstanceHostKey(context.Context, string, string, time.Time) error
	SetInstanceHostKeyMaterial(context.Context, string, string, string, time.Time) error
	GetInstanceHostKeyMaterial(context.Context, string) (string, string, error)
	MarkInstanceReady(context.Context, string, string, time.Time) error
}

// ImageCatalogWriter persists the pinned official catalogue and actual cache
// verification state. The file itself stays under VM_DATA_DIR, never in SQL.
type ImageCatalogWriter interface {
	StoreImageState(context.Context, Image, string, int64, *int64, string, time.Time) error
}

type PostgresRepository struct{ DB *sql.DB }

func NewPostgresRepository(db *sql.DB) *PostgresRepository { return &PostgresRepository{DB: db} }

func (r *PostgresRepository) CreateNetwork(ctx context.Context, spec NetworkSpec) (Network, error) {
	if r == nil || r.DB == nil || spec.Validate() != nil {
		return Network{}, ErrInvalidInput
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Network{}, fmt.Errorf("begin VM network reservation: %w", err)
	}
	defer tx.Rollback()
	var current Network
	var checked databaseTimestamp
	err = tx.QueryRowContext(ctx, `SELECT id,cidr,gateway,pool_start,pool_end,state,last_checked_at,check_reason FROM vmlab_networks WHERE id=$1`, spec.ID).Scan(
		&current.ID, &current.CIDR, &current.Gateway, &current.PoolStart, &current.PoolEnd, &current.State, &checked, &current.CheckReason)
	if err == nil {
		if current.NetworkSpec != spec {
			return Network{}, ErrConflict
		}
		if checked.Valid {
			current.CheckedAt = checked.Time.UTC()
		}
		if err := tx.Commit(); err != nil {
			return Network{}, err
		}
		return current, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Network{}, fmt.Errorf("check VM network identity: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT cidr FROM vmlab_networks`)
	if err != nil {
		return Network{}, fmt.Errorf("check overlapping VM networks: %w", err)
	}
	for rows.Next() {
		var cidr string
		if err := rows.Scan(&cidr); err != nil {
			rows.Close()
			return Network{}, err
		}
		if networksOverlap(spec, NetworkSpec{CIDR: cidr}) {
			rows.Close()
			return Network{}, ErrConflict
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Network{}, err
	}
	if err := rows.Close(); err != nil {
		return Network{}, err
	}
	now := time.Now().UTC()
	domain := networkDomainName(spec.ID)
	_, err = tx.ExecContext(ctx, `INSERT INTO vmlab_networks(id,cidr,gateway,pool_start,pool_end,state,domain_name,last_checked_at,check_reason,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,'planned',$6,NULL,'',$7,$7)`, spec.ID, spec.CIDR, spec.Gateway, spec.PoolStart, spec.PoolEnd, domain, now)
	if err != nil {
		return Network{}, fmt.Errorf("store VM network: %w", err)
	}
	if err := tx.Commit(); err != nil {
		if isUniqueViolation(err) {
			return Network{}, ErrConflict
		}
		return Network{}, fmt.Errorf("commit VM network reservation: %w", err)
	}
	created, err := r.GetNetwork(ctx, spec.ID)
	if err != nil {
		return Network{}, err
	}
	if created.NetworkSpec != spec {
		return Network{}, ErrConflict
	}
	return created, nil
}

func (r *PostgresRepository) GetNetwork(ctx context.Context, id string) (Network, error) {
	if r == nil || r.DB == nil || strings.TrimSpace(id) == "" {
		return Network{}, ErrNotFound
	}
	var item Network
	var checked databaseTimestamp
	err := r.DB.QueryRowContext(ctx, `SELECT id,cidr,gateway,pool_start,pool_end,state,last_checked_at,check_reason FROM vmlab_networks WHERE id=$1`, id).Scan(
		&item.ID, &item.CIDR, &item.Gateway, &item.PoolStart, &item.PoolEnd, &item.State, &checked, &item.CheckReason)
	if errors.Is(err, sql.ErrNoRows) {
		return Network{}, ErrNotFound
	}
	if err != nil {
		return Network{}, err
	}
	if checked.Valid {
		item.CheckedAt = checked.Time.UTC()
	}
	return item, nil
}

func (r *PostgresRepository) ListNetworks(ctx context.Context) ([]Network, error) {
	if r == nil || r.DB == nil {
		return nil, ErrUnavailable
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT id,cidr,gateway,pool_start,pool_end,state,last_checked_at,check_reason FROM vmlab_networks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Network{}
	for rows.Next() {
		var item Network
		var checked databaseTimestamp
		if err := rows.Scan(&item.ID, &item.CIDR, &item.Gateway, &item.PoolStart, &item.PoolEnd, &item.State, &checked, &item.CheckReason); err != nil {
			return nil, err
		}
		if checked.Valid {
			item.CheckedAt = checked.Time.UTC()
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *PostgresRepository) SetNetworkState(ctx context.Context, id, state, reason string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || len(reason) > 512 {
		return ErrInvalidInput
	}
	switch state {
	case "planned", "ready", "degraded", "disabled":
	default:
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	result, err := r.DB.ExecContext(ctx, `UPDATE vmlab_networks SET state=$1,last_checked_at=$2,check_reason=$3,updated_at=$2 WHERE id=$4`, state, at.UTC(), reason, id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) StoreImageState(ctx context.Context, image Image, state string, downloaded int64, total *int64, cachedKey string, verifiedAt time.Time) error {
	if r == nil || r.DB == nil {
		return ErrUnavailable
	}
	if err := image.Validate(); err != nil || downloaded < 0 || downloaded > maxApprovedImageBytes || total != nil && (*total < 0 || *total > maxApprovedImageBytes) {
		return ErrInvalidInput
	}
	switch state {
	case "catalogue", "downloading", "downloaded", "verified", "failed":
	default:
		return ErrInvalidInput
	}
	var verified any
	if !verifiedAt.IsZero() {
		verified = verifiedAt.UTC()
	}
	var totalValue any
	if total != nil {
		totalValue = *total
	}
	now := time.Now().UTC()
	_, err := r.DB.ExecContext(ctx, `INSERT INTO vmlab_images
		(id,distribution,version,architecture,format,source_url,sha256,minimum_disk_bytes,seed_format,state,bytes_downloaded,bytes_total,cached_path,verified_at,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$15)
		ON CONFLICT(id) DO UPDATE SET distribution=EXCLUDED.distribution,version=EXCLUDED.version,architecture=EXCLUDED.architecture,
		format=EXCLUDED.format,source_url=EXCLUDED.source_url,sha256=EXCLUDED.sha256,minimum_disk_bytes=EXCLUDED.minimum_disk_bytes,
		seed_format=EXCLUDED.seed_format,state=EXCLUDED.state,bytes_downloaded=EXCLUDED.bytes_downloaded,bytes_total=EXCLUDED.bytes_total,
		cached_path=EXCLUDED.cached_path,verified_at=EXCLUDED.verified_at,updated_at=EXCLUDED.updated_at`,
		image.ID, image.Distribution, image.Version, image.Architecture, image.Format, image.SourceURL, image.SHA256,
		int64(image.MinimumDiskGB*GiB), image.SeedFormat, state, downloaded, totalValue, cachedKey, verified, now)
	if err != nil {
		return fmt.Errorf("persist official VM image state: %w", err)
	}
	return nil
}

func (r *PostgresRepository) ObserveCapacity(ctx context.Context, capacity HostCapacity, measuredAt time.Time) error {
	if r == nil || r.DB == nil {
		return ErrUnavailable
	}
	if capacity.CPUTotal == 0 || capacity.MemoryTotalBytes == 0 || capacity.DiskTotalBytes == 0 || capacity.CPUHostReserve > capacity.CPUTotal || capacity.MemoryHostReserveBytes > capacity.MemoryTotalBytes || capacity.DiskHostReserveBytes > capacity.DiskTotalBytes {
		return fmt.Errorf("%w: invalid host capacity observation", ErrInvalidInput)
	}
	if measuredAt.IsZero() {
		measuredAt = time.Now().UTC()
	}
	result, err := r.DB.ExecContext(ctx, `INSERT INTO vmlab_capacity
		(id,cpu_total,cpu_host_reserve,cpu_committed,memory_total_bytes,memory_host_reserve_bytes,memory_committed_bytes,disk_total_bytes,disk_host_reserve_bytes,disk_committed_bytes,measured_at,updated_at)
		VALUES ('local',$1,$2,0,$3,$4,0,$5,$6,0,$7,$7)
		ON CONFLICT (id) DO UPDATE SET cpu_total=EXCLUDED.cpu_total,cpu_host_reserve=EXCLUDED.cpu_host_reserve,
		memory_total_bytes=EXCLUDED.memory_total_bytes,memory_host_reserve_bytes=EXCLUDED.memory_host_reserve_bytes,
		disk_total_bytes=EXCLUDED.disk_total_bytes,disk_host_reserve_bytes=EXCLUDED.disk_host_reserve_bytes,
		measured_at=EXCLUDED.measured_at,updated_at=EXCLUDED.updated_at
		WHERE vmlab_capacity.cpu_committed <= EXCLUDED.cpu_total-EXCLUDED.cpu_host_reserve
		AND vmlab_capacity.memory_committed_bytes <= EXCLUDED.memory_total_bytes-EXCLUDED.memory_host_reserve_bytes
		AND vmlab_capacity.disk_committed_bytes <= EXCLUDED.disk_total_bytes-EXCLUDED.disk_host_reserve_bytes`,
		capacity.CPUTotal, capacity.CPUHostReserve, capacity.MemoryTotalBytes, capacity.MemoryHostReserveBytes,
		capacity.DiskTotalBytes, capacity.DiskHostReserveBytes, measuredAt.UTC())
	if err != nil {
		return fmt.Errorf("save measured VM capacity: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrNoCapacity
	}
	return nil
}

func (r *PostgresRepository) GetCapacity(ctx context.Context) (HostCapacity, time.Time, error) {
	if r == nil || r.DB == nil {
		return HostCapacity{}, time.Time{}, ErrUnavailable
	}
	var capacity HostCapacity
	var measured databaseTimestamp
	err := r.DB.QueryRowContext(ctx, `SELECT cpu_total,cpu_host_reserve,cpu_committed,memory_total_bytes,memory_host_reserve_bytes,memory_committed_bytes,disk_total_bytes,disk_host_reserve_bytes,disk_committed_bytes,measured_at FROM vmlab_capacity WHERE id='local'`).Scan(
		&capacity.CPUTotal, &capacity.CPUHostReserve, &capacity.CPUCommitted,
		&capacity.MemoryTotalBytes, &capacity.MemoryHostReserveBytes, &capacity.MemoryCommittedBytes,
		&capacity.DiskTotalBytes, &capacity.DiskHostReserveBytes, &capacity.DiskCommittedBytes, &measured)
	if errors.Is(err, sql.ErrNoRows) {
		return HostCapacity{}, time.Time{}, ErrUnavailable
	}
	if err != nil {
		return HostCapacity{}, time.Time{}, err
	}
	if !measured.Valid {
		return HostCapacity{}, time.Time{}, errors.New("measured VM capacity timestamp is null")
	}
	return capacity, measured.Time.UTC(), nil
}

func (r *PostgresRepository) ReserveInstance(ctx context.Context, instance Instance, request CreateRequest) (Instance, bool, error) {
	var lastErr error
	for attempt := 0; attempt < 16; attempt++ {
		created, replayed, err := r.reserveInstanceOnce(ctx, instance, request)
		if err == nil || !(isTransientTransactionError(err) || errors.Is(err, ErrAddressRace) && request.IPv4 == "") || attempt == 15 {
			if errors.Is(err, ErrAddressRace) {
				return Instance{}, false, ErrNoCapacity
			}
			return created, replayed, err
		}
		lastErr = err
		timer := time.NewTimer(time.Duration(attempt+1) * 15 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Instance{}, false, ctx.Err()
		case <-timer.C:
		}
	}
	return Instance{}, false, lastErr
}

func (r *PostgresRepository) reserveInstanceOnce(ctx context.Context, instance Instance, request CreateRequest) (Instance, bool, error) {
	if r == nil || r.DB == nil {
		return Instance{}, false, ErrUnavailable
	}
	if err := request.Validate(); err != nil {
		return Instance{}, false, err
	}
	if _, err := uuid.Parse(instance.ID); err != nil || instance.UserID != request.UserID || instance.Name != request.Name || instance.ImageID != request.ImageID || instance.NetworkID != request.NetworkID || instance.CredentialID != request.CredentialID || instance.Username != request.Username || instance.VCPU != request.VCPU || instance.IPv4 != request.IPv4 {
		return Instance{}, false, ErrInvalidInput
	}
	resource, err := request.Resources()
	if err != nil {
		return Instance{}, false, err
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Instance{}, false, fmt.Errorf("begin VM reservation: %w", err)
	}
	defer tx.Rollback()

	config, err := json.Marshal(request)
	if err != nil {
		return Instance{}, false, err
	}
	configDigest := sha256.Sum256(config)
	configHash := hex.EncodeToString(configDigest[:])
	var existingID, existingConfigHash string
	err = tx.QueryRowContext(ctx, `SELECT id,config_hash FROM vmlab_instances WHERE user_id=$1 AND idempotency_key=$2`, request.UserID, request.IdempotencyKey).Scan(&existingID, &existingConfigHash)
	if err == nil {
		if existingConfigHash != configHash {
			return Instance{}, false, ErrConflict
		}
		existing, getErr := scanInstance(tx.QueryRowContext(ctx, `SELECT id,user_id,COALESCE(host_id,''),task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,COALESCE(ipv4,''),credential_id,username,state,reason,created_at,updated_at FROM vmlab_instances WHERE id=$1`, existingID))
		if getErr != nil {
			return Instance{}, false, getErr
		}
		return existing, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Instance{}, false, fmt.Errorf("check VM idempotency key: %w", err)
	}
	var network Network
	var checked databaseTimestamp
	if err := tx.QueryRowContext(ctx, `SELECT id,cidr,gateway,pool_start,pool_end,state,last_checked_at,check_reason FROM vmlab_networks WHERE id=$1`, request.NetworkID).Scan(
		&network.ID, &network.CIDR, &network.Gateway, &network.PoolStart, &network.PoolEnd, &network.State, &checked, &network.CheckReason); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Instance{}, false, ErrNotFound
		}
		return Instance{}, false, fmt.Errorf("load reserved VM network: %w", err)
	}
	if network.State == "disabled" || (NetworkSpec{ID: network.ID, CIDR: network.CIDR, Gateway: network.Gateway, PoolStart: network.PoolStart, PoolEnd: network.PoolEnd}).Validate() != nil {
		return Instance{}, false, ErrUnavailable
	}
	requestedIPv4 := request.IPv4
	address, err := reserveIPv4(ctx, tx, network, requestedIPv4)
	if err != nil {
		return Instance{}, false, err
	}
	request.IPv4 = address
	instance.IPv4 = address

	result, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed+$1,
		memory_committed_bytes=memory_committed_bytes+$2,disk_committed_bytes=disk_committed_bytes+$3,updated_at=$4
		WHERE id='local' AND cpu_total>=cpu_host_reserve AND cpu_committed<=cpu_total-cpu_host_reserve-$1
		AND memory_total_bytes>=memory_host_reserve_bytes AND memory_committed_bytes<=memory_total_bytes-memory_host_reserve_bytes-$2
		AND disk_total_bytes>=disk_host_reserve_bytes AND disk_committed_bytes<=disk_total_bytes-disk_host_reserve_bytes-$3`,
		resource.CPUs, resource.MemoryBytes, resource.DiskBytes, time.Now().UTC())
	if err != nil {
		return Instance{}, false, fmt.Errorf("reserve VM capacity: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return Instance{}, false, err
	}
	if changed != 1 {
		return Instance{}, false, ErrNoCapacity
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO vmlab_instances
		(id,user_id,host_id,task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,ipv4,credential_id,username,state,reason,idempotency_key,config_hash,config_json,created_at,updated_at)
		VALUES($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,NULLIF($11,''),$12,$13,$14,'',$15,$16,$17,$18,$18)`,
		instance.ID, instance.UserID, instance.HostID, instance.TaskID, instance.Name, instance.ImageID,
		instance.VCPU, resource.MemoryBytes, resource.DiskBytes, instance.NetworkID, instance.IPv4,
		instance.CredentialID, instance.Username, StateReserved, request.IdempotencyKey, configHash, string(config), instance.CreatedAt.UTC())
	if err != nil {
		if isUniqueViolation(err) {
			return Instance{}, false, ErrConflict
		}
		return Instance{}, false, fmt.Errorf("persist VM reservation: %w", err)
	}
	instanceRoot := "instances/" + instance.ID + "/disks/"
	if _, err = tx.ExecContext(ctx, `INSERT INTO vmlab_disks
		(id,instance_id,kind,label,format,logical_bytes,path_key,backing_image_id,state,retained,created_at,updated_at)
		VALUES($1,$2,'system','system','qcow2',$3,$4,$5,'reserved',false,$6,$6)`, uuid.NewString(), instance.ID,
		int64(request.SystemDiskBytes), instanceRoot+"system.qcow2", instance.ImageID, instance.CreatedAt.UTC()); err != nil {
		return Instance{}, false, fmt.Errorf("reserve VM system disk metadata: %w", err)
	}
	for index, disk := range request.DataDisks {
		label := fmt.Sprintf("data-%02d", index+1)
		if _, err = tx.ExecContext(ctx, `INSERT INTO vmlab_disks
			(id,instance_id,kind,label,format,logical_bytes,path_key,backing_image_id,state,retained,created_at,updated_at)
			VALUES($1,$2,'data',$3,'qcow2',$4,$5,NULL,'reserved',false,$6,$6)`, uuid.NewString(), instance.ID, label,
			int64(disk.SizeBytes), instanceRoot+label+".qcow2", instance.CreatedAt.UTC()); err != nil {
			return Instance{}, false, fmt.Errorf("reserve VM data disk metadata: %w", err)
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO vmlab_ip_leases(network_id,address,instance_id,state,created_at) VALUES($1,$2,$3,'reserved',$4)`, request.NetworkID, address, instance.ID, instance.CreatedAt.UTC()); err != nil {
		if isUniqueViolation(err) {
			if requestedIPv4 == "" {
				return Instance{}, false, ErrAddressRace
			}
			return Instance{}, false, ErrConflict
		}
		return Instance{}, false, fmt.Errorf("reserve VM address: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Instance{}, false, fmt.Errorf("commit VM reservation: %w", err)
	}
	instance.State = StateReserved
	return instance, false, nil
}

func reserveIPv4(ctx context.Context, tx *sql.Tx, network Network, requested string) (string, error) {
	start, startErr := netip.ParseAddr(network.PoolStart)
	end, endErr := netip.ParseAddr(network.PoolEnd)
	if startErr != nil || endErr != nil || !start.Is4() || !end.Is4() || start.Compare(end) > 0 {
		return "", ErrInvalidInput
	}
	candidate := start
	if requested != "" {
		candidate, startErr = netip.ParseAddr(requested)
		if startErr != nil || !candidate.Is4() || candidate.Compare(start) < 0 || candidate.Compare(end) > 0 {
			return "", ErrInvalidInput
		}
	}
	for candidate.Compare(end) <= 0 {
		var occupied int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM vmlab_ip_leases WHERE network_id=$1 AND address=$2`, network.ID, candidate.String()).Scan(&occupied)
		if errors.Is(err, sql.ErrNoRows) {
			return candidate.String(), nil
		}
		if err != nil {
			return "", fmt.Errorf("check VM address lease: %w", err)
		}
		if requested != "" {
			return "", ErrConflict
		}
		candidate = candidate.Next()
	}
	return "", ErrNoCapacity
}

func (r *PostgresRepository) GetInstance(ctx context.Context, id string) (Instance, error) {
	if r == nil || r.DB == nil || id == "" {
		return Instance{}, ErrNotFound
	}
	item, err := scanInstance(r.DB.QueryRowContext(ctx, `SELECT id,user_id,COALESCE(host_id,''),task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,COALESCE(ipv4,''),credential_id,username,state,reason,created_at,updated_at FROM vmlab_instances WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Instance{}, ErrNotFound
	}
	return item, err
}

func (r *PostgresRepository) ListInstances(ctx context.Context, userID string) ([]Instance, error) {
	if r == nil || r.DB == nil {
		return nil, ErrUnavailable
	}
	query := `SELECT id,user_id,COALESCE(host_id,''),task_id,name,image_id,vcpu,memory_bytes,disk_bytes,network_id,COALESCE(ipv4,''),credential_id,username,state,reason,created_at,updated_at FROM vmlab_instances WHERE state<>'deleted'`
	args := []any{}
	if userID != "" {
		query += ` AND user_id=$1`
		args = append(args, userID)
	}
	query += ` ORDER BY created_at DESC`
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Instance{}
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *PostgresRepository) SetInstanceState(ctx context.Context, id string, state InstanceState, reason string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" {
		return ErrNotFound
	}
	if !validInstanceState(state) {
		return ErrInvalidInput
	}
	result, err := r.DB.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,updated_at=$3 WHERE id=$4`, state, reason, at.UTC(), id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) SetInstanceHostKey(ctx context.Context, id, key string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || len(key) > 1024 {
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	result, err := r.DB.ExecContext(ctx, `UPDATE vmlab_instances SET ssh_host_key=$1,updated_at=$2 WHERE id=$3`, key, at.UTC(), id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) SetInstanceHostKeyMaterial(ctx context.Context, id, publicKey, encryptedPrivateKey string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || len(publicKey) > 1024 || len(encryptedPrivateKey) > 8192 || publicKey == "" || encryptedPrivateKey == "" {
		return ErrInvalidInput
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	result, err := r.DB.ExecContext(ctx, `UPDATE vmlab_instances SET ssh_host_key=$1,ssh_host_key_private_enc=$2,updated_at=$3 WHERE id=$4 AND state='reserved' AND (ssh_host_key='' OR ssh_host_key=$1)`, publicKey, encryptedPrivateKey, at.UTC(), id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrConflict
	}
	return nil
}

func (r *PostgresRepository) GetInstanceHostKeyMaterial(ctx context.Context, id string) (string, string, error) {
	if r == nil || r.DB == nil || id == "" {
		return "", "", ErrNotFound
	}
	var publicKey, privateKey string
	err := r.DB.QueryRowContext(ctx, `SELECT ssh_host_key,ssh_host_key_private_enc FROM vmlab_instances WHERE id=$1`, id).Scan(&publicKey, &privateKey)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return publicKey, privateKey, err
}

func (r *PostgresRepository) MarkInstanceReady(ctx context.Context, id, hostID string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || hostID == "" {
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
	result, err := tx.ExecContext(ctx, `UPDATE vmlab_instances SET host_id=$1,state='ready',reason='',updated_at=$2 WHERE id=$3 AND state IN ('provisioning','running','ready') AND ssh_host_key<>''`, hostID, at.UTC(), id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE vmlab_ip_leases SET state='active' WHERE instance_id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE vmlab_disks SET state='active',updated_at=$1 WHERE instance_id=$2 AND state='reserved'`, at.UTC(), id); err != nil {
		return err
	}
	return tx.Commit()
}

func validInstanceState(state InstanceState) bool {
	switch state {
	case StateReserved, StateProvisioning, StateRunning, StateReady, StateStopped, StateFailed, StateDeleting, StateOrphaned, StateRetained, StateDeleted:
		return true
	default:
		return false
	}
}

// ReleaseReservation is allowed only before a VM disk or domain has been
// committed, or after the caller has independently verified full teardown.
// preserveDisks converts the released compute lease to stopped storage only.
func (r *PostgresRepository) ReleaseReservation(ctx context.Context, id string, preserveDisks bool) error {
	if r == nil || r.DB == nil {
		return ErrUnavailable
	}
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cpu uint32
	var memory, disk uint64
	var ipv4 string
	var state InstanceState
	err = tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes,disk_bytes,COALESCE(ipv4,''),state FROM vmlab_instances WHERE id=$1`, id).Scan(&cpu, &memory, &disk, &ipv4, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if preserveDisks && state == StateRetained {
		return tx.Commit()
	}
	if state != StateReserved && state != StateFailed && state != StateDeleting && state != StateStopped {
		return ErrConflict
	}
	// Full reclamation is destructive. The service may call this branch only
	// after the executor has independently confirmed that the domain is absent
	// and the managed data directory has been purged. Requiring the deleting
	// state prevents a caller from freeing SQL leases for a live/stopped VM.
	if !preserveDisks && state != StateDeleting {
		return ErrConflict
	}
	if preserveDisks {
		if state != StateDeleting {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=CASE WHEN cpu_committed >= $1 THEN cpu_committed-$1 ELSE 0 END,memory_committed_bytes=CASE WHEN memory_committed_bytes >= $2 THEN memory_committed_bytes-$2 ELSE 0 END,updated_at=$3 WHERE id='local'`, cpu, memory, time.Now().UTC())
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason='VM definition removed; disks retained',host_id=NULL,ssh_host_key='',ssh_host_key_private_enc='',updated_at=$2 WHERE id=$3`, StateRetained, time.Now().UTC(), id)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE vmlab_disks SET retained=true,state='retained',updated_at=$1 WHERE instance_id=$2`, time.Now().UTC(), id)
		}
		if err == nil && ipv4 != "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, id)
		}
	} else {
		if state == StateStopped {
			_, err = tx.ExecContext(ctx, `UPDATE vmlab_capacity SET disk_committed_bytes=CASE WHEN disk_committed_bytes >= $1 THEN disk_committed_bytes-$1 ELSE 0 END,updated_at=$2 WHERE id='local'`, disk, time.Now().UTC())
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=CASE WHEN cpu_committed >= $1 THEN cpu_committed-$1 ELSE 0 END,memory_committed_bytes=CASE WHEN memory_committed_bytes >= $2 THEN memory_committed_bytes-$2 ELSE 0 END,disk_committed_bytes=CASE WHEN disk_committed_bytes >= $3 THEN disk_committed_bytes-$3 ELSE 0 END,updated_at=$4 WHERE id='local'`, cpu, memory, disk, time.Now().UTC())
		}
		if err == nil && ipv4 != "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, id)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM vmlab_disks WHERE instance_id=$1`, id)
		}
		if err == nil {
			var result sql.Result
			result, err = tx.ExecContext(ctx, `DELETE FROM vmlab_instances WHERE id=$1 AND state='deleting'`, id)
			if err == nil {
				var changed int64
				changed, err = result.RowsAffected()
				if err == nil && changed != 1 {
					err = ErrConflict
				}
			}
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ReleaseUnstartedReservation returns SQL capacity and the reserved address
// after the caller has established that provisioning never created a domain
// or managed instance directory. It retains the failed instance/task history
// while removing only reservation rows and encrypted per-instance host-key
// material. This is intentionally separate from destructive VM deletion.
func (r *PostgresRepository) ReleaseUnstartedReservation(ctx context.Context, id, reason string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || len(reason) > 512 {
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
	var cpu uint32
	var memory, disk uint64
	var state InstanceState
	var hostID string
	err = tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes,disk_bytes,state,COALESCE(host_id,'') FROM vmlab_instances WHERE id=$1`, id).Scan(&cpu, &memory, &disk, &state, &hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if (state != StateReserved && state != StateProvisioning && state != StateOrphaned) || hostID != "" {
		return ErrConflict
	}
	var active string
	err = tx.QueryRowContext(ctx, `SELECT task_id FROM vmlab_operations WHERE instance_id=$1 AND state='active' LIMIT 1`, id).Scan(&active)
	if err == nil {
		return ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed-$1,memory_committed_bytes=memory_committed_bytes-$2,disk_committed_bytes=disk_committed_bytes-$3,updated_at=$4
		WHERE id='local' AND cpu_committed >= $1 AND memory_committed_bytes >= $2 AND disk_committed_bytes >= $3`, cpu, memory, disk, at.UTC())
	if err != nil {
		return err
	}
	if changed, rowsErr := result.RowsAffected(); rowsErr != nil {
		return rowsErr
	} else if changed != 1 {
		return ErrNoCapacity
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_disks WHERE instance_id=$1`, id); err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,ipv4=NULL,ssh_host_key='',ssh_host_key_private_enc='',updated_at=$3 WHERE id=$4 AND state IN ('reserved','provisioning','orphaned') AND COALESCE(host_id,'')=''`, StateFailed, reason, at.UTC(), id)
	if err != nil {
		return err
	}
	if changed, rowsErr := result.RowsAffected(); rowsErr != nil {
		return rowsErr
	} else if changed != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

// MarkOrphanedCreateFailedPreservingData settles a terminal create task when
// libvirt proves the domain absent but executor inspection finds managed VM
// files. It frees compute and IP reservations while retaining committed disk
// capacity and data so the user can explicitly keep or purge them afterward.
func (r *PostgresRepository) MarkOrphanedCreateFailedPreservingData(ctx context.Context, id, reason string, at time.Time) error {
	if r == nil || r.DB == nil || id == "" || len(reason) > 512 {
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
	var cpu uint32
	var memory uint64
	var state InstanceState
	var hostID string
	if err := tx.QueryRowContext(ctx, `SELECT vcpu,memory_bytes,state,COALESCE(host_id,'') FROM vmlab_instances WHERE id=$1`, id).Scan(&cpu, &memory, &state, &hostID); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if state != StateOrphaned || hostID != "" {
		return ErrConflict
	}
	var active string
	if err := tx.QueryRowContext(ctx, `SELECT task_id FROM vmlab_operations WHERE instance_id=$1 AND state='active' LIMIT 1`, id).Scan(&active); err == nil {
		return ErrConflict
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed-$1,memory_committed_bytes=memory_committed_bytes-$2,updated_at=$3
		WHERE id='local' AND cpu_committed >= $1 AND memory_committed_bytes >= $2`, cpu, memory, at.UTC())
	if err != nil {
		return err
	}
	if changed, rowsErr := result.RowsAffected(); rowsErr != nil {
		return rowsErr
	} else if changed != 1 {
		return ErrNoCapacity
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vmlab_ip_leases WHERE instance_id=$1`, id); err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1,reason=$2,ipv4=NULL,ssh_host_key='',ssh_host_key_private_enc='',updated_at=$3 WHERE id=$4 AND state='orphaned' AND COALESCE(host_id,'')=''`, StateFailed, reason, at.UTC(), id)
	if err != nil {
		return err
	}
	if changed, rowsErr := result.RowsAffected(); rowsErr != nil {
		return rowsErr
	} else if changed != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) && postgresErr.Code == "23505" {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate key")
}

func isTransientTransactionError(err error) bool {
	if err == nil {
		return false
	}
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) && (postgresErr.Code == "40001" || postgresErr.Code == "40P01") {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "database is locked") || strings.Contains(lower, "database table is locked") || strings.Contains(lower, "serialization failure")
}

type rowScanner interface{ Scan(dest ...any) error }

// databaseTimestamp accepts both native timestamp values returned by SQLite
// and the RFC3339 text returned by the PostgreSQL compatibility adapter.
// Keeping the conversion at the repository boundary prevents driver-specific
// time representations from leaking into domain models.
type databaseTimestamp struct {
	Time  time.Time
	Valid bool
}

func (timestamp *databaseTimestamp) Scan(source any) error {
	if timestamp == nil {
		return errors.New("cannot scan timestamp into nil receiver")
	}
	if source == nil {
		timestamp.Time, timestamp.Valid = time.Time{}, false
		return nil
	}
	var parsed time.Time
	switch value := source.(type) {
	case time.Time:
		parsed = value
	case string:
		var err error
		parsed, err = parseDatabaseTimestamp(value)
		if err != nil {
			return err
		}
	case []byte:
		var err error
		parsed, err = parseDatabaseTimestamp(string(value))
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("cannot scan %T into database timestamp", source)
	}
	timestamp.Time, timestamp.Valid = parsed, true
	return nil
}

func parseDatabaseTimestamp(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid database timestamp")
}

func scanInstance(row rowScanner) (Instance, error) {
	var item Instance
	var createdAt, updatedAt databaseTimestamp
	err := row.Scan(&item.ID, &item.UserID, &item.HostID, &item.TaskID, &item.Name, &item.ImageID, &item.VCPU, &item.MemoryBytes,
		&item.DiskBytes, &item.NetworkID, &item.IPv4, &item.CredentialID, &item.Username, &item.State, &item.Reason, &createdAt, &updatedAt)
	if err != nil {
		return Instance{}, err
	}
	if !createdAt.Valid || !updatedAt.Valid {
		return Instance{}, errors.New("VM instance timestamp is null")
	}
	item.CreatedAt, item.UpdatedAt = createdAt.Time.UTC(), updatedAt.Time.UTC()
	return item, nil
}
