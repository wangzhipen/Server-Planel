package aiauto

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Report findings (plan I10): each problem an inspection or a task finds is
// kept as a row of its own, so the report can offer a button to the place in
// the panel and "let the AI handle it" next to each one.

const maxFindings = 20

// findingsRule asks for the findings in the closing json block.
const findingsRule = `json 里再加一个 "findings" 数组，每个需要处理的问题一项：{"title":"问题","severity":"critical|warning|info","hostId":"主机 ID，可省略","evidence":"证据","fix":"怎么处理","link":"面板内路径，可省略"}。link 只能是面板里能打开的路径，例如 /hosts/<主机ID>/monitoring、/hosts/<主机ID>/services、/hosts/<主机ID>/storage、/hosts/<主机ID>/websites、/alerts、/backups、/security；没有问题时 findings 为空数组。`

var (
	findingLink = regexp.MustCompile(`^/[A-Za-z0-9._~\-/]*(?:\?[A-Za-z0-9._~\-=&%]*)?$`)
)

// findingsFrom reads the findings from a run's raw answer and keeps the
// ones that are well formed; a link that is not a plain panel path is
// dropped, and so is a host the run did not report on.
func findingsFrom(content string) []ai.Finding {
	content = strings.TrimSpace(content)
	index := lastFacts(content)
	if index == nil {
		return nil
	}
	match := []string{content[index[0]:index[1]], content[index[2]:index[3]]}
	var raw struct {
		Findings []ai.Finding `json:"findings"`
	}
	if json.Unmarshal([]byte(match[1]), &raw) != nil {
		return nil
	}
	out := []ai.Finding{}
	for _, item := range raw.Findings {
		item.Title = clip(strings.TrimSpace(item.Title), 200)
		if item.Title == "" {
			continue
		}
		switch item.Severity {
		case "critical", "warning", "info":
		default:
			item.Severity = "warning"
		}
		item.HostID = clip(strings.TrimSpace(item.HostID), 80)
		item.Evidence = clip(strings.TrimSpace(item.Evidence), 500)
		item.Fix = clip(strings.TrimSpace(item.Fix), 500)
		item.Link = panelPath(item.Link)
		out = append(out, item)
		if len(out) == maxFindings {
			break
		}
	}
	return out
}

// panelPath keeps a link only when it is a plain path inside the panel.
func panelPath(link string) string {
	link = strings.TrimSpace(link)
	if link == "" || len(link) > 300 || strings.HasPrefix(link, "//") || strings.Contains(link, "..") || !findingLink.MatchString(link) {
		return ""
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return ""
	}
	return link
}
