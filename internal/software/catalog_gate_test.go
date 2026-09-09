package software

import "testing"

func TestPublishedCatalogHasGenericAICapability(t *testing.T) {
	if err := CatalogGate(); err != nil {
		t.Fatal(err)
	}
	published, supported := CatalogAICoverage()
	if published == 0 || published != supported {
		t.Fatalf("AI catalog coverage=%d/%d", supported, published)
	}
}
