package aiops

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Real-time Environment World Model (Stage 3): maintains a compact, typed
// dependency graph (hosts, sites, databases, K8s clusters, backup policies)
// so the AI Agent can immediately compute blast radius before any change
// without repeatedly re-probing the fleet.

type WorldNode struct {
	ID     string            `json:"id"`
	Kind   string            `json:"kind"` // host | site | database | k8s_cluster | backup_policy
	Name   string            `json:"name"`
	Status string            `json:"status,omitempty"`
	Meta   map[string]string `json:"meta,omitempty"`
}

type WorldEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"` // runs_on | serves | depends_on | protected_by
}

type WorldGraph struct {
	GeneratedAt time.Time   `json:"generatedAt"`
	Nodes       []WorldNode `json:"nodes"`
	Edges       []WorldEdge `json:"edges"`
}

type ImpactReport struct {
	FocusID           string      `json:"focusId"`
	ImpactedNodes     []WorldNode `json:"impactedNodes"`
	HasBackupCoverage bool        `json:"hasBackupCoverage"`
	RiskNoteZh        string      `json:"riskNoteZh"`
	RiskNoteEn        string      `json:"riskNoteEn"`
}

// ComputeImpact performs a bounded BFS over the WorldGraph to find every
// upstream/downstream asset affected by modifying focusID.
func ComputeImpact(graph WorldGraph, focusID string) ImpactReport {
	byID := make(map[string]WorldNode, len(graph.Nodes))
	for _, n := range graph.Nodes {
		byID[n.ID] = n
	}
	adj := make(map[string][]string, len(graph.Nodes))
	hasBackup := false
	for _, e := range graph.Edges {
		adj[e.From] = append(adj[e.From], e.To)
		adj[e.To] = append(adj[e.To], e.From)
		if (e.From == focusID || e.To == focusID) && e.Relation == "protected_by" {
			hasBackup = true
		}
	}

	visited := map[string]bool{focusID: true}
	queue := []string{focusID}
	impacted := []WorldNode{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if visited[nxt] {
				continue
			}
			visited[nxt] = true
			if node, ok := byID[nxt]; ok {
				if node.Kind == "backup_policy" {
					hasBackup = true
				}
				impacted = append(impacted, node)
			}
			queue = append(queue, nxt)
		}
	}
	sort.Slice(impacted, func(i, j int) bool {
		if impacted[i].Kind != impacted[j].Kind {
			return impacted[i].Kind < impacted[j].Kind
		}
		return impacted[i].Name < impacted[j].Name
	})

	noteZh := fmt.Sprintf("改动 %s 可能影响 %d 个关联资产。", focusID, len(impacted))
	noteEn := fmt.Sprintf("Changing %s may impact %d connected asset(s).", focusID, len(impacted))
	if !hasBackup {
		noteZh += " 警告：未检测到关联备份策略，变更前建议先做快照或备份。"
		noteEn += " Warning: no linked backup policy detected; snapshot/backup recommended before modifying."
	}
	return ImpactReport{
		FocusID:           focusID,
		ImpactedNodes:     impacted,
		HasBackupCoverage: hasBackup,
		RiskNoteZh:        noteZh,
		RiskNoteEn:        noteEn,
	}
}

// RenderWorldPromptContext formats a compact, token-efficient summary of the
// WorldGraph suitable for direct system/context prompt injection.
func RenderWorldPromptContext(graph WorldGraph, maxChars int) string {
	if maxChars <= 0 {
		maxChars = 1600
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Environment World Model (%d nodes, %d edges):\n", len(graph.Nodes), len(graph.Edges))
	for _, n := range graph.Nodes {
		line := fmt.Sprintf("- [%s] %s (%s) status=%s\n", n.Kind, n.Name, n.ID, n.Status)
		if b.Len()+len(line) > maxChars {
			b.WriteString("...(truncated)\n")
			break
		}
		b.WriteString(line)
	}
	return b.String()
}
