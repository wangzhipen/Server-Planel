//go:build windows

package main

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The client settings' "AI on this computer" section: whether the assistant's
// channel to the panel is open, the folders it may work in, the terminal
// shell it uses (D10), the outside sites the AI browser was allowed to open
// (D5) and the terminals it has open here.

// execOnline holds, per panel, when its assistant channel connected.
var execOnline sync.Map

// aiShellChoice is the config's AIShell for the execution channel's ops.
var aiShellChoice atomic.Value

func setAIShell(choice string) { aiShellChoice.Store(choice) }

// defaultAIShell is the shell a terminal opens with when none is named:
// the person's choice, else Git Bash when installed, else PowerShell.
func defaultAIShell() string {
	choice, _ := aiShellChoice.Load().(string)
	if choice == "powershell" || choice == "cmd" || choice == "bash" && gitBash() != "" {
		return choice
	}
	if gitBash() != "" {
		return "bash"
	}
	return "powershell"
}

func validAIShell(choice string) bool {
	return choice == "" || choice == "auto" || choice == "bash" || choice == "powershell" || choice == "cmd"
}

func listAIBrowserSites() []string {
	aiBrowserSites.Lock()
	defer aiBrowserSites.Unlock()
	out := make([]string, 0, len(aiBrowserSites.hosts))
	for host := range aiBrowserSites.hosts {
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

// forgetAIBrowserSite takes back one site's allowance, or every one's when
// host is empty; the next visit asks again.
func forgetAIBrowserSite(host string) {
	aiBrowserSites.Lock()
	defer aiBrowserSites.Unlock()
	if host == "" {
		aiBrowserSites.hosts = map[string]bool{}
		return
	}
	delete(aiBrowserSites.hosts, strings.ToLower(host))
}

type aiTermSummary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Folder  string `json:"folder"`
	Shell   string `json:"shell"`
	Alive   bool   `json:"alive"`
	Keep    bool   `json:"keep"`
	Created int64  `json:"created"`
}

// listAITermSummaries are this computer's assistant terminals that still run.
func listAITermSummaries() []aiTermSummary {
	aiTerms.Lock()
	terms := make([]*aiTerm, 0, len(aiTerms.byID))
	for _, t := range aiTerms.byID {
		terms = append(terms, t)
	}
	aiTerms.Unlock()
	out := []aiTermSummary{}
	for _, t := range terms {
		t.mu.Lock()
		if t.alive {
			out = append(out, aiTermSummary{ID: t.id, Name: t.name, Folder: t.dir, Shell: t.shell, Alive: t.alive, Keep: t.keep, Created: t.created})
		}
		t.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

// closeAITerms ends one terminal, or all of them when id is empty.
func closeAITerms(id string) {
	aiTerms.Lock()
	var ending []*aiTerm
	for key, t := range aiTerms.byID {
		if id == "" || key == id {
			ending = append(ending, t)
		}
	}
	aiTerms.Unlock()
	for _, t := range ending {
		t.end("closed")
	}
}

// aiState is the section's data for the window of panelID.
func (a *App) aiState(panelID string) map[string]any {
	state := map[string]any{
		"connected": false, "deviceId": deviceID(), "bash": gitBash() != "",
		"shell": a.config.AIShell, "defaultShell": defaultAIShell(),
		"folders": listAIRoots(), "sites": listAIBrowserSites(), "terminals": listAITermSummaries(),
		"agentsDir": aiAgentsDir(), "agents": aiAgentNames(),
		"extensionsDir": aiPanelHome(), "skills": aiSkillNames(), "mcpServers": aiMCPServerNames(),
	}
	if state["shell"] == "" {
		state["shell"] = "auto"
	}
	if since, ok := execOnline.Load(panelID); ok {
		state["connected"] = true
		state["since"] = since
	}
	return state
}

// aiStateSoon pushes the window's state again shortly after a change that
// happens off the interface thread (a terminal ending).
func (a *App) aiStateSoon(w *Window) {
	go func() {
		time.Sleep(700 * time.Millisecond)
		ui(func() { w.pushState() })
	}()
}
