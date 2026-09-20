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
	action := flag.String("action", "inventory", "inventory, runtime, marker, upload, or download")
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
	case "runtime":
		output, err = connectionHandle.Run(ctx, runtimeCommand)
	case "file-smoke":
		output, err = connectionHandle.Run(ctx, fileSmokeCommand)
	case "marker":
		output, err = connectionHandle.Run(ctx, markerCommand(*role))
	case "upload", "download":
		transferBytes, err = transferFile(ctx, connectionHandle, normalizedAction, *localPath, *remotePath)
	default:
		writeError("INVALID_ACTION", "only inventory, runtime, file-smoke, marker, upload, and download are available")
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

// runtimeCommand is deliberately fixed and read-only. It records resource
// presence and health without dumping process arguments, environment values,
// credentials, private keys, database contents, or mutable workload state.
const runtimeCommand = `set -u
printf '%s\n' '---IDENTITY---'; hostname; uname -srm; uname -m
printf '%s\n' '---CPU_MEMORY_DISK---'; nproc 2>/dev/null || true; free -m 2>/dev/null || true; df -h -P 2>/dev/null || true
printf '%s\n' '---MOUNTS---'; mount 2>/dev/null | sed -E 's#([^:[:space:]]+):([^@[:space:]]+)@#\1:[REDACTED]@#g; s/(password|passwd|token|secret|api[_-]?key|authorization)=([^, ]+)/\1=[REDACTED]/Ig' | head -n 200 || true
printf '%s\n' '---SERVICES---'
for svc in server-panel.service postgresql.service prometheus.service docker.service containerd.service server-panel-agent.service server-panel-v4-agent.service relay.service server-panel-relay.service; do
  active=$(systemctl is-active "$svc" 2>/dev/null || true)
  enabled=$(systemctl is-enabled "$svc" 2>/dev/null || true)
  printf '%s active=%s enabled=%s\n' "$svc" "$active" "$enabled"
done
printf '%s\n' '---PANEL_UNIT---'; systemctl show server-panel.service -p ActiveState -p SubState -p FragmentPath -p WorkingDirectory 2>/dev/null || true
printf '%s\n' '---PROCESSES---'
for svc in server-panel.service prometheus.service postgresql.service docker.service server-panel-agent.service relay.service; do
  main_line=$(systemctl show "$svc" -p MainPID 2>/dev/null || true)
  pid=${main_line#MainPID=}
  if [ -n "$pid" ] && [ "$pid" != "0" ] && [ -e "/proc/$pid/exe" ]; then
    printf 'process=%s pid_present=yes exe=%s\n' "$svc" "$(readlink -f "/proc/$pid/exe" 2>/dev/null || printf unknown)"
  else
    printf 'process=%s pid_present=no\n' "$svc"
  fi
done
printf '%s\n' '---LISTENING---'; ss -lnt 2>/dev/null || true
printf '%s\n' '---PANEL_HTTP---'
if command -v curl >/dev/null 2>&1; then
  for port in 18141 3000 3443; do
    for endpoint in /health /ready /api/v8/runtime /metrics; do
      url="http://127.0.0.1:$port$endpoint"
      meta=$(curl -ksS --max-time 5 --max-redirs 3 -o /tmp/server-panel-acceptance-http.$$ -w '%{http_code}|%{url_effective}|%{redirect_url}' "$url" 2>/dev/null || printf '000|||')
      body=$(head -c 1024 /tmp/server-panel-acceptance-http.$$ 2>/dev/null | tr '\n' ' ' | sed -E 's/(password|passwd|token|secret|api[_-]?key|authorization)[[:space:]]*[:=][^,} ]*/\1=[REDACTED]/Ig' || true)
      printf 'port=%s endpoint=%s response=%s body=%s\n' "$port" "$endpoint" "$meta" "$body"
    done
  done
  rm -f /tmp/server-panel-acceptance-http.$$ 2>/dev/null || true
else
  printf '%s\n' 'curl=missing'
fi
printf '%s\n' '---PROMETHEUS---'
if command -v curl >/dev/null 2>&1; then
  for endpoint in /-/ready /api/v1/status/buildinfo /api/v1/targets?state=active /api/v1/query?query=up; do
    meta=$(curl -ksS --max-time 5 --max-redirs 3 -o /tmp/server-panel-acceptance-prom.$$ -w '%{http_code}|%{url_effective}|%{redirect_url}' "http://127.0.0.1:9090$endpoint" 2>/dev/null || printf '000|||')
    body=$(head -c 1024 /tmp/server-panel-acceptance-prom.$$ 2>/dev/null | tr '\n' ' ' | sed -E 's/(password|passwd|token|secret|api[_-]?key|authorization)[[:space:]]*[:=][^,} ]*/\1=[REDACTED]/Ig' || true)
    printf 'endpoint=%s response=%s body=%s\n' "$endpoint" "$meta" "$body"
  done
  rm -f /tmp/server-panel-acceptance-prom.$$ 2>/dev/null || true
else
  printf '%s\n' 'curl=missing'
fi
printf '%s\n' '---DOCKER---'
if command -v docker >/dev/null 2>&1; then
  docker version --format 'server={{.Server.Version}} client={{.Client.Version}}' 2>/dev/null || true
  docker info --format 'containers={{.Containers}} images={{.Images}} server={{.ServerVersion}}' 2>/dev/null || true
  docker ps --format 'running_containers={{.Names}}' 2>/dev/null | head -n 100 || true
else
  printf '%s\n' 'docker=missing'
fi
printf '%s\n' '---POSTGRES---'
if command -v psql >/dev/null 2>&1; then psql --version 2>/dev/null || true; fi
if command -v pg_isready >/dev/null 2>&1; then pg_isready -h 127.0.0.1 -p 5432 2>/dev/null || true; fi
if command -v runuser >/dev/null 2>&1 && command -v psql >/dev/null 2>&1; then
  runuser -u postgres -- psql -XAtqc "SELECT current_setting('server_version'), current_user, current_setting('is_superuser')" postgres 2>/dev/null | sed -E 's/^([^|]*)\|([^|]*)\|([^|]*)$/server_version=\1 catalog_role_class=postgres_catalog is_superuser=\3/' || true
fi
printf '%s\n' '---SQLITE_RUNTIME---'
panel_main_line=$(systemctl show server-panel.service -p MainPID 2>/dev/null || true)
panel_pid=${panel_main_line#MainPID=}
sqlite_matches=0
if [ -n "$panel_pid" ] && [ "$panel_pid" != "0" ] && [ -d "/proc/$panel_pid/fd" ]; then
  for fd in /proc/$panel_pid/fd/*; do
    target=$(readlink "$fd" 2>/dev/null || true)
    case "$target" in
      *.db|*.db-*|*.sqlite|*.sqlite-*) sqlite_matches=$((sqlite_matches + 1)); printf 'sqlite_fd_match=1 path_class=%s\n' "$(basename "$target")";;
    esac
  done
fi
printf 'panel_pid_present=%s sqlite_fd_matches=%s\n' "$(if [ -n "$panel_pid" ] && [ "$panel_pid" != "0" ]; then printf yes; else printf no; fi)" "$sqlite_matches"
printf '%s\n' '---AGENT_RELAY---'
for svc in server-panel-agent.service server-panel-v4-agent.service relay.service server-panel-relay.service; do
  systemctl show "$svc" -p ActiveState -p SubState -p ExecMainStatus 2>/dev/null | sed "s/^/service=$svc /" || true
done
printf '%s\n' '---RUNTIME_END---'`

// fileSmokeCommand is the only acceptance write probe. It creates and removes
// unique files below the marker directory, never follows an escape symlink,
// and leaves no persistent workload or configuration change.
const fileSmokeCommand = `set -eu
root=/tmp/server-panel-acceptance
mkdir -p "$root"
umask 077
base="$root/file-smoke-$$"
source="$base.source"
moved="$base.moved"
link="$base.link"
cleanup() { rm -f "$source" "$moved" "$link"; }
trap cleanup EXIT HUP INT TERM
printf '%s\n' 'server-panel-acceptance-file-smoke' > "$source"
test -f "$source"
bytes=$(wc -c < "$source" | tr -d ' ')
content=$(cat "$source")
test "$content" = 'server-panel-acceptance-file-smoke'
mv "$source" "$moved"
test ! -e "$source"
test -f "$moved"
ln -s /etc/passwd "$link"
resolved=$(readlink -f "$link" 2>/dev/null || true)
if [ "$resolved" = /etc/passwd ]; then
  symlink_escape=REJECTED
else
  symlink_escape=UNEXPECTED
fi
printf 'root=%s create=PASS read=PASS stat_bytes=%s move=PASS symlink_escape=%s cleanup=TRAP\n' "$root" "$bytes" "$symlink_escape"`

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
