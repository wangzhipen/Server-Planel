// Package vmlab owns the typed, safety-checked model for single-host virtual
// machine provisioning. Callers never pass a command line, domain XML or host
// path through this package's interface.
package vmlab

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	GiB                  = uint64(1 << 30)
	MinGuestMemory       = uint64(1 * GiB)
	MinSystemDisk        = uint64(4 * GiB)
	MaxDiskSize          = uint64(16 * 1024 * GiB)
	MaxVCPU              = 64
	MaxDataDisks         = 8
	UbuntuMinimalImageID = "ubuntu-24.04-minimal-amd64"
)

var (
	ErrInvalidInput    = errors.New("virtual machine request is invalid")
	ErrNoCapacity      = errors.New("virtual machine resource budget is insufficient")
	ErrUnavailable     = errors.New("virtual machine lab is unavailable")
	namePattern        = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
	idempotencyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
	digestPattern      = regexp.MustCompile(`^[a-f0-9]{64}$`)
	networkIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
)

// Image is an operator-approved official cloud image. URL and SHA256 are
// immutable release coordinates and are checked again before download/import.
type Image struct {
	ID             string `json:"id"`
	Distribution   string `json:"distribution"`
	Version        string `json:"version"`
	Architecture   string `json:"architecture"`
	Format         string `json:"format"`
	SourceURL      string `json:"sourceUrl"`
	SHA256         string `json:"sha256"`
	MinimumDiskGB  uint64 `json:"minimumDiskGb"`
	SeedFormat     string `json:"seedFormat"`
	OfficialSource string `json:"officialSource"`
	Cached         bool   `json:"cached"`
	Verified       bool   `json:"verified"`
	Imported       bool   `json:"imported"`
}

func OfficialImages() []Image {
	return []Image{{
		ID: UbuntuMinimalImageID, Distribution: "Ubuntu Minimal Cloud", Version: "24.04 LTS (Noble)",
		Architecture: "amd64", Format: "qcow2",
		SourceURL:     "https://cloud-images.ubuntu.com/minimal/releases/noble/release-20260905/ubuntu-24.04-minimal-cloudimg-amd64.img",
		SHA256:        "46b0dbaffa6950a7da5ff2dc5ed34c46084610b3b6d1fae8f1ec2d7e953984a3",
		MinimumDiskGB: 4, SeedFormat: "cloud-init NoCloud ISO",
		OfficialSource: "https://cloud-images.ubuntu.com/minimal/releases/noble/release/",
	}}
}

func (i Image) Validate() error {
	u, err := url.Parse(strings.TrimSpace(i.SourceURL))
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "cloud-images.ubuntu.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: image source must be an HTTPS Ubuntu cloud image URL", ErrInvalidInput)
	}
	if !regexp.MustCompile(`^/minimal/releases/noble/release-[0-9]{8}/ubuntu-24\.04-minimal-cloudimg-amd64\.img$`).MatchString(u.EscapedPath()) {
		return fmt.Errorf("%w: image source must pin the approved immutable Ubuntu Minimal release", ErrInvalidInput)
	}
	if i.ID != UbuntuMinimalImageID || i.Architecture != "amd64" || i.Format != "qcow2" || !digestPattern.MatchString(i.SHA256) || i.MinimumDiskGB < 4 || i.SeedFormat != "cloud-init NoCloud ISO" {
		return fmt.Errorf("%w: image metadata is not an approved catalogue entry", ErrInvalidInput)
	}
	return nil
}

type DataDisk struct {
	SizeBytes  uint64 `json:"sizeBytes"`
	Filesystem string `json:"filesystem"`
	MountPoint string `json:"mountPoint"`
}

// CreateRequest references a server-managed credential by ID. Passwords and
// private keys are deliberately absent from the serializable request shape.
type CreateRequest struct {
	UserID          string     `json:"-"`
	IdempotencyKey  string     `json:"idempotencyKey"`
	Name            string     `json:"name"`
	ImageID         string     `json:"imageId"`
	VCPU            uint32     `json:"vCpu"`
	MemoryBytes     uint64     `json:"memoryBytes"`
	SystemDiskBytes uint64     `json:"systemDiskBytes"`
	DataDisks       []DataDisk `json:"dataDisks"`
	NetworkID       string     `json:"networkId"`
	IPv4            string     `json:"ipv4,omitempty"`
	CredentialID    string     `json:"credentialId"`
	Username        string     `json:"username"`
	InstallAgent    bool       `json:"installAgent"`
	AgentAutostart  bool       `json:"agentAutostart"`
	Desktop         bool       `json:"desktop"`
	Password        string     `json:"-"`
}

func (r CreateRequest) Validate() error {
	if r.UserID == "" || !idempotencyPattern.MatchString(r.IdempotencyKey) || !namePattern.MatchString(r.Name) || r.ImageID != UbuntuMinimalImageID || r.VCPU == 0 || r.VCPU > MaxVCPU || r.MemoryBytes < MinGuestMemory || r.MemoryBytes%MiB != 0 || r.SystemDiskBytes < MinSystemDisk || r.SystemDiskBytes > MaxDiskSize || r.SystemDiskBytes%MiB != 0 || r.NetworkID == "" || r.CredentialID == "" || !validUsername(r.Username) || r.Password != "" {
		return fmt.Errorf("%w: name, image, resources, network and managed login credential are required", ErrInvalidInput)
	}
	if r.InstallAgent || r.AgentAutostart {
		return fmt.Errorf("%w: guest Agent installation is not available for this verified image", ErrInvalidInput)
	}
	if r.Desktop {
		return fmt.Errorf("%w: desktop provisioning is not enabled until a supported gateway and target are verified", ErrInvalidInput)
	}
	if len(r.DataDisks) > MaxDataDisks {
		return fmt.Errorf("%w: at most %d data disks are supported", ErrInvalidInput, MaxDataDisks)
	}
	if r.IPv4 != "" {
		addr, err := netip.ParseAddr(r.IPv4)
		if err != nil || !addr.Is4() || !addr.IsPrivate() {
			return fmt.Errorf("%w: requested address must be a private IPv4 address", ErrInvalidInput)
		}
	}
	seen := map[string]struct{}{}
	for _, disk := range r.DataDisks {
		if disk.SizeBytes < GiB || disk.SizeBytes > MaxDiskSize || disk.SizeBytes%MiB != 0 || !validFilesystem(disk.Filesystem) || !validMountPoint(disk.MountPoint) {
			return fmt.Errorf("%w: data disks require a supported filesystem, safe mount point and size from 1 GiB to 16 TiB", ErrInvalidInput)
		}
		if _, exists := seen[disk.MountPoint]; exists {
			return fmt.Errorf("%w: data disk mount points must be unique", ErrInvalidInput)
		}
		seen[disk.MountPoint] = struct{}{}
	}
	return nil
}

const MiB = uint64(1 << 20)

func validUsername(s string) bool {
	if len(s) < 1 || len(s) > 32 || !(s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z' || s[0] == '_') {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func validFilesystem(s string) bool { return s == "ext4" || s == "xfs" }

func validMountPoint(s string) bool {
	clean := path.Clean(s)
	if s != clean || !strings.HasPrefix(s, "/srv/") && !strings.HasPrefix(s, "/mnt/") || strings.Contains(s, "..") || strings.ContainsAny(s, "\\\x00") {
		return false
	}
	return len(strings.Split(strings.TrimPrefix(strings.TrimPrefix(s, "/srv/"), "/mnt/"), "/")) > 0
}

// HostCapacity contains measured physical limits and all currently committed
// reservations. Virtual disk capacity is charged at requested size, never at
// sparse qcow2 physical occupancy.
type HostCapacity struct {
	CPUTotal               uint32 `json:"cpuTotal"`
	CPUHostReserve         uint32 `json:"cpuHostReserve"`
	CPUCommitted           uint32 `json:"cpuCommitted"`
	MemoryTotalBytes       uint64 `json:"memoryTotalBytes"`
	MemoryHostReserveBytes uint64 `json:"memoryHostReserveBytes"`
	MemoryCommittedBytes   uint64 `json:"memoryCommittedBytes"`
	DiskTotalBytes         uint64 `json:"diskTotalBytes"`
	DiskHostReserveBytes   uint64 `json:"diskHostReserveBytes"`
	DiskCommittedBytes     uint64 `json:"diskCommittedBytes"`
}

type ResourceRequest struct {
	CPUs        uint32 `json:"cpus"`
	MemoryBytes uint64 `json:"memoryBytes"`
	DiskBytes   uint64 `json:"diskBytes"`
}

type CapacityResource string

const (
	CapacityResourceCPU    CapacityResource = "cpu"
	CapacityResourceMemory CapacityResource = "memory"
	CapacityResourceDisk   CapacityResource = "disk"
	CapacityUnitVCPU       string           = "vCPU"
	CapacityUnitBytes      string           = "bytes"
)

// CapacityError reports the exact committed-capacity shortage for a validated
// request. It is safe to expose to authorized operators and remains compatible
// with error checks against ErrNoCapacity.
type CapacityError struct {
	Resource    CapacityResource `json:"resource"`
	Unit        string           `json:"unit"`
	Requested   uint64           `json:"requested"`
	Available   uint64           `json:"available"`
	Deficit     uint64           `json:"deficit"`
	Total       uint64           `json:"total"`
	HostReserve uint64           `json:"hostReserved"`
	Committed   uint64           `json:"committed"`
}

func (e *CapacityError) Error() string {
	if e == nil {
		return ErrNoCapacity.Error()
	}
	return fmt.Sprintf("virtual machine resource budget is insufficient: resource=%s requested=%d available=%d deficit=%d", e.Resource, e.Requested, e.Available, e.Deficit)
}

func (e *CapacityError) Unwrap() error { return ErrNoCapacity }

func availableCapacity(total, hostReserve, committed uint64) uint64 {
	if hostReserve > total {
		return 0
	}
	budget := total - hostReserve
	if committed >= budget {
		return 0
	}
	return budget - committed
}

func newCapacityError(resource CapacityResource, unit string, requested, total, hostReserve, committed uint64) *CapacityError {
	available := availableCapacity(total, hostReserve, committed)
	return &CapacityError{
		Resource: resource, Unit: unit, Requested: requested, Available: available,
		Deficit: requested - available, Total: total, HostReserve: hostReserve, Committed: committed,
	}
}
func (r CreateRequest) Resources() (ResourceRequest, error) {
	if err := r.Validate(); err != nil {
		return ResourceRequest{}, err
	}
	disk := r.SystemDiskBytes
	for _, data := range r.DataDisks {
		if math.MaxUint64-disk < data.SizeBytes {
			return ResourceRequest{}, ErrNoCapacity
		}
		disk += data.SizeBytes
	}
	return ResourceRequest{CPUs: r.VCPU, MemoryBytes: r.MemoryBytes, DiskBytes: disk}, nil
}

func (c HostCapacity) CanReserve(r CreateRequest) error {
	request, err := r.Resources()
	if err != nil {
		return err
	}
	if c.CPUTotal == 0 || c.MemoryTotalBytes == 0 || c.DiskTotalBytes == 0 || c.CPUHostReserve > c.CPUTotal || c.MemoryHostReserveBytes > c.MemoryTotalBytes || c.DiskHostReserveBytes > c.DiskTotalBytes {
		return fmt.Errorf("%w: host capacity is unknown or inconsistent", ErrNoCapacity)
	}
	if availableCapacity(uint64(c.CPUTotal), uint64(c.CPUHostReserve), uint64(c.CPUCommitted)) < uint64(request.CPUs) {
		return newCapacityError(CapacityResourceCPU, CapacityUnitVCPU, uint64(request.CPUs), uint64(c.CPUTotal), uint64(c.CPUHostReserve), uint64(c.CPUCommitted))
	}
	if availableCapacity(c.MemoryTotalBytes, c.MemoryHostReserveBytes, c.MemoryCommittedBytes) < request.MemoryBytes {
		return newCapacityError(CapacityResourceMemory, CapacityUnitBytes, request.MemoryBytes, c.MemoryTotalBytes, c.MemoryHostReserveBytes, c.MemoryCommittedBytes)
	}
	if availableCapacity(c.DiskTotalBytes, c.DiskHostReserveBytes, c.DiskCommittedBytes) < request.DiskBytes {
		return newCapacityError(CapacityResourceDisk, CapacityUnitBytes, request.DiskBytes, c.DiskTotalBytes, c.DiskHostReserveBytes, c.DiskCommittedBytes)
	}
	return nil
}

type NetworkSpec struct {
	ID        string `json:"id"`
	CIDR      string `json:"cidr"`
	Gateway   string `json:"gateway"`
	PoolStart string `json:"poolStart"`
	PoolEnd   string `json:"poolEnd"`
}

type Network struct {
	NetworkSpec
	State       string    `json:"state"`
	CheckedAt   time.Time `json:"checkedAt,omitempty"`
	CheckReason string    `json:"checkReason,omitempty"`
}

func DefaultNetwork() NetworkSpec {
	return NetworkSpec{ID: "default-nat", CIDR: "10.253.0.0/24", Gateway: "10.253.0.1", PoolStart: "10.253.0.100", PoolEnd: "10.253.0.220"}
}

func networkDomainName(id string) string {
	digest := sha256.Sum256([]byte(id))
	return "spvm-" + hex.EncodeToString(digest[:6])
}

func (n NetworkSpec) Validate() error {
	prefix, err := netip.ParsePrefix(n.CIDR)
	if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() || prefix.Bits() > 28 || prefix.Bits() < 16 || prefix != prefix.Masked() {
		return fmt.Errorf("%w: network must be an IPv4 RFC1918 subnet between /16 and /28", ErrInvalidInput)
	}
	gateway, err := netip.ParseAddr(n.Gateway)
	if err != nil || !gateway.Is4() || !prefix.Contains(gateway) || gateway == prefix.Masked().Addr() || gateway == lastIPv4(prefix) {
		return fmt.Errorf("%w: gateway must be a usable address inside the subnet", ErrInvalidInput)
	}
	start, err := netip.ParseAddr(n.PoolStart)
	if err != nil || !start.Is4() || !prefix.Contains(start) || start == gateway || start == prefix.Masked().Addr() || start == lastIPv4(prefix) {
		return fmt.Errorf("%w: pool start must be a usable address inside the subnet", ErrInvalidInput)
	}
	end, err := netip.ParseAddr(n.PoolEnd)
	if err != nil || !end.Is4() || !prefix.Contains(end) || end == gateway || end == prefix.Masked().Addr() || end == lastIPv4(prefix) || start.Compare(end) > 0 {
		return fmt.Errorf("%w: pool end must be usable and not precede pool start", ErrInvalidInput)
	}
	if gateway.Compare(start) >= 0 && gateway.Compare(end) <= 0 {
		return fmt.Errorf("%w: DHCP address pool must not include the gateway", ErrInvalidInput)
	}
	if !networkIDPattern.MatchString(n.ID) || start == end {
		return fmt.Errorf("%w: network identifier and a multi-address pool are required", ErrInvalidInput)
	}
	return nil
}

func networksOverlap(left, right NetworkSpec) bool {
	leftPrefix, leftErr := netip.ParsePrefix(left.CIDR)
	rightPrefix, rightErr := netip.ParsePrefix(right.CIDR)
	return leftErr == nil && rightErr == nil && leftPrefix.Overlaps(rightPrefix)
}

func lastIPv4(prefix netip.Prefix) netip.Addr {
	addr := prefix.Masked().Addr().As4()
	for bit := prefix.Bits(); bit < 32; bit++ {
		addr[bit/8] |= byte(1 << (7 - bit%8))
	}
	return netip.AddrFrom4(addr)
}
