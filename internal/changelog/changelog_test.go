package changelog

import (
	"regexp"
	"testing"
)

var itemPath = regexp.MustCompile(`^/[a-z0-9/_-]*$`)

func TestEntries(t *testing.T) {
	list := Entries()
	if len(list) == 0 {
		t.Fatal("changelog.json does not parse")
	}
	for index, entry := range list {
		if index > 0 && entry.Release >= list[index-1].Release {
			t.Fatalf("release %d is not newest first", entry.Release)
		}
		if entry.Date == "" || len(entry.Items) == 0 {
			t.Fatalf("release %d has no date or items", entry.Release)
		}
		for _, item := range entry.Items {
			if item.ZH == "" || item.EN == "" || (item.Area != "panel" && item.Area != "agent" && item.Area != "client") {
				t.Fatalf("release %d: %+v", entry.Release, item)
			}
			if item.Path != "" && (item.Area != "panel" || !itemPath.MatchString(item.Path) || item.Path[:2] == "//") {
				t.Fatalf("release %d: path %q", entry.Release, item.Path)
			}
		}
	}
}

func TestSinceAndReleaseOf(t *testing.T) {
	for version, want := range map[string]int{"2.0.325": 325, "v1.1.0-16fd5c87-r325": 325, "v1.1.0-a4ce80a-r134+90a68811f3": 134, "2.0": 0, "": 0} {
		if got := ReleaseOf(version); got != want {
			t.Fatalf("%q: %d", version, got)
		}
	}
	got := Since(325, 327, "client", "panel")
	if len(got) != 2 || got[0].Release != 327 || got[1].Release != 326 {
		t.Fatalf("since %+v", got)
	}
	for _, entry := range Since(0, 0, "agent") {
		for _, item := range entry.Items {
			if item.Area != "agent" {
				t.Fatalf("area filter %+v", item)
			}
		}
	}
}
