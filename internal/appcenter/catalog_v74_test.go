package appcenter

import "testing"

func TestV74CatalogContainsRequiredLightweightApplicationsAndManifestFields(t *testing.T) {
	items := Catalog()
	wanted := map[string]bool{"nginx": false, "redis": false, "uptime-kuma": false, "mariadb": false, "postgresql": false}
	for _, item := range items {
		if _, ok := wanted[item.ID]; ok {
			wanted[item.ID] = true
		}
	}
	for id, present := range wanted {
		if !present {
			t.Fatalf("required app %s missing", id)
		}
	}
	item, err := Get("uptime-kuma")
	if err != nil || item.HealthCheck["type"] == "" || item.BackupPolicy == "" || item.UpgradePolicy == "" {
		t.Fatalf("manifest=%#v err=%v", item, err)
	}
}
