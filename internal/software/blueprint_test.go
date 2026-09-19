package software

import (
	"errors"
	"testing"
)

func TestBlueprintCatalogKeepsKubernetesGoldenPathTruthful(t *testing.T) {
	blueprint, ok := GetBlueprint("kubernetes-single-1.30.1", "")
	if !ok || blueprint.Version != "1.30.1" || blueprint.Status != BlueprintCatalogOnly || !blueprint.Offline {
		t.Fatalf("kubernetes blueprint = %#v", blueprint)
	}
	if _, _, err := ResolveBlueprint(blueprint.ID, blueprint.Version); !errors.Is(err, ErrBlueprintUnavailable) {
		t.Fatalf("catalog-only blueprint resolved with err=%v", err)
	}
	if _, components, err := ResolveBlueprint("lnmp", "stable"); err != nil || len(components) != 3 {
		t.Fatalf("lnmp resolution = %#v, %v", components, err)
	}
}

func TestCatalogEntriesExposeAvailabilityStatus(t *testing.T) {
	items := ListCatalog()
	for _, item := range items {
		if item.Installable && item.Availability != "INSTALLABLE" {
			t.Fatalf("installable %s availability=%q", item.ID, item.Availability)
		}
		if !item.Installable && item.Availability != "CATALOG_ONLY" {
			t.Fatalf("catalog-only %s availability=%q", item.ID, item.Availability)
		}
	}
}
