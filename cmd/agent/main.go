// server-panel-agent registers a host and reports monitoring data through outbound HTTP.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

var version = runtimecontract.AgentVersion()

// rootFileAccess reports whether this Agent can serve the whole filesystem:
// it is root itself, or a root broker is installed.
func rootFileAccess() bool {
	if os.Geteuid() == 0 {
		return true
	}
	if _, err := os.Stat(softwarebroker.SocketPath); err == nil {
		return true
	}
	_, err := os.Stat("/etc/systemd/system/server-panel-software-broker.service")
	return err == nil
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "register":
		register(os.Args[2:])
	case "re-enroll":
		reEnroll(os.Args[2:])
	case "update-panel-url":
		updatePanelURL(os.Args[2:])
	case "check-config":
		if err := checkConfig(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "migrate-file-roots":
		if err := migrateFileRoots(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "run":
		run(os.Args[2:])
	case "inventory":
		printInventory()
	case "desktop-helper":
		openAgentLog("desktop-helper")
		if err := agentclient.RunDesktopHelper(os.Args[2:]); err != nil {
			log.Printf("desktop helper: %v", err)
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "software-helper":
		if err := runSoftwareHelper(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "software-broker":
		if err := runSoftwareBroker(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "operation-helper":
		if err := runOperationHelper(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "setup-privileged-software":
		if err := setupPrivilegedSoftware(); err != nil {
			log.Fatal(err)
		}
	case "version":
		fmt.Println(version)
	case "probe-run":
		if err := probeRun(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}
func checkConfig(args []string) error {
	flags := flag.NewFlagSet("check-config", flag.ContinueOnError)
	path := flags.String("config", defaultConfigPath(), "existing enrolled configuration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected configuration argument")
	}
	config, err := loadConfig(*path)
	if err != nil {
		return errors.New("unable to read enrolled Agent configuration")
	}
	if err := config.ValidateRegistered(); err != nil {
		return errors.New("enrolled Agent configuration is invalid")
	}
	fmt.Println("Enrolled V8 configuration validated; credentials and transport policy preserved.")
	return nil
}
func usage() {
	fmt.Fprintln(os.Stderr, "usage: server-panel-agent register|re-enroll|update-panel-url|run|inventory|software-helper|software-broker|operation-helper|setup-privileged-software|probe-run|version")
}

func printInventory() {
	items, err := agentclient.CollectInventory()
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(items); err != nil {
		log.Fatal(err)
	}
}
func register(args []string) {
	flags := flag.NewFlagSet("register", flag.ExitOnError)
	panel := flags.String("panel-url", "", "HTTP or HTTPS Panel URL")
	host := flags.String("host-id", "", "Panel Host ID")
	agentID := flags.String("agent-id", "", "Panel-issued Agent ID")
	configPath := flags.String("config", defaultConfigPath(), "config path")
	tokenStdin := flags.Bool("token-stdin", false, "read one-time token from stdin")
	roots := flags.String("allowed-roots", "", "colon or comma separated absolute directories the file manager may use")
	caFile := flags.String("ca-file", "", "PEM certificate(s) to trust for an HTTPS Panel URL (self-signed panels)")
	flags.Parse(args)
	if *panel == "" {
		log.Fatal("panel-url is required")
	}
	trusted := ""
	if *caFile != "" {
		raw, err := os.ReadFile(*caFile)
		if err != nil {
			log.Fatal("read ca-file: ", err)
		}
		trusted = strings.TrimSpace(string(raw))
	}
	var allowedRoots []string
	for _, root := range strings.FieldsFunc(*roots, func(r rune) bool { return r == ':' || r == ',' }) {
		root = filepath.Clean(strings.TrimSpace(root))
		if !filepath.IsAbs(root) || root == "/" {
			log.Fatalf("allowed root %q must be an absolute directory other than /", root)
		}
		allowedRoots = append(allowedRoots, root)
	}
	if !*tokenStdin {
		log.Fatal("registration token must be supplied through standard input; use the installer or pipe a token into server-panel-agent register with --token-stdin")
	}
	tokenBytes, err := readSecret()
	if err != nil {
		log.Fatal(err)
	}
	identity, err := agentclient.Identity()
	if err != nil {
		log.Fatal(err)
	}
	config := agentclient.Config{PanelURL: *panel, HostID: *host, AgentID: *agentID, AgentVersion: version, TrustedCAPEM: trusted}
	registered, err := agentclient.Register(context.Background(), config, string(tokenBytes), identity)
	if err != nil {
		log.Fatal("registration failed: ", err)
	}
	if len(allowedRoots) > 0 {
		registered.AllowedRoots = allowedRoots
	}
	if err = saveConfig(*configPath, registered); err != nil {
		log.Fatal("save credential: ", err)
	}
	log.Printf("registered agent %s for host %s", registered.AgentID, registered.HostID)
}

// reEnroll rotates the Panel-issued Agent credential without discarding the
// existing host identity or transport policy (Relay endpoints, TLS trust,
// restricted file roots, and proxy settings).
func reEnroll(args []string) {
	if err := runReEnroll(args); err != nil {
		log.Fatal("Agent re-enrollment failed: ", err)
	}
}

func runReEnroll(args []string) error {
	flags := flag.NewFlagSet("re-enroll", flag.ExitOnError)
	panel := flags.String("panel-url", "", "optional replacement HTTP or HTTPS Panel URL")
	configPath := flags.String("config", defaultConfigPath(), "existing registered config path")
	tokenStdin := flags.Bool("token-stdin", false, "read one-time token from stdin")
	flags.Parse(args)
	if !*tokenStdin {
		return errors.New("registration token must be supplied through standard input; use --token-stdin")
	}
	config, err := loadConfig(*configPath)
	if err != nil {
		return fmt.Errorf("load existing Agent config: %w", err)
	}
	tokenBytes, err := readSecret()
	if err != nil {
		return fmt.Errorf("read registration token: %w", err)
	}
	defer func() {
		for i := range tokenBytes {
			tokenBytes[i] = 0
		}
	}()
	registered, err := reEnrollConfig(context.Background(), config, string(tokenBytes), *panel)
	if err != nil {
		return err
	}
	if err = saveConfig(*configPath, registered); err != nil {
		return fmt.Errorf("save re-enrolled Agent config: %w", err)
	}
	log.Printf("re-enrolled agent %s for host %s", registered.AgentID, registered.HostID)
	return nil
}

func reEnrollConfig(ctx context.Context, config agentclient.Config, token, panelURL string) (agentclient.Config, error) {
	if err := config.ValidateRegistered(); err != nil {
		return agentclient.Config{}, fmt.Errorf("existing Agent config is incomplete: %w", err)
	}
	if strings.TrimSpace(panelURL) != "" {
		config.PanelURL = strings.TrimSpace(panelURL)
	}
	if err := config.ValidateRegistered(); err != nil {
		return agentclient.Config{}, err
	}
	previousAgentID, previousHostID := config.AgentID, config.HostID
	config.AgentVersion = version
	identity, err := agentclient.Identity()
	if err != nil {
		return agentclient.Config{}, err
	}
	registered, err := agentclient.Register(ctx, config, token, identity)
	if err != nil {
		return agentclient.Config{}, err
	}
	if registered.AgentID != previousAgentID || registered.HostID != previousHostID {
		return agentclient.Config{}, errors.New("re-enrollment returned a different Agent or Host identity")
	}
	return registered, nil
}

// updatePanelURL migrates an existing enrolled Agent to the HTTP-only Panel
// transport without changing its Agent ID, Host ID, or credential.
func updatePanelURL(args []string) {
	flags := flag.NewFlagSet("update-panel-url", flag.ExitOnError)
	panel := flags.String("panel-url", "", "HTTP or HTTPS Panel URL")
	configPath := flags.String("config", defaultConfigPath(), "config path")
	flags.Parse(args)
	config, err := migratePanelURL(*configPath, *panel)
	if err != nil {
		log.Fatal("migrate agent transport: ", err)
	}
	log.Printf("updated panel URL for agent %s", config.AgentID)
}

func migratePanelURL(configPath, panelURL string) (agentclient.Config, error) {
	if strings.TrimSpace(panelURL) == "" {
		return agentclient.Config{}, errors.New("panel-url is required")
	}
	config, err := loadConfig(configPath)
	if err != nil {
		return agentclient.Config{}, err
	}
	config.PanelURL = strings.TrimSpace(panelURL)
	if err = config.ValidateRegistered(); err != nil {
		return agentclient.Config{}, err
	}
	if err = saveConfig(configPath, config); err != nil {
		return agentclient.Config{}, err
	}
	return config, nil
}
func run(args []string) {
	flags := flag.NewFlagSet("run", flag.ExitOnError)
	configPath := flags.String("config", defaultConfigPath(), "config path")
	interval := flags.Duration("interval", 20*time.Second, "heartbeat and metrics interval")
	flags.Parse(args)
	if *interval < 15*time.Second || *interval > 60*time.Second {
		log.Fatal("interval must be between 15s and 60s")
	}
	if handled, err := runWindowsService(func(ctx context.Context) error {
		return runAgent(ctx, *configPath, *interval)
	}); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := runAgent(context.Background(), *configPath, *interval); err != nil {
		log.Fatal(err)
	}
}
func runAgent(ctx context.Context, configPath string, interval time.Duration) error {
	takeNotifyEnv()
	if err := protectAgentProcess(); err != nil {
		return errors.New("unable to protect Agent process boundary")
	}
	config, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if err = config.ValidateRegistered(); err != nil {
		return err
	}
	// The enrolled IDs and credential are durable, but the reported version
	// belongs to the running binary and must change after an in-place upgrade.
	config.AgentVersion = version
	collector := &agentclient.LinuxCollector{}
	// Compose deployments use a narrow, fixed workspace in addition to any
	// operator-provided file roots. This keeps the declarative deployment path
	// usable on newly enrolled Linux Agents without granting arbitrary access.
	allowedRoots := append([]string(nil), config.AllowedRoots...)
	panelWorkspaces := []string{"/opt/server-panel/compose", "/etc/server-panel/compose", "/opt/server-panel/apps", "/var/lib/server-panel/data/backups"}
	if runtime.GOOS == "windows" {
		// Windows has no fixed panel workspaces; without configured roots
		// the file manager serves the fixed drives.
		panelWorkspaces = nil
		if len(allowedRoots) == 0 {
			allowedRoots = agentclient.DefaultFileRoots()
		}
	}
	for _, root := range panelWorkspaces {
		found := false
		for _, existing := range allowedRoots {
			if filepath.Clean(existing) == root {
				found = true
				break
			}
		}
		if !found {
			allowedRoots = append(allowedRoots, root)
		}
	}
	// With a root broker the file manager has the same reach as the host's
	// root terminal; what must not be removed is refused by fileaccess.Protected.
	if runtime.GOOS == "linux" && rootFileAccess() {
		allowedRoots = []string{"/"}
	}
	operations := agentclient.NewOperations(fileaccess.Policy{AllowedRoots: allowedRoots})
	// Windows scheduled tasks (the panel's crontab format) run in the Agent.
	agentclient.StartWindowsCron(ctx)
	agentclient.StartWindowsNginx(ctx)
	if runtime.GOOS == "windows" {
		ensureWindowsSystemPath()
	}
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		operations.UseFileBroker(func(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
			return softwarebroker.RelayFile(ctx, softwarebroker.SocketPath, roots, frame, send)
		})
	}
	tunnel := agentclient.NewTunnelSupervisor(config, operations.Dispatch)
	tunnel.Start(ctx)
	defer tunnel.Stop()
	// Security events (logins, privilege use, account changes, container
	// operations) go to the panel's log audit every few seconds.
	agentclient.StartLogShipping(ctx, config, configPath, version)
	agentclient.StartOpsLogShipping(ctx, config, configPath)
	// The black box keeps the last half hour on the host and seals it when
	// something goes wrong (O2, Linux only).
	agentclient.StartBlackbox(ctx, config, configPath)
	// Desktop provisioning is an explicit, audited operation. Heartbeat and
	// bootstrap paths must never install software or change a host firewall.
	provision := agentclient.ProvisionResult{State: "requires_confirmation"}
	// Tunnel changes are logged as they happen, counted from
	// "disconnected": on a busy host the tunnel is often up before the log
	// shipping and black box above have started, and reading the status only
	// then hid the "connected" line the upgrade waits for, so good upgrades
	// were rolled back.
	go logTunnelStatus(ctx, tunnel, agentclient.TunnelDisconnected, 2*time.Second)
	var lastHTTPSAttempt time.Time
	report := func() bool {
		// Keep the report deadline above the combined identity and metrics
		// collection time while still bounding a stuck collector.
		reportCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		// Rebuild the HTTP client for every report so HTTP(S)_PROXY and
		// NO_PROXY changes after Wi-Fi/VPN transitions take effect without
		// reusing a stale socket or proxy configuration.
		client, clientErr := agentclient.NewHTTPClient(config)
		if clientErr != nil {
			log.Printf("agent HTTP client unavailable: %v", clientErr)
			return false
		}
		defer client.CloseIdleConnections()
		identity, err := agentclient.Identity()
		identity.RemoteDesktop.ProvisionState = provision.State
		identity.RemoteDesktop.ManagedByPanel = provision.ManagedByPanel
		if err == nil {
			var advice agentclient.HeartbeatAdvice
			advice, err = agentclient.Heartbeat(reportCtx, client, config, identity, protocol.TunnelReport{Status: string(tunnel.Status()), LastError: tunnel.LastError()})
			if err == nil && advice.TunnelOnline != nil && !*advice.TunnelOnline {
				log.Printf("panel reports tunnel offline during heartbeat; forcing tunnel reconnect")
				tunnel.Reconnect()
			}
			// An Agent on plain HTTP moves to the panel's HTTPS address once
			// that address answers with the advertised certificate; it then
			// restarts cleanly so the tunnel uses it too.
			if next, ok := agentclient.HTTPSMigration(config, advice); err == nil && ok && time.Since(lastHTTPSAttempt) > 30*time.Minute {
				lastHTTPSAttempt = time.Now()
				if migrateToHTTPS(reportCtx, configPath, next, identity) {
					log.Printf("switched to HTTPS (%s); restarting", next.PanelURL)
					return true
				}
			}
		}
		if err == nil {
			var sample interface{}
			sample, err = collector.Collect(time.Now())
			if err == nil {
				err = agentclient.Metrics(reportCtx, client, config, sample)
			}
		}
		if err == nil && hasCapability(agentclient.InventoryCapabilities(), "inventory") {
			inventory, inventoryErr := agentclient.CollectInventory()
			if inventoryErr == nil {
				err = agentclient.Inventory(reportCtx, client, config, inventory)
			} else {
				err = inventoryErr
			}
		}
		if err != nil {
			log.Printf("agent report failed: %v", err)
		}
		return false
	}
	// systemd restarts the Agent when the report loop stops turning
	// (WatchdogSec in the unit): a collector stuck past its deadline would
	// otherwise leave the host silently offline.
	alive := startAgentWatchdog(ctx, 3*time.Minute)
	alive()
	if report() {
		return errors.New("restarting for HTTPS migration")
	}
	alive()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			alive()
			if report() {
				return errors.New("restarting for HTTPS migration")
			}
		}
	}
}

// migrateToHTTPS verifies the HTTPS address with a heartbeat that trusts only
// the advertised certificate bundle, then saves it.
func migrateToHTTPS(ctx context.Context, configPath string, next agentclient.Config, identity protocol.Identity) bool {
	client, err := agentclient.NewHTTPClient(next)
	if err == nil {
		_, err = agentclient.Heartbeat(ctx, client, next, identity)
	}
	if err != nil {
		log.Printf("HTTPS panel address not usable yet (%s): %v", next.PanelURL, err)
		return false
	}
	if err := saveConfig(configPath, next); err != nil {
		log.Printf("save HTTPS panel address: %v", err)
		return false
	}
	return true
}

func hasCapability(capabilities []string, wanted string) bool {
	for _, capability := range capabilities {
		if capability == wanted {
			return true
		}
	}
	return false
}
func saveConfig(path string, config agentclient.Config) error {
	if strings.TrimSpace(config.Credential) == "" {
		return errors.New("refusing to save an empty credential")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	temp := path + ".tmp"
	if err = os.WriteFile(temp, body, 0600); err != nil {
		// A Linux install keeps the config directory root-owned (the Agent
		// user may only read it) while the file itself belongs to the Agent:
		// no temporary file can be made beside it, so rewrite it in place.
		if errors.Is(err, os.ErrPermission) {
			return rewriteInPlace(path, body)
		}
		return err
	}
	if err = os.Chmod(temp, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// rewriteInPlace overwrites an existing config file the Agent may write but
// whose directory it may not, then flushes it to disk.
func rewriteInPlace(path string, body []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err = file.Write(body); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func loadConfig(path string) (agentclient.Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return agentclient.Config{}, err
	}
	// Windows ACLs are not represented by os.FileMode permission bits. The
	// Windows installer applies SYSTEM/Administrators ACLs after registration.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return agentclient.Config{}, errors.New("agent config permissions must be 0600")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return agentclient.Config{}, err
	}
	var config agentclient.Config
	// Windows PowerShell 5 writes UTF-8 files with a BOM. Accept that common
	// installer/service configuration form while keeping JSON parsing strict.
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	err = json.Unmarshal(body, &config)
	return config, err
}
func readSecret() ([]byte, error) {
	var value string
	if _, err := fmt.Fscan(os.Stdin, &value); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return []byte(normalizeToken(value)), nil
}

// normalizeToken trims surrounding whitespace and strips a UTF-8 BOM so the
// token sent by the CLI is byte-identical to the one issued (and to a curl
// request), regardless of how it was piped (spaces, LF, CRLF, or BOM).
func normalizeToken(value string) string {
	value = strings.TrimPrefix(value, "\ufeff")
	return strings.TrimSpace(value)
}

func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		if root := os.Getenv("ProgramData"); root != "" {
			return filepath.Join(root, "ServerPanel", "Agent", "config.json")
		}
		return `C:\ProgramData\ServerPanel\Agent\config.json`
	}
	return "/etc/server-panel-agent/config.json"
}

// ensureWindowsSystemPath puts the standard system directories on PATH: a
// service may start with a trimmed PATH, and terminals, scheduled tasks and
// scripts started by the Agent expect powershell, wmic and friends.
func ensureWindowsSystemPath() {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	path := os.Getenv("PATH")
	lower := strings.ToLower(path)
	var missing []string
	for _, dir := range []string{filepath.Join(root, "System32"), root, filepath.Join(root, "System32", "Wbem"), filepath.Join(root, "System32", "WindowsPowerShell", "v1.0")} {
		if !strings.Contains(lower, strings.ToLower(dir)) {
			missing = append(missing, dir)
		}
	}
	if len(missing) > 0 {
		_ = os.Setenv("PATH", strings.Join(missing, ";")+";"+path)
	}
}

// logTunnelStatus logs every change of the tunnel's status from last (and
// the tunnel's last error) until ctx ends.
func logTunnelStatus(ctx context.Context, tunnel interface {
	Status() agentclient.TunnelStatus
	LastError() string
}, last agentclient.TunnelStatus, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if status := tunnel.Status(); status != last {
				log.Printf("agent tunnel status: %s", status)
				if err := tunnel.LastError(); err != "" {
					log.Printf("agent tunnel error: %s", err)
				}
				last = status
			}
		}
	}
}
