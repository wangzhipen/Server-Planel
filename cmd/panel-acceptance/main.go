package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type target struct {
	Alias string
	IP    string
	Role  string
}

var targets = map[string]target{
	"web01": {Alias: "web01", IP: "192.168.64.125", Role: "PANEL_NODE"},
	"lb01":  {Alias: "lb01", IP: "192.168.64.126", Role: "MANAGED_LINUX_NODE"},
}

var secretLike = regexp.MustCompile(`(?i)(password|token|secret|private[_ -]?key|authorization)\s*[:=]`)

const (
	acceptanceRemoteRoot = "/tmp/server-panel-acceptance"
	maxTransferBytes     = 64 << 20
)

func main() {
	action := flag.String("action", "inventory", "inventory, marker, upload, or download")
	alias := flag.String("host", "", "allowlisted alias: web01 or lb01")
	role := flag.String("role", "", "marker role; defaults to the target role")
	port := flag.Int("port", 22, "SSH port")
	localPath := flag.String("local", "", "local source/destination for upload/download")
	remotePath := flag.String("remote", "", "remote path below /tmp/server-panel-acceptance for upload/download")
	flag.Parse()

	target, ok := targets[strings.ToLower(strings.TrimSpace(*alias))]
	if !ok {
		writeError("TARGET_NOT_ALLOWLISTED", "host must be web01 or lb01")
		return
	}
	if *port != 22 {
		writeError("TARGET_NOT_ALLOWLISTED", "acceptance transport only permits SSH port 22")
		return
	}
	if *role == "" {
		*role = target.Role
	}
	if *role != "PANEL_NODE" && *role != "MANAGED_LINUX_NODE" {
		writeError("INVALID_MARKER_ROLE", "unsupported acceptance marker role")
		return
	}

	prefix := "SP_ACCEPT_" + strings.ToUpper(target.Alias) + "_"
	username := os.Getenv(prefix + "USER")
	password := os.Getenv(prefix + "PASSWORD")
	connection, err := remote.NewAcceptancePasswordConnection(target.IP, *port, username, password)
	if err != nil {
		writeError("CREDENTIAL_MISSING", "acceptance credentials were not supplied through environment")
		return
	}

	observedFingerprint := ""
	hostKeyCallback := func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		host := hostname
		if parsed, _, splitErr := net.SplitHostPort(hostname); splitErr == nil {
			host = parsed
		}
		if host != target.IP {
			return fmt.Errorf("TARGET_NOT_ALLOWLISTED: SSH host %s is not %s", host, target.IP)
		}
		observedFingerprint = ssh.FingerprintSHA256(key)
		expected := strings.TrimSpace(os.Getenv(prefix + "SSH_FINGERPRINT"))
		if expected != "" && expected != observedFingerprint {
			return fmt.Errorf("SSH_HOST_KEY_MISMATCH: observed %s", observedFingerprint)
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client := remote.NewSSHClient(remote.SSHClientOptions{CommandTimeout: 30 * time.Second, MaxCommandOutput: 512 << 10})
	connectionHandle, err := client.Connect(ctx, connection, hostKeyCallback)
	if err != nil {
		writeError(classifyError(err), "acceptance SSH connection failed")
		return
	}
	defer connectionHandle.Close()

	normalizedAction := strings.ToLower(strings.TrimSpace(*action))
	var output string
	var transferBytes int64
	switch normalizedAction {
	case "inventory":
		output, err = connectionHandle.Run(ctx, inventoryCommand)
	case "marker":
		output, err = connectionHandle.Run(ctx, markerCommand(*role))
	case "upload", "download":
		transferBytes, err = transferFile(ctx, connectionHandle, normalizedAction, *localPath, *remotePath)
	default:
		writeError("INVALID_ACTION", "only inventory, marker, upload, and download are available")
		return
	}
	if err != nil {
		code := classifyError(err)
		if normalizedAction == "upload" || normalizedAction == "download" {
			code = "TRANSFER_FAILED"
		}
		writeError(code, "acceptance operation failed")
		return
	}
	writeJSON(map[string]any{
		"status":             "PASS_REAL",
		"targetAlias":        target.Alias,
		"targetHost":         target.IP,
		"targetRole":         target.Role,
		"action":             normalizedAction,
		"hostKeyFingerprint": observedFingerprint,
		"hostKeyMode":        hostKeyMode(prefix),
		"output":             sanitize(output),
		"bytesTransferred":   transferBytes,
		"secretsRecorded":    false,
	})
}

func transferFile(ctx context.Context, connection *remote.SSHConnection, action, localName, remoteName string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if strings.TrimSpace(localName) == "" || strings.TrimSpace(remoteName) == "" {
		return 0, errors.New("local and remote paths are required")
	}
	safeRemote, err := validateRemotePath(remoteName)
	if err != nil {
		return 0, err
	}
	sftpClient, err := connection.OpenSFTP()
	if err != nil {
		return 0, err
	}
	defer sftpClient.Close()
	if err := prepareRemoteRoot(sftpClient); err != nil {
		return 0, err
	}
	if action == "upload" {
		if err := sftpClient.MkdirAll(path.Dir(safeRemote)); err != nil {
			return 0, fmt.Errorf("create remote transfer parent: %w", err)
		}
	}
	if err := validateRemoteParent(sftpClient, safeRemote); err != nil {
		return 0, err
	}
	switch action {
	case "upload":
		return uploadFile(sftpClient, localName, safeRemote)
	case "download":
		return downloadFile(sftpClient, localName, safeRemote)
	default:
		return 0, errors.New("unsupported transfer action")
	}
}

func validateRemotePath(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || strings.ContainsRune(value, 0) {
		return "", errors.New("remote path is empty or contains NUL")
	}
	clean := path.Clean(value)
	if clean == acceptanceRemoteRoot || !strings.HasPrefix(clean, acceptanceRemoteRoot+"/") {
		return "", errors.New("remote path must stay below the acceptance directory")
	}
	for _, part := range strings.Split(strings.TrimPrefix(value, "/"), "/") {
		if part == ".." {
			return "", errors.New("remote path traversal is not allowed")
		}
	}
	return clean, nil
}

func prepareRemoteRoot(client *sftp.Client) error {
	if err := client.MkdirAll(acceptanceRemoteRoot); err != nil {
		return fmt.Errorf("create acceptance directory: %w", err)
	}
	info, err := client.Lstat(acceptanceRemoteRoot)
	if err != nil {
		return fmt.Errorf("stat acceptance directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("acceptance directory is not a real directory")
	}
	realRoot, err := client.RealPath(acceptanceRemoteRoot)
	if err != nil || realRoot != acceptanceRemoteRoot {
		return errors.New("acceptance directory resolves outside its fixed path")
	}
	return nil
}

func validateRemoteParent(client *sftp.Client, remoteName string) error {
	parent := path.Dir(remoteName)
	resolved, err := client.RealPath(parent)
	if err != nil {
		return fmt.Errorf("resolve remote parent: %w", err)
	}
	if resolved != acceptanceRemoteRoot && !strings.HasPrefix(resolved, acceptanceRemoteRoot+"/") {
		return errors.New("remote parent resolves outside the acceptance directory")
	}
	if info, statErr := client.Lstat(remoteName); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("remote transfer target cannot be a symbolic link")
	}
	return nil
}

func uploadFile(client *sftp.Client, localName, remoteName string) (int64, error) {
	input, err := os.Open(filepath.Clean(localName))
	if err != nil {
		return 0, fmt.Errorf("open local upload: %w", err)
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, errors.New("local upload source must be a regular file")
	}
	if info.Size() > maxTransferBytes {
		return 0, errors.New("upload exceeds acceptance transfer limit")
	}
	output, err := client.OpenFile(remoteName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return 0, fmt.Errorf("open remote upload: %w", err)
	}
	defer output.Close()
	written, err := io.Copy(output, io.LimitReader(input, maxTransferBytes+1))
	if err != nil {
		return written, fmt.Errorf("upload: %w", err)
	}
	if written != info.Size() {
		return written, errors.New("upload size changed during transfer")
	}
	return written, nil
}

func downloadFile(client *sftp.Client, localName, remoteName string) (int64, error) {
	input, err := client.Open(remoteName)
	if err != nil {
		return 0, fmt.Errorf("open remote download: %w", err)
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, errors.New("remote download source must be a regular file")
	}
	if info.Size() > maxTransferBytes {
		return 0, errors.New("download exceeds acceptance transfer limit")
	}
	output, err := os.OpenFile(filepath.Clean(localName), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return 0, fmt.Errorf("open local download: %w", err)
	}
	defer output.Close()
	written, err := io.Copy(output, io.LimitReader(input, maxTransferBytes+1))
	if err != nil {
		return written, fmt.Errorf("download: %w", err)
	}
	if written != info.Size() {
		return written, errors.New("download size changed during transfer")
	}
	return written, nil
}

const inventoryCommand = `set -eu
printf '%s\n' '---HOSTNAME---'; hostname
printf '%s\n' '---OS---'; cat /etc/os-release
printf '%s\n' '---KERNEL---'; uname -a
printf '%s\n' '---CPU---'; nproc
printf '%s\n' '---MEMORY---'; free -m
printf '%s\n' '---DISK---'; df -h -P
printf '%s\n' '---NETWORK---'; ip -brief addr 2>/dev/null || ip addr
printf '%s\n' '---ROUTES---'; ip route
printf '%s\n' '---DATE---'; date -u
printf '%s\n' '---SYSTEMD---'; systemctl --version | head -n 1
printf '%s\n' '---LISTENING_TCP---'; ss -lnt 2>/dev/null || true
printf '%s\n' '---RUNNING_SERVICES---'; systemctl list-units --type=service --state=running --no-legend 2>/dev/null | awk '{print $1}' | sort | head -n 200 || true
printf '%s\n' '---PANEL_MARKER---'; if [ -f /etc/server-panel-acceptance ]; then cat /etc/server-panel-acceptance; else printf '%s\n' 'MISSING'; fi`

func markerCommand(role string) string {
	role = strings.ReplaceAll(role, "'", "")
	return fmt.Sprintf("set -eu; umask 077; mkdir -p /etc; printf 'SERVER_PANEL_ACCEPTANCE_ONLY\\nrole=%s\\ntimestamp=%%s\\n' \"$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)\" > /etc/server-panel-acceptance; chmod 600 /etc/server-panel-acceptance; cat /etc/server-panel-acceptance", role)
}

func hostKeyMode(prefix string) string {
	if strings.TrimSpace(os.Getenv(prefix+"SSH_FINGERPRINT")) != "" {
		return "strict-fingerprint"
	}
	return "allowlisted-tofu"
}

func sanitize(value string) string {
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		if secretLike.MatchString(line) {
			lines[i] = "[REDACTED]"
		}
	}
	return strings.Join(lines, "\n")
}

func classifyError(err error) string {
	switch {
	case errors.Is(err, remote.ErrSSHAuth), errors.Is(err, remote.ErrCredentialMissing):
		return "SSH_AUTH_FAILED"
	case errors.Is(err, remote.ErrSSHHostKey):
		return "SSH_HOST_KEY_FAILED"
	case errors.Is(err, remote.ErrTimeout):
		return "SSH_TIMEOUT"
	default:
		return "SSH_CONNECT_FAILED"
	}
}

func writeError(code, message string) {
	writeJSON(map[string]any{"status": "FAIL", "errorCode": code, "message": message, "secretsRecorded": false})
	os.Exit(1)
}

func writeJSON(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(value)
}
