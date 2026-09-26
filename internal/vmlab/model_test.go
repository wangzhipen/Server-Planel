package vmlab

import (
	"errors"
	"strings"
	"testing"
)

func TestOfficialImageCataloguePinsVerifiedUbuntuMinimal(t *testing.T) {
	images := OfficialImages()
	if len(images) != 1 {
		t.Fatalf("initial catalogue must expose only the end-to-end verified image, got %d", len(images))
	}
	image := images[0]
	if image.ID != "ubuntu-24.04-minimal-amd64" || image.Format != "qcow2" || image.Architecture != "amd64" {
		t.Fatalf("unexpected image identity: %+v", image)
	}
	if !strings.HasPrefix(image.SourceURL, "https://cloud-images.ubuntu.com/minimal/releases/noble/release-20260905/") {
		t.Fatalf("image must use an immutable official release URL: %q", image.SourceURL)
	}
	if image.SHA256 != "46b0dbaffa6950a7da5ff2dc5ed34c46084610b3b6d1fae8f1ec2d7e953984a3" {
		t.Fatalf("image checksum is not the verified official digest: %q", image.SHA256)
	}
	if err := image.Validate(); err != nil {
		t.Fatalf("official image failed validation: %v", err)
	}
}

func TestImageRejectsUntrustedOriginAndRollingRelease(t *testing.T) {
	image := OfficialImages()[0]
	image.SourceURL = "https://images.example.invalid/ubuntu.img"
	if err := image.Validate(); err == nil {
		t.Fatal("untrusted image origin was accepted")
	}
	image = OfficialImages()[0]
	image.SourceURL = "https://cloud-images.ubuntu.com/minimal/releases/noble/release/ubuntu.img"
	if err := image.Validate(); err == nil {
		t.Fatal("rolling release URL was accepted")
	}
}

func TestCreateRequestRejectsUnsafeOrIncompleteConfiguration(t *testing.T) {
	valid := testCreateRequest()
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	tests := []struct {
		name   string
		mutate func(*CreateRequest)
	}{
		{"invalid name", func(r *CreateRequest) { r.Name = "../root" }},
		{"zero cpu", func(r *CreateRequest) { r.VCPU = 0 }},
		{"too little memory", func(r *CreateRequest) { r.MemoryBytes = 128 << 20 }},
		{"too small disk", func(r *CreateRequest) { r.SystemDiskBytes = 1 << 30 }},
		{"no credential", func(r *CreateRequest) { r.CredentialID = "" }},
		{"unsupported agent install", func(r *CreateRequest) { r.InstallAgent = true }},
		{"unsupported agent autostart", func(r *CreateRequest) { r.AgentAutostart = true }},
		{"password inline", func(r *CreateRequest) { r.Password = "must-not-be-here" }},
		{"unsafe mount path", func(r *CreateRequest) { r.DataDisks[0].MountPoint = "/../../etc" }},
		{"invalid filesystem", func(r *CreateRequest) { r.DataDisks[0].Filesystem = "auto" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := testCreateRequest()
			tc.mutate(&request)
			if err := request.Validate(); err == nil {
				t.Fatal("unsafe or incomplete request was accepted")
			}
		})
	}
}

func TestCapacityPlanHonorsHostReserveAndFullVirtualDiskCommitments(t *testing.T) {
	capacity := HostCapacity{
		CPUTotal: 8, CPUHostReserve: 2, CPUCommitted: 4,
		MemoryTotalBytes: 16 << 30, MemoryHostReserveBytes: 4 << 30, MemoryCommittedBytes: 6 << 30,
		DiskTotalBytes: 500 << 30, DiskHostReserveBytes: 100 << 30, DiskCommittedBytes: 300 << 30,
	}
	request := testCreateRequest()
	request.VCPU = 2
	request.MemoryBytes = 5 << 30
	request.SystemDiskBytes = 100 << 30
	if err := capacity.CanReserve(request); err == nil {
		t.Fatal("request exceeded remaining memory and disk commitments but was accepted")
	}
	request.MemoryBytes = 4 << 30
	request.SystemDiskBytes = 90 << 30
	if err := capacity.CanReserve(request); err != nil {
		t.Fatalf("request within committed budget rejected: %v", err)
	}
}

func TestCapacityPlanReportsExactResourceDeficit(t *testing.T) {
	capacity := HostCapacity{
		CPUTotal: 4, CPUHostReserve: 2,
		MemoryTotalBytes: 8 * GiB, MemoryHostReserveBytes: 2 * GiB,
		DiskTotalBytes: 16 * GiB, DiskHostReserveBytes: 10 * GiB, DiskCommittedBytes: 2 * GiB,
	}
	request := testCreateRequest()
	request.VCPU = 1
	request.MemoryBytes = GiB
	request.SystemDiskBytes = 4*GiB + 512*MiB
	request.DataDisks = nil

	err := capacity.CanReserve(request)
	if err == nil {
		t.Fatal("request exceeding the disk budget was accepted")
	}
	want := "resource=disk requested=4831838208 available=4294967296 deficit=536870912"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("capacity rejection must report its exact resource deficit; got %q, want %q", err, want)
	}
}
func TestCapacityPlanIdentifiesCPUAndMemoryShortages(t *testing.T) {
	tests := []struct {
		name      string
		capacity  HostCapacity
		mutate    func(*CreateRequest)
		resource  CapacityResource
		requested uint64
		available uint64
		deficit   uint64
	}{
		{
			name:     "cpu",
			capacity: HostCapacity{CPUTotal: 4, CPUHostReserve: 2, CPUCommitted: 1, MemoryTotalBytes: 8 * GiB, MemoryHostReserveBytes: GiB, DiskTotalBytes: 16 * GiB, DiskHostReserveBytes: 2 * GiB},
			mutate:   func(request *CreateRequest) { request.VCPU = 2 },
			resource: CapacityResourceCPU, requested: 2, available: 1, deficit: 1,
		},
		{
			name:     "memory",
			capacity: HostCapacity{CPUTotal: 4, CPUHostReserve: 1, MemoryTotalBytes: 8 * GiB, MemoryHostReserveBytes: 4 * GiB, MemoryCommittedBytes: 3 * GiB, DiskTotalBytes: 16 * GiB, DiskHostReserveBytes: 2 * GiB},
			mutate:   func(request *CreateRequest) { request.MemoryBytes = GiB + 512*MiB },
			resource: CapacityResourceMemory, requested: GiB + 512*MiB, available: GiB, deficit: 512 * MiB,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := testCreateRequest()
			request.VCPU = 1
			request.MemoryBytes = GiB
			request.SystemDiskBytes = 4 * GiB
			request.DataDisks = nil
			test.mutate(&request)
			err := test.capacity.CanReserve(request)
			if err == nil {
				t.Fatal("request exceeding the resource budget was accepted")
			}
			var actual *CapacityError
			if !errors.As(err, &actual) || actual.Resource != test.resource || actual.Requested != test.requested ||
				actual.Available != test.available || actual.Deficit != test.deficit {
				t.Fatalf("capacity failure lost resource details: %+v, err=%v", actual, err)
			}
		})
	}
}
func TestNetworkSpecRequiresAValidPrivateNonOverlappingPool(t *testing.T) {
	valid := NetworkSpec{ID: "default-nat", CIDR: "10.77.0.0/24", Gateway: "10.77.0.1", PoolStart: "10.77.0.20", PoolEnd: "10.77.0.200"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid private network rejected: %v", err)
	}
	for _, network := range []NetworkSpec{
		{CIDR: "8.8.8.0/24", Gateway: "8.8.8.1", PoolStart: "8.8.8.20", PoolEnd: "8.8.8.200"},
		{CIDR: "10.77.0.1/24", Gateway: "10.77.0.1", PoolStart: "10.77.0.20", PoolEnd: "10.77.0.200"},
		{CIDR: "10.77.0.0/24", Gateway: "10.77.1.1", PoolStart: "10.77.0.20", PoolEnd: "10.77.0.200"},
		{CIDR: "10.77.0.0/24", Gateway: "10.77.0.1", PoolStart: "10.77.0.200", PoolEnd: "10.77.0.20"},
	} {
		if err := network.Validate(); err == nil {
			t.Fatalf("invalid network was accepted: %+v", network)
		}
	}
	if !networksOverlap(valid, NetworkSpec{CIDR: "10.77.0.128/25"}) {
		t.Fatal("overlapping VM networks were not detected")
	}
	if networksOverlap(valid, NetworkSpec{CIDR: "10.77.1.0/24"}) {
		t.Fatal("adjacent non-overlapping VM networks were reported as overlapping")
	}
}

func testCreateRequest() CreateRequest {
	return CreateRequest{
		UserID: "user-1", IdempotencyKey: "create-1", Name: "dev-vm-1",
		ImageID: "ubuntu-24.04-minimal-amd64", VCPU: 2, MemoryBytes: 2 << 30,
		SystemDiskBytes: 20 << 30, NetworkID: "default-nat", CredentialID: "credential-1",
		Username: "ubuntu", DataDisks: []DataDisk{{SizeBytes: 10 << 30, Filesystem: "ext4", MountPoint: "/srv/data"}},
	}
}
