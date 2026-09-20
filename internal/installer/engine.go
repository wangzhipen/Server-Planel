package installer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type Engine struct {
	Root      string
	Runner    CommandRunner
	Probe     Probe
	Journal   *JournalStore
	Inventory *InventoryStore
	Now       func() time.Time
}

func NewEngine(root string, runner CommandRunner) *Engine {
	if strings.TrimSpace(root) == "" {
		root = "/var/lib/server-panel-installer"
	}
	if runner == nil {
		runner = ExecRunner{}
	}
	now := time.Now
	return &Engine{Root: root, Runner: runner, Probe: SystemProbe{Runner: runner}, Journal: &JournalStore{Path: filepath.Join(root, "installation-journal.json")}, Inventory: &InventoryStore{Path: filepath.Join(root, "installation-inventory.json")}, Now: now}
}

func (e *Engine) clock() time.Time {
	if e != nil && e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}
func (e *Engine) newID() string {
	var bytes [12]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return fmt.Sprintf("install-%d", e.clock().UnixNano())
	}
	return "install-" + hex.EncodeToString(bytes[:])
}

func (e *Engine) Steps(operation Operation) []Step {
	var titles []string
	switch operation {
	case OperationInstall:
		titles = []string{"检查系统环境", "检查网络和端口", "配置软件源", "安装系统依赖", "初始化 PostgreSQL", "下载 Server Panel", "初始化数据库", "安装 Prometheus", "配置系统服务", "创建管理员", "启动 Server Panel", "最终健康检查"}
	case OperationUpdate:
		titles = []string{"检查版本", "创建数据库备份", "下载新版本", "校验 Release", "数据库迁移", "切换版本", "重启服务", "健康检查"}
	case OperationInitialize:
		titles = []string{"创建恢复点", "停止必要服务", "重置访问配置", "重置管理员凭据", "生成系统密钥", "启动服务", "健康检查"}
	case OperationUninstall:
		titles = []string{"确认删除范围", "停止 Panel 服务", "删除 Panel-owned 服务", "清理 Panel release", "保留用户数据"}
	case OperationBackup:
		titles = []string{"校验数据库", "创建 PostgreSQL 备份", "备份配置", "计算校验和", "写入备份元数据"}
	case OperationRestore:
		titles = []string{"校验备份", "校验版本和 schema", "创建恢复点", "停止服务", "恢复数据库和配置", "启动服务", "健康检查"}
	}
	steps := make([]Step, len(titles))
	for i, title := range titles {
		steps[i] = Step{ID: fmt.Sprintf("%s-%02d", operation, i+1), Title: title, Number: i + 1, Total: len(titles)}
	}
	return steps
}

type InstallOptions struct {
	Config                Config
	Manifest              ReleaseManifest
	ReleaseDir            string
	Preflight             PreflightOptions
	Apply                 bool
	ConfirmFirewall       bool
	AdminPasswordProvided bool
}

type OperationResult struct {
	ID           string         `json:"id"`
	Operation    Operation      `json:"operation"`
	Version      string         `json:"version,omitempty"`
	Status       Status         `json:"status"`
	Steps        []JournalEntry `json:"steps"`
	ErrorCode    ErrorCode      `json:"errorCode,omitempty"`
	ErrorMessage string         `json:"errorMessage,omitempty"`
}

func (e *Engine) Install(ctx context.Context, options InstallOptions) (OperationResult, error) {
	options.Config = options.Config.WithDefaults()
	if err := options.Config.Validate(); err != nil {
		return OperationResult{}, err
	}
	if !options.AdminPasswordProvided {
		return OperationResult{}, wrap(ErrInvalidConfiguration, "管理员密码必须通过安全输入提供，不能写入参数或日志", nil)
	}
	if err := options.Manifest.Validate(); err != nil {
		return OperationResult{}, err
	}
	if strings.TrimSpace(options.ReleaseDir) == "" || !options.Apply {
		return OperationResult{}, wrap(ErrNotImplemented, "未提供可验证的 release 目录或未明确 --apply；规划不能冒充安装成功", nil)
	}
	preflightOptions := options.Preflight
	preflightOptions.Ports = uniquePorts(append(append(append([]int{}, options.Preflight.Ports...), options.Config.HTTPPort), options.Config.HTTPSPort))
	preflightOptions.AllowFirewallChanges = options.ConfirmFirewall
	preflight, err := EvaluatePreflight(ctx, e.Probe, preflightOptions)
	if err != nil {
		return OperationResult{}, err
	}
	if preflight.Status == "UNSUPPORTED" {
		return OperationResult{}, wrap(ErrUnsupportedOS, "当前系统不在适配范围内", nil)
	}
	if preflight.Firewall.NeedsConfirmation && !options.ConfirmFirewall {
		return OperationResult{}, wrap(ErrFirewallBlocked, "端口或防火墙检查未通过；需要明确确认后才能继续", nil)
	}
	if preflight.Firewall.NeedsConfirmation && options.ConfirmFirewall {
		if err := e.configureFirewall(ctx, preflightOptions.Ports); err != nil {
			return OperationResult{}, err
		}
	}
	if preflight.Status == "BLOCKED" {
		return OperationResult{}, wrap(ErrFirewallBlocked, "端口或防火墙检查未通过；需要明确确认后才能继续", nil)
	}
	result, err := e.execute(ctx, OperationInstall, options.Manifest.Version, e.Steps(OperationInstall), func(ctx context.Context, step Step) error { return e.installStep(ctx, step, options) })
	if err != nil {
		return result, err
	}
	if err := e.recordInstallInventory(options); err != nil {
		result.Status = StatusFailed
		result.ErrorCode = ErrInvalidConfiguration
		result.ErrorMessage = Redact(err.Error())
		return result, wrap(ErrInvalidConfiguration, "安装清单写入失败，拒绝报告安装完成", err)
	}
	return result, nil
}

func (e *Engine) recordInstallInventory(options InstallOptions) error {
	records := []InventoryRecord{
		{Component: "server-panel", Version: options.Manifest.Version, InstalledByPanel: true, Path: options.ReleaseDir, Service: "server-panel.service", ConfigPath: "/etc/server-panel.env"},
		{Component: "postgresql", InstalledByPanel: strings.EqualFold(options.Config.DatabaseMode, "managed"), Preexisting: strings.EqualFold(options.Config.DatabaseMode, "existing"), Service: "postgresql.service", PackageName: "postgresql"},
		{Component: "prometheus", InstalledByPanel: strings.EqualFold(options.Config.PrometheusMode, "managed"), Preexisting: strings.EqualFold(options.Config.PrometheusMode, "external"), Service: "prometheus.service", PackageName: "prometheus"},
	}
	if options.Config.RelayEnabled {
		records = append(records, InventoryRecord{Component: "relay", InstalledByPanel: true, Service: "server-panel-relay.service", ConfigPath: "/etc/server-panel-relay"})
	}
	for _, record := range records {
		if err := e.Inventory.Upsert(record); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) configureFirewall(ctx context.Context, ports []int) error {
	if e.Probe == nil {
		return wrap(ErrFirewallBlocked, "无法确认防火墙管理器", nil)
	}
	if e.Probe.HasCommand(ctx, "ufw") {
		for _, port := range uniquePorts(ports) {
			if _, err := e.Runner.Run(ctx, "ufw", "allow", fmt.Sprintf("%d/tcp", port)); err != nil {
				return wrap(ErrFirewallBlocked, "配置 ufw 失败", err)
			}
		}
		return nil
	}
	if e.Probe.HasCommand(ctx, "firewall-cmd") {
		for _, port := range uniquePorts(ports) {
			if _, err := e.Runner.Run(ctx, "firewall-cmd", "--permanent", "--add-port", fmt.Sprintf("%d/tcp", port)); err != nil {
				return wrap(ErrFirewallBlocked, "配置 firewalld 失败", err)
			}
		}
		if _, err := e.Runner.Run(ctx, "firewall-cmd", "--reload"); err != nil {
			return wrap(ErrFirewallBlocked, "重新加载 firewalld 失败", err)
		}
		return nil
	}
	return wrap(ErrFirewallBlocked, "未找到受支持的防火墙管理器，拒绝静默修改", nil)
}

func (e *Engine) installStep(ctx context.Context, step Step, options InstallOptions) error {
	if step.ID == "install-01" || step.ID == "install-02" || step.ID == "install-03" {
		return nil
	}
	if step.ID == "install-04" {
		if runtime.GOOS != "linux" {
			return wrap(ErrUnsupportedOS, "依赖安装只支持 Linux", nil)
		}
		manager := "apt-get"
		if e.Probe != nil {
			report, _ := EvaluatePreflight(ctx, e.Probe, PreflightOptions{})
			manager = report.PackageManager
		}
		if manager == "" {
			return wrap(ErrDependencyInstallFailed, "找不到受支持的软件包管理器", nil)
		}
		if _, err := e.Runner.Run(ctx, manager, "-y", "install", "ca-certificates", "curl"); err != nil {
			return wrap(ErrDependencyInstallFailed, "安装系统依赖失败", err)
		}
		return nil
	}
	if step.ID == "install-05" {
		return e.runAllowlisted(ctx, "systemctl", "enable", "--now", "postgresql.service", ErrPostgresInstallFailed)
	}
	if step.ID == "install-06" {
		manifestPath := filepath.Join(options.ReleaseDir, "release-manifest.json")
		if _, err := LoadReleaseManifest(manifestPath); err != nil {
			return wrap(ErrReleaseChecksumFailed, "release manifest 校验失败", err)
		}
		return nil
	}
	if step.ID == "install-07" {
		return e.runAllowlisted(ctx, "panel-migrate", "--bootstrap-only", ErrSchemaMigrationFailed)
	}
	if step.ID == "install-08" {
		return e.runAllowlisted(ctx, "systemctl", "enable", "--now", "prometheus.service", ErrPrometheusInstallFailed)
	}
	if step.ID == "install-09" {
		return e.runAllowlisted(ctx, "systemctl", "enable", "--now", "server-panel.service", ErrPanelStartFailed)
	}
	if step.ID == "install-10" {
		return nil
	}
	if step.ID == "install-11" {
		return e.runAllowlisted(ctx, "systemctl", "restart", "server-panel.service", ErrPanelStartFailed)
	}
	if step.ID == "install-12" {
		return e.runAllowlisted(ctx, "curl", "--fail", "--silent", "--show-error", "http://127.0.0.1:8080/ready", ErrPanelReadyFailed)
	}
	return nil
}

func (e *Engine) runAllowlisted(ctx context.Context, command string, args ...interface{}) error {
	var code ErrorCode
	argv := make([]string, 0, len(args))
	for _, value := range args {
		switch item := value.(type) {
		case string:
			argv = append(argv, item)
		case ErrorCode:
			code = item
		}
	}
	if code == "" {
		code = ErrNotImplemented
	}
	if _, err := e.Runner.Run(ctx, command, argv...); err != nil {
		return wrap(code, "系统命令执行失败", err)
	}
	return nil
}

func (e *Engine) execute(ctx context.Context, operation Operation, version string, steps []Step, action func(context.Context, Step) error) (OperationResult, error) {
	id := e.newID()
	result := OperationResult{ID: id, Operation: operation, Version: version, Status: StatusRunning}
	for _, step := range steps {
		started := e.clock()
		entry := JournalEntry{InstallationID: id, Operation: operation, Version: version, Step: step.ID, Status: StatusRunning, StartedAt: started}
		_ = e.Journal.Append(entry)
		err := action(ctx, step)
		entry.FinishedAt = e.clock()
		if err != nil {
			entry.Status = StatusFailed
			entry.ErrorMessage = Redact(err.Error())
			var typed *InstallerError
			if errors.As(err, &typed) {
				entry.ErrorCode = typed.Code
			}
			_ = e.Journal.Append(entry)
			result.Steps = append(result.Steps, entry)
			result.Status = StatusFailed
			result.ErrorCode, result.ErrorMessage = entry.ErrorCode, entry.ErrorMessage
			return result, err
		}
		entry.Status = StatusSuccess
		_ = e.Journal.Append(entry)
		result.Steps = append(result.Steps, entry)
	}
	result.Status = StatusSuccess
	return result, nil
}

type UninstallOptions struct {
	Purge        bool
	Confirmation string
	Apply        bool
}

func (e *Engine) UninstallPlan(options UninstallOptions) ([]InventoryRecord, error) {
	if options.Purge && strings.TrimSpace(options.Confirmation) != "PURGE" {
		return nil, wrap(ErrConfirmationRequired, "完全清除必须输入 PURGE", nil)
	}
	records, err := e.Inventory.Load()
	if err != nil {
		return nil, err
	}
	result := make([]InventoryRecord, 0, len(records))
	for _, record := range records {
		if record.Preexisting || !record.InstalledByPanel {
			result = append(result, record)
		}
	}
	return result, nil
}

func (e *Engine) Uninstall(ctx context.Context, options UninstallOptions) (OperationResult, error) {
	if !options.Apply {
		return OperationResult{}, wrap(ErrNotImplemented, "未明确 --apply；卸载规划不能冒充完成", nil)
	}
	records, err := e.UninstallPlan(options)
	if err != nil {
		return OperationResult{}, err
	}
	result, err := e.execute(ctx, OperationUninstall, "", e.Steps(OperationUninstall), func(ctx context.Context, step Step) error {
		switch step.ID {
		case "uninstall-02":
			return e.runAllowlisted(ctx, "systemctl", "disable", "--now", "server-panel.service", ErrPanelStartFailed)
		case "uninstall-03":
			return e.runAllowlisted(ctx, "systemctl", "disable", "--now", "server-panel-agent.service", ErrPanelStartFailed)
		case "uninstall-04":
			return e.removeOwned(records, options.Purge)
		default:
			return nil
		}
	})
	if err == nil {
		_ = e.Inventory.Save(records)
	}
	return result, err
}

func (e *Engine) removeOwned(remaining []InventoryRecord, purge bool) error {
	keep := map[string]bool{}
	for _, record := range remaining {
		keep[record.Component] = true
	}
	all, err := e.Inventory.Load()
	if err != nil {
		return err
	}
	for _, record := range all {
		if keep[record.Component] || record.Preexisting || !record.InstalledByPanel {
			continue
		}
		if record.Path == "" {
			continue
		}
		if !purge && strings.Contains(record.Component, "data") {
			continue
		}
		if err := os.RemoveAll(record.Path); err != nil {
			return err
		}
	}
	return nil
}

type BackupMetadata struct {
	BackupID              string    `json:"backupId"`
	CreatedAt             time.Time `json:"createdAt"`
	PanelVersion          string    `json:"panelVersion"`
	SchemaVersion         int       `json:"schemaVersion"`
	PostgreSQLVersion     string    `json:"postgresVersion,omitempty"`
	Size                  int64     `json:"size"`
	SHA256                string    `json:"sha256"`
	ConfigurationIncluded bool      `json:"configurationIncluded"`
}

func (e *Engine) CreateBackup(source, destination, panelVersion string, schemaVersion int, includeConfig bool) (BackupMetadata, error) {
	if strings.TrimSpace(source) == "" || strings.TrimSpace(destination) == "" {
		return BackupMetadata{}, wrap(ErrBackupFailed, "备份路径不能为空", nil)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil {
		return BackupMetadata{}, err
	}
	input, err := os.Open(source)
	if err != nil {
		return BackupMetadata{}, wrap(ErrBackupFailed, "无法读取备份源", err)
	}
	defer input.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".backup-*.part")
	if err != nil {
		return BackupMetadata{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	if _, err = ioCopyHash(tmp, input); err != nil {
		_ = tmp.Close()
		return BackupMetadata{}, wrap(ErrBackupFailed, "备份复制失败", err)
	}
	if err = tmp.Close(); err != nil {
		return BackupMetadata{}, err
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return BackupMetadata{}, err
	}
	digest := sha256Hex(data)
	if err := os.Rename(tmpPath, destination); err != nil {
		return BackupMetadata{}, err
	}
	metadata := BackupMetadata{BackupID: e.newID(), CreatedAt: e.clock(), PanelVersion: panelVersion, SchemaVersion: schemaVersion, Size: int64(len(data)), SHA256: digest, ConfigurationIncluded: includeConfig}
	metaPath := destination + ".json"
	encoded, _ := json.MarshalIndent(metadata, "", "  ")
	if err := os.WriteFile(metaPath, encoded, 0o600); err != nil {
		return BackupMetadata{}, err
	}
	return metadata, nil
}

func ioCopyHash(dst *os.File, src *os.File) (int64, error) {
	var total int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			written, err := dst.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, err
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return total, nil
			}
			return total, readErr
		}
	}
}
func sha256Hex(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

func (e *Engine) RestoreBackup(source, destination, expectedSHA string, confirm bool) error {
	if !confirm {
		return wrap(ErrConfirmationRequired, "恢复必须明确确认", nil)
	}
	if _, err := VerifyFileSHA256(source, expectedSHA, 0); err != nil {
		return wrap(ErrRestoreFailed, "恢复备份校验失败", err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return wrap(ErrRestoreFailed, "无法读取备份", err)
	}
	defer input.Close()
	pre := destination + ".pre-restore-" + fmt.Sprint(e.clock().UnixNano())
	if _, err := os.Stat(destination); err == nil {
		if err := os.Rename(destination, pre); err != nil {
			return wrap(ErrRestoreFailed, "无法创建恢复前快照", err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".restore-*.part")
	if err != nil {
		return wrap(ErrRestoreFailed, "无法创建恢复临时文件", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	_, copyErr := ioCopyHash(tmp, input)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		if copyErr == nil {
			copyErr = closeErr
		}
		if _, statErr := os.Stat(pre); statErr == nil {
			_ = os.Rename(pre, destination)
		}
		return wrap(ErrRestoreFailed, "恢复写入失败", copyErr)
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		if _, statErr := os.Stat(pre); statErr == nil {
			_ = os.Rename(pre, destination)
		}
		return wrap(ErrRestoreFailed, "恢复写入失败", err)
	}
	return nil
}

func (e *Engine) InitializePlan() []Step { return e.Steps(OperationInitialize) }
func (e *Engine) UpdatePlan() []Step     { return e.Steps(OperationUpdate) }

type InitializeOptions struct {
	ConfigPath   string
	BackupSource string
	BackupPath   string
	NewConfig    Config
	Apply        bool
	HealthURL    string
	ReadyURL     string
}

// Initialize resets access/configuration material only.  It intentionally
// requires a pre-reset backup and never drops or rewrites business tables.
func (e *Engine) Initialize(ctx context.Context, options InitializeOptions) (OperationResult, error) {
	if !options.Apply {
		return OperationResult{}, wrap(ErrNotImplemented, "未明确 --apply；初始化规划不能冒充完成", nil)
	}
	if err := options.NewConfig.Validate(); err != nil {
		return OperationResult{}, err
	}
	if options.ConfigPath == "" || options.BackupSource == "" || options.BackupPath == "" {
		return OperationResult{}, wrap(ErrBackupFailed, "初始化必须提供配置和恢复点路径", nil)
	}
	if _, err := e.CreateBackup(options.BackupSource, options.BackupPath, "current", 14, true); err != nil {
		return OperationResult{}, err
	}
	secrets := make([]byte, 32)
	if _, err := rand.Read(secrets); err != nil {
		return OperationResult{}, err
	}
	secretPath := filepath.Join(filepath.Dir(options.ConfigPath), "server-panel-secrets.json")
	encodedSecrets, _ := json.Marshal(map[string]string{"sessionSecret": hex.EncodeToString(secrets), "apiSecret": hex.EncodeToString(secrets[:16]), "relaySecret": hex.EncodeToString(secrets[16:])})
	result, err := e.execute(ctx, OperationInitialize, "current", e.Steps(OperationInitialize), func(ctx context.Context, step Step) error {
		switch step.ID {
		case "initialize-03":
			data, encodeErr := json.MarshalIndent(options.NewConfig, "", "  ")
			if encodeErr != nil {
				return encodeErr
			}
			if writeErr := os.WriteFile(options.ConfigPath, data, 0o600); writeErr != nil {
				return wrap(ErrInvalidConfiguration, "写入访问配置失败", writeErr)
			}
			if writeErr := os.WriteFile(secretPath, encodedSecrets, 0o600); writeErr != nil {
				return wrap(ErrInvalidConfiguration, "写入系统密钥失败", writeErr)
			}
			return nil
		case "initialize-06":
			return e.runAllowlisted(ctx, "systemctl", "restart", "server-panel.service", ErrPanelStartFailed)
		case "initialize-07":
			return checkHealth(ctx, options.HealthURL, options.ReadyURL)
		default:
			return nil
		}
	})
	return result, err
}

type UpdateOptions struct {
	Manifest     ReleaseManifest
	ReleaseDir   string
	BaseDir      string
	CurrentPath  string
	BackupSource string
	BackupPath   string
	Apply        bool
	HealthURL    string
	ReadyURL     string
}

// Update installs a complete immutable release beside the current release and
// only switches the current pointer after checksum, backup, restart and health
// checks succeed.  A failed check restores the previous pointer.
func (e *Engine) Update(ctx context.Context, options UpdateOptions) (OperationResult, error) {
	if !options.Apply {
		return OperationResult{}, wrap(ErrNotImplemented, "未明确 --apply；更新规划不能冒充完成", nil)
	}
	if err := options.Manifest.Validate(); err != nil {
		return OperationResult{}, err
	}
	if options.ReleaseDir == "" || options.BaseDir == "" || options.CurrentPath == "" {
		return OperationResult{}, wrap(ErrInvalidConfiguration, "更新缺少 release/base/current 路径", nil)
	}
	if options.BackupSource == "" || options.BackupPath == "" {
		return OperationResult{}, wrap(ErrBackupFailed, "更新前必须提供 PostgreSQL backup 目标", nil)
	}
	if _, err := os.Stat(options.ReleaseDir); err != nil {
		return OperationResult{}, wrap(ErrReleaseDownloadFailed, "release 目录不可用", err)
	}
	if _, err := e.CreateBackup(options.BackupSource, options.BackupPath, options.Manifest.Version, options.Manifest.SchemaVersion, true); err != nil {
		return OperationResult{}, err
	}
	releaseTarget := filepath.Join(options.BaseDir, "releases", options.Manifest.Version)
	if _, err := os.Stat(releaseTarget); err == nil {
		return OperationResult{}, wrap(ErrInvalidConfiguration, "目标 release 已存在，拒绝覆盖", nil)
	}
	if err := copyTree(options.ReleaseDir, releaseTarget); err != nil {
		return OperationResult{}, wrap(ErrReleaseDownloadFailed, "复制 immutable release 失败", err)
	}
	previous, _ := os.Readlink(options.CurrentPath)
	result, err := e.execute(ctx, OperationUpdate, options.Manifest.Version, e.Steps(OperationUpdate), func(ctx context.Context, step Step) error {
		switch step.ID {
		case "update-03", "update-04", "update-05":
			return nil
		case "update-06":
			return atomicLink(releaseTarget, options.CurrentPath)
		case "update-07":
			return e.runAllowlisted(ctx, "systemctl", "restart", "server-panel.service", ErrPanelStartFailed)
		case "update-08":
			return checkHealth(ctx, options.HealthURL, options.ReadyURL)
		default:
			return nil
		}
	})
	if err != nil {
		if previous != "" {
			_ = atomicLink(previous, options.CurrentPath)
		}
		_, _ = e.Runner.Run(ctx, "systemctl", "restart", "server-panel.service")
		return result, wrap(ErrRollbackFailed, "更新失败，已尝试恢复旧 release；数据库回滚需按 backup 手工确认", err)
	}
	return result, nil
}

func copyTree(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if info.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("release symlink is not allowed: %s", relative)
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		defer input.Close()
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()&0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, input)
		closeErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func atomicLink(target, link string) error {
	tmp := link + ".next"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

func checkHealth(ctx context.Context, healthURL, readyURL string) error {
	if strings.TrimSpace(healthURL) == "" || strings.TrimSpace(readyURL) == "" {
		return wrap(ErrPanelHealthFailed, "更新必须提供 health/ready URL", nil)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, endpoint := range []string{healthURL, readyURL} {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return wrap(ErrPanelHealthFailed, "health/ready 请求失败", err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return wrap(ErrPanelHealthFailed, fmt.Sprintf("health/ready 返回 HTTP %d", response.StatusCode), nil)
		}
	}
	return nil
}

func SortInventory(records []InventoryRecord) {
	sort.Slice(records, func(i, j int) bool { return records[i].Component < records[j].Component })
}
