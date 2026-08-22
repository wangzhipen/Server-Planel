package appcenter

import "testing"

func TestCatalogContainsSupportedLinuxApplications(t *testing.T) {
	items := Catalog()
	if len(items) < 6 {
		t.Fatalf("catalog size=%d", len(items))
	}
	item, err := Get("WordPress")
	if err != nil || item.ID != "wordpress" || item.ComposePath == "" || len(item.Services) == 0 {
		t.Fatalf("wordpress template=%#v err=%v", item, err)
	}
	if _, err := Get("unknown"); err == nil {
		t.Fatal("unknown template accepted")
	}
}

func TestCatalogIsDataDriven(t *testing.T) {
	if len(catalogJSON) == 0 {
		t.Fatal("catalog data is empty")
	}
}
