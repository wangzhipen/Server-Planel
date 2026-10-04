package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAndUpgradeKeepReleaseBundleOutsideServiceWriteBoundary(t *testing.T) {
	for _, name := range []string{"install.sh", "upgrade.sh"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(".", name))
			if err != nil {
				t.Fatal(err)
			}
			script := string(data)
			for _, required := range []string{
				`[ ! -L "$release_root" ]`,
				`chown root:root "$BASE" "$BASE/releases"`,
				`chmod 755 "$BASE" "$BASE/releases"`,
				`chown -R root:root`,
				`chmod -R go-w`,
				`server-panel-docker-broker`,
				`SHA256SUMS`,
			} {
				if !strings.Contains(script, required) {
					t.Errorf("%s is missing release protection invariant %q", name, required)
				}
			}
			if strings.Contains(script, `chown -R server-panel:server-panel`) {
				t.Errorf("%s makes the executable release bundle writable by the Panel service user", name)
			}
		})
	}
}

func TestUpgradeRejectsMixedCandidateFrontendAndRuntimePaths(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(".", "upgrade.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, required := range []string{
		`frontend_version=$(sed -n`,
		`frontend_commit=$(sed -n`,
		`react_frontend_version=$(sed -n`,
		`react_build_commit=$(sed -n`,
		`[ "$frontend_version" = "$RUNTIME_VERSION" ]`,
		`[ "$frontend_commit" = "$CANDIDATE_COMMIT" ]`,
		`[ "$react_frontend_version" = "$RUNTIME_VERSION" ]`,
		`[ "$react_build_commit" = "$CANDIDATE_COMMIT" ]`,
		`PANEL_V4_STATIC_DIR=$BASE/current/web/static`,
		`refusing symlink for managed runtime static environment`,
		`refusing symlink for managed systemd drop-in directory`,
		`refusing symlink for managed systemd drop-in`,
		`running Panel binary does not match selected Release`,
		`running Panel static directory does not resolve to the selected Release`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("upgrade.sh is missing mixed-candidate safeguard %q", required)
		}
	}
}

func TestUpgradeSupportsPersistentReleaseStorageOnRequiredMount(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(".", "upgrade.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, required := range []string{
		`configured_releases_dir=$(sed -n 's/^PANEL_RELEASES_DIR=//p' "$STATIC_RUNTIME_ENV" | tail -n 1)`,
		`RELEASES_DIR=${PANEL_RELEASES_DIR:-${configured_releases_dir:-$BASE/releases}}`,
		`mountpoint -q "$RELEASES_MOUNT"`,
		`case "$releases_real/" in "$mount_real/"*)`,
		`REL_DIR="$RELEASES_DIR/$RELEASE"`,
		`STAGE_DIR="$RELEASES_DIR/.${RELEASE}.staging-${STAMP}"`,
		`PANEL_RELEASES_DIR=$RELEASES_DIR`,
		`PANEL_RELEASES_MOUNT=$RELEASES_MOUNT`,
	} {
		if ! strings.Contains(script, required) {
			t.Errorf("upgrade.sh is missing persistent release storage invariant %q", required)
		}
	}
}
