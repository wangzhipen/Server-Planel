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

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

var version = runtimecontract.BuildVersion

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "register":
		register(os.Args[2:])
	case "update-panel-url":
		updatePanelURL(os.Args[2:])
	case "run":
		run(os.Args[2:])
	case "inventory":
		printInventory()
	case "software-helper":
		if err := runSoftwareHelper(os.Args[2:]); err != nil {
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
	default:
		usage()
		os.Exit(2)
	}
}
func usage() {
	fmt.Fprintln(os.Stderr, "usage: server-panel-agent register|update-panel-url|run|inventory|software-helper|operation-helper|setup-privileged-software|version")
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
	flags.Parse(args)
	if *panel == "" {
		log.Fatal("panel-url is required")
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
	config := agentclient.Config{PanelURL: *panel, HostID: *host, AgentID: *agentID, AgentVersion: version}
	registered, err := agentclient.Register(context.Background(), config, string(tokenBytes), identity)
	if err != nil {
		log.Fatal("registration failed: ", err)
	}
	if err = saveConfig(*configPath, registered); err != nil {
		log.Fatal("save credential: ", err)
	}
	log.Printf("registered agent %s for host %s", registered.AgentID, registered.HostID)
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
	client, err := agentclient.NewHTTPClient(config)
	if err != nil {
		log.Fatal(err)
	}
	collector := &agentclient.LinuxCollector{}
	// Compose deployments use a narrow, fixed workspace in addition to any
	// operator-provided file roots. This keeps the declarative deployment path
	// usable on newly enrolled Linux Agents without granting arbitrary access.
	allowedRoots := append([]string(nil), config.AllowedRoots...)
	for _, root := range []string{"/opt/server-panel/compose", "/etc/server-panel/compose", "/opt/server-panel/apps", "/var/lib/server-panel/data/backups"} {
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
	operations := agentclient.NewOperations(fileaccess.Policy{AllowedRoots: allowedRoots})
	tunnel := agentclient.NewTunnelSupervisor(config, operations.Handle)
	tunnel.Start(ctx)
	defer tunnel.Stop()
	// Start the Agent tunnel before the optional Windows desktop provisioner.
	// Provisioning invokes PowerShell and may be slow or unavailable in a
	// non-interactive Service session; it must not prevent the core channel
	// from accepting authorized sessions.
	provision := agentclient.ProvisionResult{State: "pending"}
	lastTunnelStatus := tunnel.Status()
	report := func() {
		// Windows CIM/PowerShell startup can take several seconds on Home
		// editions; keep the report deadline above the combined identity and
		// metrics collection time while still bounding a stuck collector.
		reportCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if provision.State != "ready" {
			provision = agentclient.ProvisionRemoteDesktop(reportCtx)
		}
		identity, err := agentclient.Identity()
		identity.RemoteDesktop.ProvisionState = provision.State
		identity.RemoteDesktop.ManagedByPanel = provision.ManagedByPanel
		if err == nil {
			err = agentclient.Heartbeat(reportCtx, client, config, identity)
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
	}
	report()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if status := tunnel.Status(); status != lastTunnelStatus {
				log.Printf("agent tunnel status: %s", status)
				if err := tunnel.LastError(); err != "" {
					log.Printf("agent tunnel error: %s", err)
				}
				lastTunnelStatus = status
			}
			report()
		}
	}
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
		return err
	}
	if err = os.Chmod(temp, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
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
	return "/etc/server-panel-v4-agent/config.json"
}
