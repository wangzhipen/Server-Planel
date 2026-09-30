package vmlab

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func testRepository(t *testing.T) (*PostgresRepository, context.Context) {
	t.Helper()
	dsn := fmt.Sprintf("file:vmlab-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = db.Close() })
	for _, statement := range []string{
		`CREATE TABLE vmlab_capacity(id TEXT PRIMARY KEY,cpu_total INTEGER NOT NULL,cpu_host_reserve INTEGER NOT NULL,cpu_committed INTEGER NOT NULL,memory_total_bytes INTEGER NOT NULL,memory_host_reserve_bytes INTEGER NOT NULL,memory_committed_bytes INTEGER NOT NULL,disk_total_bytes INTEGER NOT NULL,disk_host_reserve_bytes INTEGER NOT NULL,disk_committed_bytes INTEGER NOT NULL,measured_at DATETIME NOT NULL,updated_at DATETIME NOT NULL)`,
		`CREATE TABLE vmlab_images(id TEXT PRIMARY KEY)`,
		`INSERT INTO vmlab_images(id) VALUES('ubuntu-24.04-minimal-amd64')`,
		`CREATE TABLE vmlab_networks(id TEXT PRIMARY KEY,cidr TEXT NOT NULL UNIQUE,gateway TEXT NOT NULL,pool_start TEXT NOT NULL,pool_end TEXT NOT NULL,state TEXT NOT NULL,domain_name TEXT NOT NULL UNIQUE,last_checked_at DATETIME,check_reason TEXT NOT NULL DEFAULT '',created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL)`,
		`CREATE TABLE vmlab_instances(id TEXT PRIMARY KEY,user_id TEXT NOT NULL,host_id TEXT,task_id TEXT NOT NULL,name TEXT NOT NULL,image_id TEXT NOT NULL,vcpu INTEGER NOT NULL,memory_bytes INTEGER NOT NULL,disk_bytes INTEGER NOT NULL,network_id TEXT NOT NULL,ipv4 TEXT,credential_id TEXT NOT NULL,username TEXT NOT NULL,ssh_host_key TEXT NOT NULL DEFAULT '',ssh_host_key_private_enc TEXT NOT NULL DEFAULT '',state TEXT NOT NULL,reason TEXT NOT NULL,idempotency_key TEXT NOT NULL,config_hash TEXT NOT NULL,config_json TEXT NOT NULL,created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL,UNIQUE(user_id,idempotency_key))`,
		`CREATE UNIQUE INDEX vmlab_instances_active_name_unique ON vmlab_instances(name) WHERE state <> 'deleted'`,
		`CREATE TABLE vmlab_ip_leases(network_id TEXT NOT NULL,address TEXT NOT NULL,instance_id TEXT NOT NULL,state TEXT NOT NULL,created_at DATETIME NOT NULL,PRIMARY KEY(network_id,address),UNIQUE(instance_id))`,
		`CREATE TABLE vmlab_disks(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,kind TEXT NOT NULL,label TEXT NOT NULL,format TEXT NOT NULL,logical_bytes INTEGER NOT NULL,path_key TEXT NOT NULL UNIQUE,backing_image_id TEXT,state TEXT NOT NULL,retained INTEGER NOT NULL,created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL,UNIQUE(instance_id,label))`,
		`CREATE TABLE tasks(id TEXT PRIMARY KEY)`,
		`CREATE TABLE vmlab_operations(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,task_id TEXT NOT NULL UNIQUE,operation TEXT NOT NULL,idempotency_key TEXT NOT NULL UNIQUE,phase TEXT NOT NULL,checkpoint TEXT NOT NULL DEFAULT '',state TEXT NOT NULL,payload_json TEXT NOT NULL DEFAULT '{}',reason TEXT NOT NULL DEFAULT '',created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewPostgresRepository(db)
	ctx := context.Background()
	if _, err := repo.CreateNetwork(ctx, NetworkSpec{ID: "default-nat", CIDR: "10.77.0.0/24", Gateway: "10.77.0.1", PoolStart: "10.77.0.20", PoolEnd: "10.77.0.200"}); err != nil {
		t.Fatal(err)
	}
	capacity := HostCapacity{CPUTotal: 8, CPUHostReserve: 4, MemoryTotalBytes: 16 << 30, MemoryHostReserveBytes: 8 << 30, DiskTotalBytes: 100 << 30, DiskHostReserveBytes: 40 << 30}
	if err := repo.ObserveCapacity(ctx, capacity, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return repo, ctx
}

func TestGetCapacityParsesPostgresCompatibilityTimestamp(t *testing.T) {
	repo, ctx := testRepository(t)
	if _, err := repo.DB.ExecContext(ctx, `DROP TABLE vmlab_capacity`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `CREATE TABLE vmlab_capacity(
		id TEXT PRIMARY KEY,cpu_total INTEGER NOT NULL,cpu_host_reserve INTEGER NOT NULL,cpu_committed INTEGER NOT NULL,
		memory_total_bytes INTEGER NOT NULL,memory_host_reserve_bytes INTEGER NOT NULL,memory_committed_bytes INTEGER NOT NULL,
		disk_total_bytes INTEGER NOT NULL,disk_host_reserve_bytes INTEGER NOT NULL,disk_committed_bytes INTEGER NOT NULL,
		measured_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	wantMeasured := time.Date(2026, time.September, 27, 3, 32, 18, 479590000, time.FixedZone("UTC+8", 8*60*60)).UTC()
	stamp := wantMeasured.Format(time.RFC3339Nano)
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO vmlab_capacity VALUES('local',4,2,0,3953963008,1976981504,0,18238930944,13070397440,0,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	capacity, measured, err := repo.GetCapacity(ctx)
	if err != nil {
		t.Fatalf("GetCapacity rejected the timestamp representation used by the PostgreSQL bridge: %v", err)
	}
	if measured != wantMeasured || capacity.CPUTotal != 4 || capacity.MemoryTotalBytes != 3953963008 {
		t.Fatalf("capacity=%+v measured=%s; want cpu=4 memory=3953963008 measured=%s", capacity, measured, wantMeasured)
	}
}

func TestInstanceAndNetworkReadsParsePostgresCompatibilityTimestamps(t *testing.T) {
	dsn := fmt.Sprintf("file:vmlab-text-timestamps-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewPostgresRepository(db)
	want := time.Date(2026, time.September, 27, 4, 5, 6, 123456789, time.UTC)
	stamp := want.Format(time.RFC3339Nano)
	if _, err := db.Exec(`CREATE TABLE vmlab_networks(id TEXT,cidr TEXT,gateway TEXT,pool_start TEXT,pool_end TEXT,state TEXT,last_checked_at TEXT,check_reason TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO vmlab_networks VALUES('default-nat','10.77.0.0/24','10.77.0.1','10.77.0.20','10.77.0.200','ready',?,'')`, stamp); err != nil {
		t.Fatal(err)
	}
	network, err := repo.GetNetwork(context.Background(), "default-nat")
	if err != nil || !network.CheckedAt.Equal(want) {
		t.Fatalf("GetNetwork=%+v err=%v; want checkedAt %s", network, err, want)
	}
	networks, err := repo.ListNetworks(context.Background())
	if err != nil || len(networks) != 1 || !networks[0].CheckedAt.Equal(want) {
		t.Fatalf("ListNetworks=%+v err=%v; want one checked network at %s", networks, err, want)
	}
	rows, err := db.Query(`SELECT 'instance-id','user-id','','task-id','vm','ubuntu-24.04-minimal-amd64',1,1073741824,4294967296,'default-nat','10.77.0.20','credential','ubuntu','failed','preflight',?,?`, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("text timestamp instance fixture returned no row")
	}
	instance, err := scanInstance(rows)
	if err != nil || !instance.CreatedAt.Equal(want) || !instance.UpdatedAt.Equal(want) {
		t.Fatalf("scanInstance=%+v err=%v; want timestamps %s", instance, err, want)
	}
}

func TestPowerOperationsReserveCapacitySerializeAndReconcile(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.25"
	instanceID := "00000000-0000-4000-8000-000000000025"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed-$1,memory_committed_bytes=memory_committed_bytes-$2 WHERE id='local'`, instance.VCPU, instance.MemoryBytes); err != nil {
		t.Fatal(err)
	}
	startTask := "00000000-0000-4000-8000-000000000125"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, startTask); err != nil {
		t.Fatal(err)
	}
	ownerKey := "u1:start:test-power-start-0001"
	if _, replayed, err := repo.BeginPowerOperation(ctx, instanceID, startTask, "u1", PowerStart, ownerKey, time.Now().UTC()); err != nil || replayed {
		t.Fatalf("start claim replayed=%v err=%v", replayed, err)
	}
	if _, replayed, err := repo.BeginPowerOperation(ctx, instanceID, startTask, "u1", PowerStart, ownerKey, time.Now().UTC()); err != nil || !replayed {
		t.Fatalf("idempotent start claim replayed=%v err=%v", replayed, err)
	}
	stopTask := "00000000-0000-4000-8000-000000000126"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, stopTask); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.BeginPowerOperation(ctx, instanceID, stopTask, "u1", PowerStop, "u1:stop:test-power-stop-0001", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("competing stop while start is active error=%v, want conflict", err)
	}
	if err := repo.FinishPowerOperation(ctx, instanceID, startTask, PowerReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginPowerOperation(ctx, instanceID, stopTask, "u1", PowerStop, "u1:stop:test-power-stop-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("stop claim replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishPowerOperation(ctx, instanceID, stopTask, PowerStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.FinishPowerOperation(ctx, instanceID, stopTask, PowerStopped, "", time.Now().UTC()); err != nil {
		t.Fatalf("repeated durable completion should be idempotent: %v", err)
	}
	got, err := repo.GetInstance(ctx, instanceID)
	if err != nil || got.State != StateStopped {
		t.Fatalf("instance=%+v err=%v, want stopped", got, err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != instance.DiskBytes {
		t.Fatalf("capacity=%+v err=%v; stop should free compute and retain disk commitment", capacity, err)
	}
}

func TestPowerOperationRejectsDifferentOwnerAndKeepsAmbiguousClaimActive(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.26"
	instanceID := "00000000-0000-4000-8000-000000000026"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1 WHERE id=$2`, StateStopped, instanceID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=0,memory_committed_bytes=0 WHERE id='local'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, "00000000-0000-4000-8000-000000000226"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.BeginPowerOperation(ctx, instanceID, "00000000-0000-4000-8000-000000000226", "u2", PowerStart, "u2:start:test-power-deny-0001", time.Now().UTC()); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("another user's VM operation error=%v, want forbidden", err)
	}
}

func testInstance(id string, request CreateRequest) Instance {
	resources, _ := request.Resources()
	now := time.Now().UTC()
	return Instance{ID: id, UserID: request.UserID, TaskID: "task-" + id, Name: request.Name, ImageID: request.ImageID, VCPU: request.VCPU,
		MemoryBytes: resources.MemoryBytes, DiskBytes: resources.DiskBytes, NetworkID: request.NetworkID, IPv4: request.IPv4,
		CredentialID: request.CredentialID, Username: request.Username, State: StateReserved, CreatedAt: now, UpdatedAt: now}
}

func TestReservationIsAtomicAndIdempotent(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.20"
	firstID := "00000000-0000-4000-8000-000000000001"
	first, replayed, err := repo.ReserveInstance(ctx, testInstance(firstID, request), request)
	if err != nil || replayed || first.ID != firstID || first.State != StateReserved {
		t.Fatalf("first reservation: instance=%+v replayed=%v err=%v", first, replayed, err)
	}
	replayRequest := request
	replayInstance := testInstance("00000000-0000-4000-8000-000000000002", replayRequest)
	replay, replayed, err := repo.ReserveInstance(ctx, replayInstance, replayRequest)
	if err != nil || !replayed || replay.ID != first.ID {
		t.Fatalf("idempotent replay: instance=%+v replayed=%v err=%v", replay, replayed, err)
	}
	conflictingReplay := replayRequest
	conflictingReplay.MemoryBytes += GiB
	if _, _, err := repo.ReserveInstance(ctx, testInstance("00000000-0000-4000-8000-000000000003", conflictingReplay), conflictingReplay); !errors.Is(err, ErrConflict) {
		t.Fatalf("same idempotency key with changed configuration error=%v, want ErrConflict", err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if capacity.CPUCommitted != 2 || capacity.MemoryCommittedBytes != 2<<30 || capacity.DiskCommittedBytes != 30<<30 {
		t.Fatalf("replay charged resources twice: %+v", capacity)
	}
	var diskCount int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1`, first.ID).Scan(&diskCount); err != nil || diskCount != 2 {
		t.Fatalf("system/data disk reservations=%d err=%v", diskCount, err)
	}
}

func TestVMHostFileRootsAreScopedToItsPersistedReadyInstance(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-file-roots", "10.77.0.45"
	const instanceID = "00000000-0000-4000-8000-000000000045"
	_, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceHostKey(ctx, instanceID, "ssh-ed25519 AAAA", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateRunning, "SSH verification pending", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const hostID = "host-vm-00000000-0000-4000-8000-000000000045"
	service := &Service{Repository: repo}
	if roots, managed := service.RootsForHost(hostID); !managed || len(roots) != 0 {
		t.Fatalf("running but unverified VM must not advertise Direct Files: roots=%v managed=%v", roots, managed)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateProvisioning, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkInstanceReady(ctx, instanceID, hostID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	roots, managed := service.RootsForHost(hostID)
	if !managed || len(roots) != 1 || roots[0] != "/home/ubuntu" {
		t.Fatalf("ready VM roots=%v managed=%v", roots, managed)
	}
	if roots, managed := service.RootsForHost("host-vm-not-a-uuid"); !managed || len(roots) != 0 {
		t.Fatalf("malformed managed VM host roots=%v managed=%v", roots, managed)
	}
	if roots, managed := service.RootsForHost("ordinary-host"); managed || len(roots) != 0 {
		t.Fatalf("ordinary host roots=%v managed=%v", roots, managed)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if roots, managed := service.RootsForHost(hostID); !managed || len(roots) != 0 {
		t.Fatalf("stopped VM must not advertise file access: roots=%v managed=%v", roots, managed)
	}
}

func TestReservationRejectsDuplicateIPAndDoesNotChargeBudget(t *testing.T) {
	repo, ctx := testRepository(t)
	first := testCreateRequest()
	first.UserID, first.IPv4 = "u1", "10.77.0.21"
	if _, _, err := repo.ReserveInstance(ctx, testInstance("00000000-0000-4000-8000-000000000001", first), first); err != nil {
		t.Fatal(err)
	}
	second := testCreateRequest()
	second.UserID, second.Name, second.IdempotencyKey, second.IPv4 = "u2", "dev-vm-2", "create-request-2", first.IPv4
	if _, _, err := repo.ReserveInstance(ctx, testInstance("00000000-0000-4000-8000-000000000002", second), second); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate IP error=%v, want ErrConflict", err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if capacity.CPUCommitted != 2 || capacity.DiskCommittedBytes != 30<<30 {
		t.Fatalf("rejected address reservation changed budget: %+v", capacity)
	}
}

func TestReservationAutomaticallyAllocatesUniqueAddresses(t *testing.T) {
	repo, ctx := testRepository(t)
	first := testCreateRequest()
	first.UserID, first.Name, first.IdempotencyKey = "u1", "auto-vm-1", "auto-request-1"
	firstInstance, replayed, err := repo.ReserveInstance(ctx, testInstance("00000000-0000-4000-8000-000000000011", first), first)
	if err != nil || replayed || firstInstance.IPv4 != "10.77.0.20" {
		t.Fatalf("first automatic lease: instance=%+v replayed=%v err=%v", firstInstance, replayed, err)
	}
	second := testCreateRequest()
	second.UserID, second.Name, second.IdempotencyKey = "u2", "auto-vm-2", "auto-request-2"
	secondInstance, replayed, err := repo.ReserveInstance(ctx, testInstance("00000000-0000-4000-8000-000000000012", second), second)
	if err != nil || replayed || secondInstance.IPv4 != "10.77.0.21" {
		t.Fatalf("second automatic lease: instance=%+v replayed=%v err=%v", secondInstance, replayed, err)
	}
}

func TestNetworkCreationRejectsOverlappingSubnet(t *testing.T) {
	repo, ctx := testRepository(t)
	_, err := repo.CreateNetwork(ctx, NetworkSpec{ID: "overlapping-nat", CIDR: "10.77.0.128/25", Gateway: "10.77.0.129", PoolStart: "10.77.0.130", PoolEnd: "10.77.0.200"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("overlapping network error=%v, want ErrConflict", err)
	}
	items, err := repo.ListNetworks(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("overlap rejection persisted a network: items=%+v err=%v", items, err)
	}
}

func TestReservationReleaseKeepsOrDeletesDiskCommitmentAtomically(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.31"
	instanceID := "00000000-0000-4000-8000-000000000031"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateFailed, "safe preflight failure", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateDeleting, "retained disk delete", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReleaseReservation(ctx, instanceID, true); err != nil {
		t.Fatal(err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 30<<30 {
		t.Fatalf("retained disks should hold only disk commitment: capacity=%+v err=%v", capacity, err)
	}
	var retained int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1 AND retained=1 AND state='retained'`, instanceID).Scan(&retained); err != nil || retained != 2 {
		t.Fatalf("retained disk metadata count=%d err=%v", retained, err)
	}
	if err := repo.ReleaseReservation(ctx, instanceID, true); err != nil {
		t.Fatalf("releasing stopped compute twice must be idempotent: %v", err)
	}
	if err := repo.ReleaseReservation(ctx, instanceID, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("full teardown must require a deleting state after independent executor verification, got %v", err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateDeleting, "full teardown verified", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReleaseReservation(ctx, instanceID, false); err != nil {
		t.Fatal(err)
	}
	capacity, _, err = repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("full teardown should return all commitment: capacity=%+v err=%v", capacity, err)
	}
	var remaining int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1`, instanceID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("disk metadata remained after verified teardown: count=%d err=%v", remaining, err)
	}
	if _, err := repo.GetInstance(ctx, instanceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("full teardown must remove the VM record only after verification; err=%v", err)
	}
}

func TestReleaseUnstartedReservationReturnsCapacityAndKeepsFailureRecord(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-unstarted", "10.77.0.32"
	instanceID := "00000000-0000-4000-8000-000000000032"
	_, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateProvisioning, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReleaseUnstartedReservation(ctx, instanceID, "verified absent before side effects", time.Now().UTC()); err != nil {
		t.Fatalf("release after absent-domain and absent-data verification: %v", err)
	}
	failed, err := repo.GetInstance(ctx, instanceID)
	if err != nil || failed.State != StateFailed || failed.IPv4 != "" || failed.Reason != "verified absent before side effects" {
		t.Fatalf("failed history=%+v err=%v", failed, err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("capacity reservation leaked: %+v err=%v", capacity, err)
	}
	var leases, disks int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_ip_leases WHERE instance_id=$1`, instanceID).Scan(&leases); err != nil {
		t.Fatal(err)
	}
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1`, instanceID).Scan(&disks); err != nil {
		t.Fatal(err)
	}
	if leases != 0 || disks != 0 {
		t.Fatalf("unstarted reservations remained: leases=%d disks=%d", leases, disks)
	}
	if err := repo.ReleaseUnstartedReservation(ctx, instanceID, "duplicate reconciliation", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate reconciliation must not subtract another reservation: %v", err)
	}
}

func TestDeleteLifecycleRetainsOrPurgesOnlyAfterVerifiedOutcome(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-delete", "10.77.0.41"
	instanceID := "00000000-0000-4000-8000-000000000041"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const retainTask = "00000000-0000-4000-8000-000000000141"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, retainTask); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, retainTask, "u-delete", DeleteKeepDisks, "delete-retain-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("begin retained deletion replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, retainTask, DeleteUnknown, "executor disconnected", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != instance.VCPU || capacity.MemoryCommittedBytes != instance.MemoryBytes || capacity.DiskCommittedBytes != instance.DiskBytes {
		t.Fatalf("unverified deletion must retain all resource commitments: %+v err=%v", capacity, err)
	}
	if _, _, err := repo.BeginDeleteOperation(ctx, instanceID, "00000000-0000-4000-8000-000000000142", "u-delete", DeleteKeepDisks, "delete-retain-0002", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("orphaned VM must not be destructively retried without reconciliation; err=%v", err)
	}
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_instances SET state=$1 WHERE id=$2`, StateDeleting, instanceID); err != nil {
		t.Fatal(err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, retainTask, DeleteRetained, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	retained, err := repo.GetInstance(ctx, instanceID)
	// Deleting the workspace Host removes the live Host link. Keep the credential
	// reference on the instance tombstone: credentials are separately owned and
	// may be shared, while the FK and audit/history record must remain intact.
	if err != nil || retained.State != StateRetained || retained.HostID != "" || retained.CredentialID != request.CredentialID {
		t.Fatalf("retained instance=%+v err=%v", retained, err)
	}
	capacity, _, err = repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != instance.DiskBytes {
		t.Fatalf("retained deletion should release compute but keep storage: %+v err=%v", capacity, err)
	}
	var leases, retainedDisks int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_ip_leases WHERE instance_id=$1`, instanceID).Scan(&leases); err != nil {
		t.Fatal(err)
	}
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1 AND retained=1 AND state='retained'`, instanceID).Scan(&retainedDisks); err != nil {
		t.Fatal(err)
	}
	if leases != 0 || retainedDisks != 2 {
		t.Fatalf("retained deletion leases=%d retainedDisks=%d; want 0 and 2", leases, retainedDisks)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, retainTask, DeleteRetained, "", time.Now().UTC()); err != nil {
		t.Fatalf("same verified outcome should be idempotent: %v", err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, retainTask, DeletePurged, "", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("settled retained operation must reject a conflicting purge outcome, got %v", err)
	}

	const purgeTask = "00000000-0000-4000-8000-000000000143"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, purgeTask); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, purgeTask, "u-delete", DeletePurge, "delete-purge-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("begin purge replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, purgeTask, DeletePurged, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	capacity, _, err = repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("verified purge should release all commitments: %+v err=%v", capacity, err)
	}
	deleted, err := repo.GetInstance(ctx, instanceID)
	if err != nil || deleted.State != StateDeleted || deleted.HostID != "" || deleted.CredentialID != request.CredentialID {
		t.Fatalf("purged VM tombstone=%+v err=%v", deleted, err)
	}
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_disks WHERE instance_id=$1`, instanceID).Scan(&retainedDisks); err != nil || retainedDisks != 0 {
		t.Fatalf("purged disk metadata count=%d err=%v", retainedDisks, err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, purgeTask, DeleteRetained, "", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("settled purged operation must reject a conflicting retain outcome, got %v", err)
	}
}

func TestPurgedVMLabNameCanBeReusedWithoutRemovingTombstone(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.Name, request.IdempotencyKey, request.IPv4 = "u-reuse", "reusable-vm", "create-reuse-0001", "10.77.0.52"
	const firstID = "00000000-0000-4000-8000-000000000052"
	first, _, err := repo.ReserveInstance(ctx, testInstance(firstID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, firstID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const purgeTask = "00000000-0000-4000-8000-000000000152"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, purgeTask); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginDeleteOperation(ctx, firstID, purgeTask, request.UserID, DeletePurge, "delete-reuse-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("begin purge replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishDeleteOperation(ctx, firstID, purgeTask, DeletePurged, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	deleted, err := repo.GetInstance(ctx, firstID)
	if err != nil || deleted.State != StateDeleted {
		t.Fatalf("purged tombstone=%+v err=%v", deleted, err)
	}
	request.IdempotencyKey = "create-reuse-0002"
	request.IPv4 = ""
	const secondID = "00000000-0000-4000-8000-000000000053"
	second, replayed, err := repo.ReserveInstance(ctx, testInstance(secondID, request), request)
	if err != nil || replayed || second.ID != secondID || second.Name != first.Name || second.IPv4 != "10.77.0.20" {
		t.Fatalf("reuse after verified purge instance=%+v replayed=%v err=%v", second, replayed, err)
	}

	request.UserID, request.IdempotencyKey = "another-user", "create-reuse-0003"
	const thirdID = "00000000-0000-4000-8000-000000000054"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(thirdID, request), request); !errors.Is(err, ErrConflict) {
		t.Fatalf("same name must remain unique while an instance is live; error=%v", err)
	}
	deleted, err = repo.GetInstance(ctx, firstID)
	if err != nil || deleted.State != StateDeleted {
		t.Fatalf("name reuse modified historical tombstone=%+v err=%v", deleted, err)
	}
}

func TestBeginDeleteOperationCanClaimOrphanedInstanceForGuardedServiceFlow(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-orphan-delete", "10.77.0.61"
	const instanceID = "00000000-0000-4000-8000-000000000061"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "create Task Center 已终止，等待受控清理", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const taskID = "00000000-0000-4000-8000-000000000161"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	claimed, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, taskID, request.UserID, DeletePurge, "orphan-delete-guarded-1", time.Now().UTC())
	if err != nil || replayed || claimed.State != StateDeleting {
		t.Fatalf("orphaned deletion claim=%+v replayed=%v err=%v", claimed, replayed, err)
	}
	if err := repo.CancelDeleteOperation(ctx, instanceID, taskID, time.Now().UTC()); err != nil {
		t.Fatalf("cancel before executor side effects: %v", err)
	}
	updated, err := repo.GetInstance(ctx, instanceID)
	if err != nil || updated.State != StateOrphaned {
		t.Fatalf("cancelled orphaned instance=%+v err=%v", updated, err)
	}
}

func TestOrphanedCreateDeleteReleasesComputeCommitmentExactlyOnce(t *testing.T) {
	for _, mode := range []DeleteMode{DeleteKeepDisks, DeletePurge} {
		t.Run(string(mode), func(t *testing.T) {
			repo, ctx := testRepository(t)
			request := testCreateRequest()
			request.UserID = "u-orphan-delete-" + string(mode)
			request.IPv4 = "10.77.0.71"
			request.IdempotencyKey = "orphan-delete-" + string(mode)
			instanceID := "00000000-0000-4000-8000-000000000071"
			instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "terminal failed create retained resources", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			const taskID = "00000000-0000-4000-8000-000000000171"
			if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
				t.Fatal(err)
			}
			if _, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, taskID, request.UserID, mode, "orphan-delete-ledger-"+string(mode), time.Now().UTC()); err != nil || replayed {
				t.Fatalf("begin orphan deletion replayed=%v err=%v", replayed, err)
			}
			outcome := DeleteRetained
			wantDisk := instance.DiskBytes
			if mode == DeletePurge {
				outcome = DeletePurged
				wantDisk = 0
			}
			if err := repo.FinishDeleteOperation(ctx, instanceID, taskID, outcome, "", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			capacity, _, err := repo.GetCapacity(ctx)
			if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != wantDisk {
				t.Fatalf("orphan deletion capacity=%+v err=%v want disk=%d", capacity, err, wantDisk)
			}
			if err := repo.FinishDeleteOperation(ctx, instanceID, taskID, outcome, "", time.Now().UTC()); err != nil {
				t.Fatalf("idempotent settlement: %v", err)
			}
			capacity, _, err = repo.GetCapacity(ctx)
			if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != wantDisk {
				t.Fatalf("idempotent replay changed capacity=%+v err=%v", capacity, err)
			}
		})
	}
}

func TestCancelDeleteOperationRequiresInstanceCompareAndSet(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-cancel-delete", "10.77.0.51"
	instanceID := "00000000-0000-4000-8000-000000000051"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const taskID = "00000000-0000-4000-8000-000000000151"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, taskID, request.UserID, DeleteKeepDisks, "delete-cancel-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("begin delete replayed=%v err=%v", replayed, err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "state changed while queued", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.CancelDeleteOperation(ctx, instanceID, taskID, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel must fail if the expected deleting state changed, got %v", err)
	}
	activeTask, _, err := repo.ActiveDeleteOperation(ctx, instanceID)
	if err != nil || activeTask != taskID {
		t.Fatalf("failed cancellation must preserve active operation: task=%q err=%v", activeTask, err)
	}
}

func TestConcurrentReservationsCannotExceedCommittedBudget(t *testing.T) {
	repo, ctx := testRepository(t)
	const count = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for n := 0; n < count; n++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			request := testCreateRequest()
			request.UserID = fmt.Sprintf("u-%d", index)
			request.Name = fmt.Sprintf("vm-%d", index)
			request.IdempotencyKey = fmt.Sprintf("create-request-%d", index)
			instance := testInstance(fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1), request)
			_, _, err := repo.ReserveInstance(ctx, instance, request)
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}(n)
	}
	wg.Wait()
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if success > 2 || capacity.CPUCommitted > 4 || capacity.MemoryCommittedBytes > 8<<30 || capacity.DiskCommittedBytes > 60<<30 {
		t.Fatalf("concurrent requests oversubscribed capacity: accepted=%d capacity=%+v", success, capacity)
	}
	if success != 2 {
		t.Fatalf("only two reservations fit; got %d (first contention error may need bounded retry)", success)
	}
}
