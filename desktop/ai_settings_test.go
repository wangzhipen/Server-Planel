//go:build windows

package main

import "testing"

func TestAISettings(t *testing.T) {
	t.Cleanup(func() { setAIShell(""); forgetAIBrowserSite("") })
	for _, choice := range []string{"powershell", "cmd", "bash"} {
		setAIShell(choice)
		if got := defaultAIShell(); got != choice {
			t.Fatalf("chosen %s, default %s", choice, got)
		}
	}
	setAIShell("")
	if want := map[bool]string{true: "bash", false: "powershell"}[gitBash() != ""]; defaultAIShell() != want {
		t.Fatalf("auto = %s, want %s", defaultAIShell(), want)
	}
	if validAIShell("zsh") || !validAIShell("auto") {
		t.Fatal("valid shells")
	}
	forgetAIBrowserSite("")
	allowAIBrowserSite("Docs.Example.com")
	allowAIBrowserSite("b.example.org")
	if sites := listAIBrowserSites(); len(sites) != 2 || sites[0] != "b.example.org" {
		t.Fatalf("sites = %v", sites)
	}
	forgetAIBrowserSite("DOCS.example.com")
	if aiBrowserSiteAllowed("docs.example.com") || !aiBrowserSiteAllowed("b.example.org") {
		t.Fatal("forget one")
	}
	forgetAIBrowserSite("")
	if len(listAIBrowserSites()) != 0 {
		t.Fatal("forget all")
	}
	if terms := listAITermSummaries(); terms == nil {
		t.Fatal("terminals should be an empty list, not null")
	}
}
