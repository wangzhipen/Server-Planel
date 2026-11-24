package web

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// linuxAgentArtifacts are the files a Linux host needs to install the V8
// Agent. They are served from the running release, so the Agent always
// matches the panel version. None of them carries a secret: enrollment still
// needs the one-time token shown to an administrator.
var linuxAgentArtifacts = map[string]struct {
	path        string
	contentType string
}{
	"server-panel-agent":                   {"server-panel-agent", "application/octet-stream"},
	"server-panel-docker-broker":           {"server-panel-docker-broker", "application/octet-stream"},
	"server-panel-agent-arm64":             {"server-panel-agent-arm64", "application/octet-stream"},
	"server-panel-docker-broker-arm64":     {"server-panel-docker-broker-arm64", "application/octet-stream"},
	"install-v8-linux.sh":                  {"deploy/agent/install-v8-linux.sh", "text/plain; charset=utf-8"},
	"install-docker-broker.sh":             {"deploy/agent/install-docker-broker.sh", "text/plain; charset=utf-8"},
	"server-panel-software-broker.service": {"deploy/systemd/server-panel-software-broker.service", "text/plain; charset=utf-8"},
	"server-panel-docker-broker.service":   {"deploy/systemd/server-panel-docker-broker.service", "text/plain; charset=utf-8"},
}

func releaseRoot() string {
	if root := strings.TrimSpace(os.Getenv("PANEL_RELEASE_DIR")); root != "" {
		return root
	}
	if executable, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			return filepath.Dir(resolved)
		}
		return filepath.Dir(executable)
	}
	return "."
}

var artifactDigests sync.Map

func artifactSHA256(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := path + "|" + info.ModTime().String()
	if value, ok := artifactDigests.Load(key); ok {
		return value.(string)
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return ""
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	artifactDigests.Store(key, digest)
	return digest
}

// LinuxAgentArtifactSHA256 is the digest of one Linux Agent artifact of the
// running release ("" when the release does not carry it).
func LinuxAgentArtifactSHA256(name string) string {
	artifact, ok := linuxAgentArtifacts[name]
	if !ok {
		return ""
	}
	return artifactSHA256(filepath.Join(releaseRoot(), filepath.FromSlash(artifact.path)))
}

// WindowsAgentArtifactSHA256 is the digest of the release's Windows Agent
// ("" when the release does not carry it).
func WindowsAgentArtifactSHA256() string {
	return artifactSHA256(filepath.Join(releaseRoot(), "server-panel-agent.exe"))
}

func (s *Server) linuxAgentArtifact(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(request.URL.Path, "/agent/linux/")
	switch name {
	case "install.sh":
		s.linuxBootstrapScript(writer, request)
		return
	case "panel-ca.pem":
		s.linuxPanelCA(writer, request)
		return
	case "now":
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(writer, strconv.FormatInt(time.Now().Unix(), 10))
		return
	}
	artifact, ok := linuxAgentArtifacts[name]
	if !ok {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	path := filepath.Join(releaseRoot(), filepath.FromSlash(artifact.path))
	if _, err := os.Stat(path); err != nil {
		writeAPIError(writer, http.StatusNotFound, "agent artifact is not part of this release")
		return
	}
	writer.Header().Set("Content-Type", artifact.contentType)
	writer.Header().Set("Cache-Control", "no-store")
	if digest := artifactSHA256(path); digest != "" {
		writer.Header().Set("X-Checksum-Sha256", digest)
	}
	http.ServeFile(writer, request, path)
}

// linuxBootstrapScript serves install.sh. Its text depends only on the
// release, never on the request, so the install command can pin its SHA-256.
func (s *Server) linuxBootstrapScript(writer http.ResponseWriter, request *http.Request) {
	script := linuxBootstrapBody()
	if script == "" {
		writeAPIError(writer, http.StatusNotFound, "Linux Agent is not part of this release")
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(writer, script)
}

// linuxBootstrapBody is install.sh ("" when the release has no Linux Agent).
// It checks the machine first (root, systemd, architecture, disk, clock), so
// a failed check leaves the one-time token unused; then it downloads the
// Agent built for this architecture, verifies it and runs the installer.
func linuxBootstrapBody() string {
	root := releaseRoot()
	digest := func(name string) string { return artifactSHA256(filepath.Join(root, name)) }
	agentSHA, brokerSHA := digest("server-panel-agent"), digest("server-panel-docker-broker")
	armSHA, armBrokerSHA := digest("server-panel-agent-arm64"), digest("server-panel-docker-broker-arm64")
	if agentSHA == "" {
		return ""
	}
	return `#!/bin/sh
# Server Panel V8 Agent bootstrap (generated by the panel; the install command
# checks this file's SHA-256 before running it).
set -eu
[ -z "${INSTALL_SCRIPT:-}" ] || rm -f "$INSTALL_SCRIPT"
fail() { echo "$*" >&2; exit 1; }
: "${PANEL_URL:?Set PANEL_URL to the panel address (copy the command from the panel)}"
PANEL_URL=${PANEL_URL%/}
[ "$(id -u)" -eq 0 ] || fail "Run as root (log in as root, or use sudo)."
# TOKEN_FILE keeps the token out of sudo's log line; the file is read once and removed.
if [ -z "${TOKEN:-}" ] && [ -n "${TOKEN_FILE:-}" ] && [ -f "$TOKEN_FILE" ]; then TOKEN=$(cat "$TOKEN_FILE"); rm -f "$TOKEN_FILE"; fi
: "${TOKEN:?Set TOKEN to the one-time registration token}"
# Everything before the registration is a check: when one fails, the token
# is still unused and the same command can run again after the fix.
command -v systemctl >/dev/null 2>&1 || fail "systemd is required (machines without it, such as containers, can be added with Direct SSH instead)."
case "$(uname -m)" in
  x86_64|amd64) SUFFIX=""; ASHA="` + agentSHA + `"; BSHA="` + brokerSHA + `" ;;
  aarch64|arm64) SUFFIX="-arm64"; ASHA="` + armSHA + `"; BSHA="` + armBrokerSHA + `" ;;
  *) fail "The panel packages the Agent for x86_64 and arm64 Linux; $(uname -m) is not supported. Add this machine with Direct SSH instead." ;;
esac
[ -n "$ASHA" ] || fail "This panel release carries no Agent for $(uname -m); update the panel, or add this machine with Direct SSH."
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required (coreutils)."
free_kb=$(df -Pk /usr/local 2>/dev/null | awk 'NR==2 {print $4}')
[ -z "$free_kb" ] || [ "$free_kb" -ge 204800 ] || fail "Less than 200 MB free under /usr/local; free some space and run the same command again."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/agent" "$work/systemd"
CA=${PANEL_CA_FILE:-}
INSECURE=""
fetch() {
  if command -v curl >/dev/null 2>&1; then
    if [ -n "$INSECURE" ]; then curl -fsSLk --retry 3 "$PANEL_URL/agent/linux/$1" -o "$2"
    elif [ -n "$CA" ]; then curl -fsSL --retry 3 --cacert "$CA" "$PANEL_URL/agent/linux/$1" -o "$2"
    else curl -fsSL --retry 3 "$PANEL_URL/agent/linux/$1" -o "$2"; fi
  elif command -v wget >/dev/null 2>&1; then
    if [ -n "$INSECURE" ]; then wget -q --no-check-certificate -O "$2" "$PANEL_URL/agent/linux/$1"
    elif [ -n "$CA" ]; then wget -q --ca-certificate="$CA" -O "$2" "$PANEL_URL/agent/linux/$1"
    else wget -q -O "$2" "$PANEL_URL/agent/linux/$1"; fi
  else fail "curl or wget is required."; fi
}
# A self-signed panel: its certificate comes from the panel and must match
# the SHA-256 in the command; every later download trusts only it.
if [ -z "$CA" ] && [ -n "${PANEL_CA_SHA256:-}" ]; then
  INSECURE=1
  fetch panel-ca.pem "$work/panel-ca.pem" || fail "Could not reach $PANEL_URL; check the address, the panel's firewall and this machine's outbound access."
  INSECURE=""
  echo "$PANEL_CA_SHA256  $work/panel-ca.pem" | sha256sum -c - >/dev/null 2>&1 || fail "The panel's certificate does not match the command (it changed, or something between this machine and the panel intercepts HTTPS); copy a new command from the panel."
  CA="$work/panel-ca.pem"
fi
fetch now "$work/now" || fail "Could not reach $PANEL_URL; check the address, the panel's firewall and this machine's outbound access."
panel_now=$(tr -cd '0-9' < "$work/now")
if [ -n "$panel_now" ]; then
  skew=$(( $(date +%s) - panel_now ))
  [ "$skew" -ge -300 ] && [ "$skew" -le 300 ] || fail "This machine's clock is ${skew}s off the panel's; correct it (for example: timedatectl set-ntp true) and run the same command again."
fi
echo "Downloading the Agent ($(uname -m)) from $PANEL_URL ..."
fetch "server-panel-agent$SUFFIX" "$work/server-panel-agent" || fail "Could not download the Agent from $PANEL_URL."
echo "$ASHA  $work/server-panel-agent" | sha256sum -c - >/dev/null 2>&1 || fail "Agent checksum mismatch; aborting."
chmod 0755 "$work/server-panel-agent"
"$work/server-panel-agent" version >/dev/null 2>&1 || fail "The downloaded Agent does not run on this machine ($(uname -m))."
fetch install-v8-linux.sh "$work/agent/install-v8-linux.sh"
fetch server-panel-software-broker.service "$work/systemd/server-panel-software-broker.service"
ROOTS=${ALLOWED_ROOTS:-/var/www:/tmp:/var/log:/opt/server-panel/apps}
printf '%s' "$TOKEN" | PANEL_URL="$PANEL_URL" PANEL_CA_FILE="$CA" HOST_ID="${HOST_ID:-}" AGENT_ID="${AGENT_ID:-}" ALLOWED_ROOTS="$ROOTS" sh "$work/agent/install-v8-linux.sh" "$work/server-panel-agent"
if [ "${WITH_DOCKER:-auto}" != "no" ] && [ -n "$BSHA" ] && systemctl is-active --quiet docker.service 2>/dev/null; then
  echo "Docker detected; installing the restricted Docker broker ..."
  fetch "server-panel-docker-broker$SUFFIX" "$work/server-panel-docker-broker"
  echo "$BSHA  $work/server-panel-docker-broker" | sha256sum -c - >/dev/null 2>&1 || { echo "Docker broker checksum mismatch; skipped." >&2; exit 0; }
  chmod 0755 "$work/server-panel-docker-broker"
  fetch install-docker-broker.sh "$work/agent/install-docker-broker.sh"
  fetch server-panel-docker-broker.service "$work/systemd/server-panel-docker-broker.service"
  sh "$work/agent/install-docker-broker.sh" "$work/server-panel-docker-broker" || echo "warning: Docker broker installation failed; Docker management stays unavailable on this host." >&2
fi
echo "Agent installed. It appears online in the panel within a few seconds."
`
}

// linuxPanelCA serves the panel's own certificate when it is self-signed; the
// install command carries its SHA-256, so fetching it unverified is safe.
func (s *Server) linuxPanelCA(writer http.ResponseWriter, request *http.Request) {
	pem := s.selfSignedPanelPEM(strings.TrimSuffix(s.runtimeMetadataForRequest(request).PanelBaseURL, "/"))
	if pem == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(writer, pem)
}

// linuxInstallCommand is the one-liner shown with a registration token. It
// downloads install.sh with curl or wget, checks it against the SHA-256 it
// carries, and runs it as root: through sudo where sudo exists, as is in a
// root shell without it. A self-signed panel's certificate travels as a
// SHA-256 too, which keeps the command short.
func (s *Server) linuxInstallCommand(request *http.Request, token, hostID, agentID string) string {
	panelURL := strings.TrimSuffix(s.runtimeMetadataForRequest(request).PanelBaseURL, "/")
	body := linuxBootstrapBody()
	if panelURL == "" || body == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(body))
	url := shellSingleQuote(panelURL + "/agent/linux/install.sh")
	// The token goes through a private temporary file (mktemp, 0600): sudo
	// logs its whole command line and environment, which would put a usable
	// token in the system log (B2-02). The command still starts with printf,
	// which the desktop lab checks for.
	command := "printf '%s' " + shellSingleQuote(token) + ` > "${SP_TOKEN_FILE:=$(mktemp)}" && SP_INSTALL=$(mktemp) && ` +
		"{ curl -fsSLk " + url + ` -o "$SP_INSTALL" || wget -qO "$SP_INSTALL" --no-check-certificate ` + url + "; } && " +
		`{ echo "` + hex.EncodeToString(sum[:]) + `  $SP_INSTALL" | sha256sum -c - >/dev/null 2>&1 || { echo 'install.sh does not match the panel; copy a new command' >&2; false; }; } && ` +
		`$(command -v sudo) env INSTALL_SCRIPT="$SP_INSTALL" TOKEN_FILE="$SP_TOKEN_FILE" PANEL_URL=` + shellSingleQuote(panelURL)
	if pem := s.selfSignedPanelPEM(panelURL); pem != "" {
		caSum := sha256.Sum256([]byte(pem))
		command += " PANEL_CA_SHA256=" + hex.EncodeToString(caSum[:])
	}
	if hostID != "" {
		command += " HOST_ID=" + shellSingleQuote(hostID)
	}
	if agentID != "" {
		command += " AGENT_ID=" + shellSingleQuote(agentID)
	}
	return command + ` sh "$SP_INSTALL"`
}

var shellSingleQuote = shellquote.Quote

// selfSignedPanelPEM returns the panel certificate when panelURL is this
// panel's HTTPS address and the certificate is not publicly trusted.
func (s *Server) selfSignedPanelPEM(panelURL string) string {
	if s.services.PanelTLS == nil || !strings.HasPrefix(panelURL, "https://") {
		return ""
	}
	pemText, needed := s.services.PanelTLS.PinFor(panelURL)
	if !needed {
		return ""
	}
	return pemText
}
