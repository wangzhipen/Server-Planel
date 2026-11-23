package web

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"golang.org/x/crypto/ssh"
)

func newVMLabService(db *sql.DB, tasks *taskcenter.Service, recorder audit.Recorder) *vmlab.Service {
	var schemaVersion sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&schemaVersion); err != nil || !schemaVersion.Valid || schemaVersion.Int64 < 21 {
		return nil
	}
	projectRoot, _ := os.Getwd()
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/dev/kvm"); err != nil {
			log.Printf("VM Lab is off: this server has no KVM hardware virtualization (/dev/kvm)")
			return nil
		}
	}
	dataRoot, err := vmlab.ResolveDataRoot(os.Getenv("VM_DATA_DIR"), projectRoot)
	if err != nil {
		log.Printf("VM Lab data root is unavailable: %v", err)
		return nil
	}
	releaseDir := ""
	if runtime.GOOS != "windows" {
		staticDir := strings.TrimSpace(os.Getenv("PANEL_V4_STATIC_DIR"))
		if staticDir != "" {
			releaseDir = filepath.Dir(filepath.Dir(staticDir))
		}
	}
	layout, err := vmlab.NewDataLayout(dataRoot, releaseDir)
	if err != nil {
		log.Printf("VM Lab data layout is unavailable: %v", err)
		return nil
	}
	if err := layout.Ensure(releaseDir); err != nil {
		log.Printf("VM Lab persistent storage is unavailable: %v", err)
		return nil
	}
	service := &vmlab.Service{Repository: vmlab.NewPostgresRepository(db), Images: vmlab.NewImageStore(layout, nil), Tasks: tasks, Audit: recorder, Executor: vmlab.ExecutorClient{Socket: strings.TrimSpace(os.Getenv("VMLAB_EXECUTOR_SOCKET"))}}
	if err := service.Initialize(context.Background()); err != nil {
		log.Printf("VM Lab catalogue state is unavailable: %v", err)
	}
	return service
}

type vmlabGuestVerifier struct {
	client  *remote.SSHClient
	hostKey ssh.HostKeyCallback
}

func (v vmlabGuestVerifier) VerifyGuest(ctx context.Context, address string, port int, username, privateKey string) error {
	if v.client == nil || v.hostKey == nil {
		return vmlab.ErrGuestHostKeyUnverified
	}
	err := v.client.VerifyCloudInit(ctx, address, port, username, privateKey, v.hostKey)
	return classifyVMLabGuestReadinessError(err)
}

func classifyVMLabGuestReadinessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, remote.ErrSSHHostKey):
		return vmlab.ErrGuestHostKeyUnverified
	case errors.Is(err, remote.ErrSSHAuth):
		return vmlab.ErrGuestAuthenticationFailed
	case errors.Is(err, remote.ErrCloudInit):
		count, known := remote.CloudInitFailureCount(err)
		return vmlab.NewGuestCloudInitFailure(remote.CloudInitFailureState(err), remote.CloudInitFailureModule(err), count, known)
	case errors.Is(err, remote.ErrSSHRemoteCommand):
		return vmlab.NewGuestCloudInitFailure("unknown", "", 0, false)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, remote.ErrTimeout):
		return vmlab.ErrGuestVerifyTimeout
	case errors.Is(err, remote.ErrSSHConnect):
		return vmlab.ErrGuestSSHUnavailable
	default:
		return vmlab.ErrGuestSSHUnavailable
	}
}

func aiToolRelevant(contextType, tool string) bool {
	contextType = strings.ToLower(strings.TrimSpace(contextType))
	tool = strings.ToLower(strings.TrimSpace(tool))
	if contextType == "" || contextType == "dashboard" || contextType == "ai" || contextType == "diagnostic" || strings.HasPrefix(contextType, "ai-diagnostic.") {
		return true
	}
	if strings.HasPrefix(tool, "host.") || strings.HasPrefix(tool, "monitor.") || strings.HasPrefix(tool, "task.") {
		return true
	}
	prefixes := map[string][]string{
		"docker": {"docker."}, "compose": {"docker.compose", "compose."},
		"software": {"software."}, "services": {"service."},
		"processes": {"process."}, "ports": {"port."}, "network": {"network."},
		"websites": {"website."}, "database": {"database."}, "backups": {"backup."},
		"apps": {"app."}, "files": {"file."}, "terminal": {"terminal."},
	}
	for _, prefix := range prefixes[contextType] {
		if strings.HasPrefix(tool, prefix) {
			return true
		}
	}
	return false
}

func (s *Server) currentMCPContractHash() string {
	if s != nil && s.services.MCPRegistry != nil {
		return s.services.MCPRegistry.ContractHash()
	}
	if s != nil {
		return s.runtimeMeta.MCPContractHash
	}
	return ""
}

func (s *Server) currentProviderCapabilityHash() string {
	if s != nil && s.services.AI != nil {
		return s.services.AI.ProviderCapabilityContractHash(context.Background())
	}
	if s != nil {
		return s.runtimeMeta.ProviderCapabilityHash
	}
	return ""
}

func (s *Server) currentRuntimeMetadata() runtimecontract.Metadata {
	meta := s.runtimeMeta
	meta.MCPContractHash = s.currentMCPContractHash()
	meta.ProviderCapabilityHash = s.currentProviderCapabilityHash()
	return meta
}

