// panel-installer is a legacy standalone bootstrap CLI retained for compatibility
// with deploy/bootstrap.sh and bootstrap security gates. For production installs
// and upgrades, use install.sh instead. It never calls the Panel HTTP API.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/installer"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"golang.org/x/term"
)

const installerVersion = "legacy"

func main() {
	if len(os.Args) < 2 {
		if err := menu(); err != nil {
			fail(err)
		}
		return
	}
	var err error
	switch os.Args[1] {
	case "version":
		fmt.Printf("Installer version: %s (deprecated; use install.sh for production installs)\nDefault schema version: %d\nPlatform: %s/%s\n", installerVersion, runtimecontract.CurrentSchemaVersion, runtime.GOOS, runtime.GOARCH)
	case "status":
		err = status()
	case "doctor":
		err = doctor()
	case "install":
		err = install(os.Args[2:])
	case "update":
		err = lifecycle(installer.OperationUpdate, os.Args[2:])
	case "initialize":
		err = lifecycle(installer.OperationInitialize, os.Args[2:])
	case "uninstall":
		err = uninstall(os.Args[2:])
	case "backup":
		err = backup(os.Args[2:])
	case "restore":
		err = restore(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fail(err)
	}
}

func usage() {
	fmt.Println("用法: panel-installer [version|status|doctor|install|update|initialize|uninstall|backup|restore]")
	fmt.Println("敏感输入使用 --admin-password-file 或 PANEL_ADMIN_PASSWORD_FILE，禁止放入命令行")
}
func fail(err error) { fmt.Fprintln(os.Stderr, "失败:", installer.Redact(err.Error())); os.Exit(1) }

func menu() error {
	in := bufio.NewReader(os.Stdin)
	for {
		fmt.Println("========================================")
		fmt.Println("       Server Panel 安装管理工具")
		fmt.Println("========================================")
		fmt.Println("1. 安装系统\n2. 更新系统\n3. 初始化系统\n4. 卸载系统\n5. 备份 / 恢复\n0. 退出")
		fmt.Print("请选择：")
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		switch strings.TrimSpace(line) {
		case "0":
			return nil
		case "1":
			if err := install(nil); err != nil {
				fmt.Println(installer.Redact(err.Error()))
			}
		case "2":
			if err := lifecycle(installer.OperationUpdate, nil); err != nil {
				fmt.Println(installer.Redact(err.Error()))
			}
		case "3":
			if err := lifecycle(installer.OperationInitialize, nil); err != nil {
				fmt.Println(installer.Redact(err.Error()))
			}
		case "4":
			if err := uninstall(nil); err != nil {
				fmt.Println(installer.Redact(err.Error()))
			}
		case "5":
			fmt.Println("请使用 backup 或 restore 子命令完成备份/恢复，并提供明确路径")
		default:
			fmt.Println("请选择菜单中的数字")
		}
	}
}

func newEngine() *installer.Engine {
	root := os.Getenv("PANEL_INSTALLER_ROOT")
	if root == "" {
		root = "/var/lib/server-panel-installer"
	}
	return installer.NewEngine(root, nil)
}

func install(args []string) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "执行真实安装")
	configPath := flags.String("config", "", "不含密码的 JSON 配置")
	passwordFile := flags.String("admin-password-file", "", "0600 密码文件（不进入 argv 记录）")
	releaseDir := flags.String("release-dir", "", "已下载并校验的 release 目录")
	confirmFirewall := flags.Bool("confirm-firewall", false, "明确允许安装器配置防火墙")
	if err := flags.Parse(args); err != nil {
		return err
	}
	config, err := readConfig(*configPath)
	if err != nil {
		return err
	}
	password, err := readSecret(*passwordFile)
	if err != nil {
		return err
	}
	_ = password
	manifest, err := installer.LoadReleaseManifest(filepath.Join(*releaseDir, "release-manifest.json"))
	if err != nil {
		return err
	}
	result, err := newEngine().Install(context.Background(), installer.InstallOptions{Config: config, Manifest: manifest, ReleaseDir: *releaseDir, Apply: *apply, ConfirmFirewall: *confirmFirewall, AdminPasswordProvided: password != ""})
	printResult(result)
	return err
}

func lifecycle(operation installer.Operation, args []string) error {
	flags := flag.NewFlagSet(string(operation), flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "执行真实操作")
	releaseDir := flags.String("release-dir", "", "候选 immutable release 目录")
	baseDir := flags.String("base-dir", "/opt/server-panel", "Panel immutable base")
	currentPath := flags.String("current", "/opt/server-panel/current", "current symlink")
	backupSource := flags.String("backup-source", "", "PostgreSQL backup 源")
	backupPath := flags.String("backup-path", "", "备份目标")
	configPath := flags.String("config-path", "/etc/server-panel/installer-config.json", "访问配置路径")
	healthURL := flags.String("health", "http://127.0.0.1:8080/health", "health URL")
	readyURL := flags.String("ready", "http://127.0.0.1:8080/ready", "ready URL")
	if err := flags.Parse(args); err != nil {
		return err
	}
	engine := newEngine()
	if !*apply {
		fmt.Printf("%s 规划步骤：\n", operation)
		for _, step := range engine.Steps(operation) {
			fmt.Printf("[%d/%d] %s\n", step.Number, step.Total, step.Title)
		}
		return nil
	}
	if operation == installer.OperationUpdate {
		manifestPath := filepath.Join(*releaseDir, "release-manifest.json")
		manifest, err := installer.LoadReleaseManifest(manifestPath)
		if err != nil {
			return err
		}
		result, err := engine.Update(context.Background(), installer.UpdateOptions{Manifest: manifest, ReleaseDir: *releaseDir, BaseDir: *baseDir, CurrentPath: *currentPath, BackupSource: *backupSource, BackupPath: *backupPath, Apply: true, HealthURL: *healthURL, ReadyURL: *readyURL})
		printResult(result)
		return err
	}
	if operation == installer.OperationInitialize {
		config, err := readConfig(*configPath)
		if err != nil {
			return err
		}
		result, err := engine.Initialize(context.Background(), installer.InitializeOptions{ConfigPath: *configPath, BackupSource: *backupSource, BackupPath: *backupPath, NewConfig: config, Apply: true, HealthURL: *healthURL, ReadyURL: *readyURL})
		printResult(result)
		return err
	}
	return fmt.Errorf("%s 尚未绑定可验证目标；拒绝假成功", operation)
}

func uninstall(args []string) error {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "执行真实卸载")
	purge := flags.Bool("purge", false, "完全清除 Panel-owned 数据")
	confirmation := flags.String("confirm", "", "完全清除必须为 PURGE")
	if err := flags.Parse(args); err != nil {
		return err
	}
	result, err := newEngine().Uninstall(context.Background(), installer.UninstallOptions{Apply: *apply, Purge: *purge, Confirmation: *confirmation})
	printResult(result)
	return err
}

func backup(args []string) error {
	flags := flag.NewFlagSet("backup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("source", "", "备份源文件")
	destination := flags.String("destination", "", "目标文件")
	version := flags.String("panel-version", "", "Panel 版本")
	schema := flags.Int("schema-version", runtimecontract.CurrentSchemaVersion, "schema 版本")
	includeConfig := flags.Bool("include-config", true, "是否包含配置")
	if err := flags.Parse(args); err != nil {
		return err
	}
	metadata, err := newEngine().CreateBackup(*source, *destination, *version, *schema, *includeConfig)
	if err == nil {
		encoded, _ := json.Marshal(metadata)
		fmt.Println(string(encoded))
	}
	return err
}

func restore(args []string) error {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("source", "", "已校验备份")
	destination := flags.String("destination", "", "恢复目标")
	checksum := flags.String("sha256", "", "备份 sha256")
	confirm := flags.Bool("confirm", false, "明确确认恢复")
	if err := flags.Parse(args); err != nil {
		return err
	}
	return newEngine().RestoreBackup(*source, *destination, *checksum, *confirm)
}

func status() error {
	root := os.Getenv("PANEL_INSTALLER_ROOT")
	if root == "" {
		root = "/var/lib/server-panel-installer"
	}
	_, journalErr := os.Stat(filepath.Join(root, "installation-journal.json"))
	_, inventoryErr := os.Stat(filepath.Join(root, "installation-inventory.json"))
	fmt.Printf("Panel: %s\nPostgreSQL: UNKNOWN\nPrometheus: UNKNOWN\nRelay: UNKNOWN\nHealth: UNKNOWN\nReady: UNKNOWN\nInstaller journal: %s\nInventory: %s\n", panelState(root), fileState(journalErr), fileState(inventoryErr))
	return nil
}
func doctor() error {
	engine := newEngine()
	report, err := installer.EvaluatePreflight(context.Background(), engine.Probe, installer.PreflightOptions{Ports: []int{80, 443, 8080, 9090}})
	if err != nil {
		return err
	}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(encoded))
	return nil
}
func panelState(root string) string {
	if _, err := os.Stat(filepath.Join(root, "installation-inventory.json")); err == nil {
		return "INSTALLED_OR_PARTIAL"
	}
	return "NOT_INSTALLED"
}
func fileState(err error) string {
	if err == nil {
		return "PRESENT"
	}
	return "ABSENT"
}

func readConfig(path string) (installer.Config, error) {
	config := installer.Config{ListenAddress: "0.0.0.0", HTTPPort: 8080, HTTPSPort: 8443, AdminUsername: "admin", DatabaseMode: "managed", PrometheusMode: "managed", MirrorProfile: "CN_FAST", RelayEnabled: true, ReleaseChannel: "stable"}
	if path == "" {
		return config, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return config, err
	}
	return config, nil
}
func readSecret(path string) (string, error) {
	if path == "" {
		path = os.Getenv("PANEL_ADMIN_PASSWORD_FILE")
	}
	if path == "" {
		// Interactive input is kept in memory only.  It is deliberately not a
		// flag, environment value, journal field, or log line.  For automation,
		// prefer PANEL_ADMIN_PASSWORD_FILE with mode 0600.
		fmt.Fprint(os.Stderr, "管理员密码（不会写入日志）：")
		line, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(line)), err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("password file must be mode 0600")
	}
	data, err := os.ReadFile(path)
	return strings.TrimSpace(string(data)), err
}
func printResult(result installer.OperationResult) {
	if result.ID == "" {
		return
	}
	fmt.Printf("installation_id=%s status=%s\n", result.ID, result.Status)
	for _, step := range result.Steps {
		fmt.Printf("[%s] %s\n", step.Status, step.Step)
	}
}
func checksum(data []byte) string { value := sha256.Sum256(data); return hex.EncodeToString(value[:]) }
