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
