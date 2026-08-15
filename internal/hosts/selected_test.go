package hosts

import "testing"

func TestResolveSelectedUsesURLThenSessionThenFirstAccessibleHost(t *testing.T) {
	visible := []Host{{ID: "a"}, {ID: "b"}}
	if selected := ResolveSelected(visible, "b", "a"); selected.Host == nil || selected.Host.ID != "b" || selected.PersistID != "b" {
		t.Fatalf("URL precedence = %#v", selected)
	}
	if selected := ResolveSelected(visible, "", "b"); selected.Host == nil || selected.Host.ID != "b" || selected.PersistID != "" {
		t.Fatalf("session selection = %#v", selected)
	}
	if selected := ResolveSelected(visible, "", ""); selected.Host == nil || selected.Host.ID != "a" || selected.PersistID != "a" {
		t.Fatalf("fallback selection = %#v", selected)
	}
}

func TestResolveSelectedClearsUnauthorizedOrStaleHosts(t *testing.T) {
	visible := []Host{{ID: "a"}}
	if selected := ResolveSelected(visible, "forbidden", "a"); selected.Host != nil || selected.PersistID != "" || selected.Notice == "" {
		t.Fatalf("forbidden URL = %#v", selected)
	}
	if selected := ResolveSelected(visible, "", "stale"); selected.Host != nil || selected.PersistID != "" || selected.Notice == "" {
		t.Fatalf("stale session = %#v", selected)
	}
	if selected := ResolveSelected(nil, "", ""); selected.Host != nil || selected.Notice == "" {
		t.Fatalf("no hosts = %#v", selected)
	}
}
