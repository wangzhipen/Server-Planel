package software

import (
	"fmt"
	"net/url"
	"strings"
)

// This independent official binary does not replace an existing distro package
// or Docker CLI plugin. Metadata is pinned to the upstream release digest.
const ManagedComposeVersion = "2.39.4"
const ManagedComposeSHA256 = "7af95166a730b87e172d4fc9aefea8725d3c6c7327d59149267b452114ddb7d4"
const ManagedComposeURL = "https://github.com/docker/compose/releases/download/v2.39.4/docker-compose-linux-x86_64"
const ManagedComposePrefix = DefaultTargetDir + "/docker-compose/" + ManagedComposeVersion
const ManagedComposeBinary = ManagedComposePrefix + "/docker-compose"

func managedComposeArtifact() Artifact {
	return Artifact{SupportedOS: []string{"linux", "ubuntu", "debian", "centos", "rhel", "rocky", "almalinux", "alpine", "opensuse"}, SupportedArch: []string{"amd64", "x86_64"}, InstallMethod: "verified-binary", ArtifactURL: ManagedComposeURL, SHA256: ManagedComposeSHA256, ServiceName: "docker-compose", VersionCommand: ManagedComposeBinary + " version --short", HealthCheck: "verified-binary-version", BinaryPath: "docker-compose", Steps: []string{"stage official pinned binary", "verify target SHA256", "install independent root-owned binary", "verify exact version"}, UninstallMethod: "remove only verified managed binary"}
}

// Validate every ancestor before root writes or executes a managed binary.
// Non-root ownership, writable ancestors and symlinks are never repaired or
// adopted implicitly. The staged, Agent-writable source is copied and checked
// inside the protected prefix before it can become executable.
func composePathGuard(create bool) string {
	check := `test ! -L "$p" || { echo 'managed Compose path is a symlink' >&2; exit 1; }; `
	if create {
		check += `if [ ! -e "$p" ]; then mkdir -- "$p"; chmod 0755 "$p"; fi; `
	}
	check += `test -d "$p"; test "$(stat -c %u "$p")" = 0; mode=$(stat -c %a "$p"); test $((0$mode & 0022)) -eq 0; `
	return "for p in /opt /opt/server-panel /opt/server-panel/software /opt/server-panel/software/docker-compose " + ManagedComposePrefix + "; do " + check + "done; "
}

func managedComposeCommand(operation, id, version string, artifact Artifact) (string, error) {
	if id != "docker-compose" || version != ManagedComposeVersion || artifact.InstallMethod != "verified-binary" || artifact.SHA256 != ManagedComposeSHA256 || artifact.BinaryPath != "docker-compose" {
		return "", ErrArtifactInvalid
	}
	if err := ValidateArtifact(artifact); err != nil {
		return "", err
	}
	staged, err := ArtifactRemotePath(artifact.SHA256)
	if err != nil {
		return "", err
	}
	base := "set -eu; test \"$(id -u)\" = 0; "
	marker := ManagedComposePrefix + "/.server-panel-managed"
	owned := "test -f " + shellQuote(marker) + "; test ! -L " + shellQuote(marker) + "; test \"$(stat -c %u " + shellQuote(marker) + ")\" = 0; test \"$(cat " + shellQuote(marker) + ")\" = " + shellQuote(ManagedComposeSHA256) + "; "
	binaryGuard := "test -f " + shellQuote(ManagedComposeBinary) + "; test ! -L " + shellQuote(ManagedComposeBinary) + "; test \"$(stat -c %u " + shellQuote(ManagedComposeBinary) + ")\" = 0; mode=$(stat -c %a " + shellQuote(ManagedComposeBinary) + "); test $((0$mode & 0022)) -eq 0; " + checksumCommand(ManagedComposeBinary, ManagedComposeSHA256) + "; "
	if operation == "uninstall" {
		return base + composePathGuard(false) + owned + binaryGuard + "rm -- " + shellQuote(ManagedComposeBinary) + " " + shellQuote(marker) + "; rmdir -- " + shellQuote(ManagedComposePrefix), nil
	}
	if operation != "install" && operation != "upgrade" && operation != "repair" {
		return "", ErrInvalidTask
	}
	arch, err := artifactArchitectureCheck([]string{"amd64"})
	if err != nil {
		return "", err
	}
	return base + arch + composePathGuard(true) + "if [ -e " + shellQuote(ManagedComposeBinary) + " ]; then " + owned + binaryGuard + "fi; test ! -L " + shellQuote(marker) + "; tmp=$(mktemp " + shellQuote(ManagedComposePrefix+"/.compose.XXXXXX") + "); trap 'rm -f -- \"$tmp\"' EXIT; cp -- " + shellQuote(staged) + " \"$tmp\"; printf '%s  %s\\n' " + shellQuote(ManagedComposeSHA256) + " \"$tmp\" | sha256sum -c -; chmod 0755 \"$tmp\"; test \"$(\"$tmp\" version --short)\" = " + shellQuote(ManagedComposeVersion) + "; mv -f -- \"$tmp\" " + shellQuote(ManagedComposeBinary) + "; printf '%s\\n' " + shellQuote(ManagedComposeSHA256) + " > " + shellQuote(marker) + "; chmod 0644 " + shellQuote(marker) + "; " + ManagedComposeBinary + " version --short", nil
}

// ManagedComposeInventoryProbe preserves the distro inventory fallback only
// when this independently managed installation is absent. A corrupt installation
// is an error, never silently reported as an old system package.
func ManagedComposeInventoryProbe() string {
	return "if [ -e " + shellQuote(ManagedComposeBinary) + " ] || [ -L " + shellQuote(ManagedComposeBinary) + " ]; then set -e; " + composePathGuard(false) + "test ! -L " + shellQuote(ManagedComposeBinary) + "; test \"$(stat -c %u " + shellQuote(ManagedComposeBinary) + ")\" = 0; mode=$(stat -c %a " + shellQuote(ManagedComposeBinary) + "); test $((0$mode & 0022)) -eq 0; version=$(" + ManagedComposeBinary + " version --short) || exit 1; test \"$version\" = " + shellQuote(ManagedComposeVersion) + "; printf 'installed\\t%s\\n' \"$version\"; exit 0; fi; "
}

func managedComposePreflight() string {
	guard := `for p in /opt /opt/server-panel /opt/server-panel/software /opt/server-panel/software/docker-compose ` + ManagedComposePrefix + `; do test ! -L "$p"; if [ -e "$p" ]; then test -d "$p"; test "$(stat -c %u "$p")" = 0; mode=$(stat -c %a "$p"); test $((0$mode & 0022)) -eq 0; fi; done; `
	return fmt.Sprintf("set -eu; test \"$(id -u)\" = 0; case \"$(uname -m)\" in x86_64|amd64) ;; *) echo 'Compose artifact supports amd64 only' >&2; exit 1;; esac; command -v sha256sum >/dev/null; command -v stat >/dev/null; command -v mktemp >/dev/null; test -x /usr/bin/docker; /usr/bin/docker info >/dev/null; test $(df -Pk /opt | awk 'NR==2 {print $4}') -ge %d;", 200*1024) + guard
}

func artifactType(artifact Artifact) string {
	if strings.TrimSpace(artifact.InstallMethod) == "verified-binary" {
		return "BINARY"
	}
	return "ARCHIVE"
}

// GitHub release assets use a signed CDN redirect. Only this exact pinned
// catalog source can follow that CDN URL; generic/custom sources still reject
// query-bearing URLs. The host, TLS, userinfo, fragment and resolved addresses
// are checked by the same download validator after this normalization.
func artifactRedirectValidationURL(source string, record ArtifactRecord, target *url.URL) string {
	copy := *target
	if source == ManagedComposeURL && record.SoftwareID == "docker-compose" && record.Version == ManagedComposeVersion && record.SHA256 == ManagedComposeSHA256 && copy.Host == "release-assets.githubusercontent.com" {
		copy.RawQuery = ""
	}
	return copy.String()
}
