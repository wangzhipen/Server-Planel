package security

import (
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"regexp"
	"strconv"
	"strings"
)

// Lynis runs a full system audit and writes a machine-readable report; the
// panel reads warnings, suggestions and the hardening index from it.
const lynisJobBody = hostlimit.Prefix + `command -v lynis >/dev/null 2>&1 || { echo "__MISSING__ lynis"; exit 3; }
R="$D/$J.lynis.dat"
$SPL lynis audit system --quick --no-colors --quiet --report-file "$R" --logfile "$D/$J.lynis.log" >/dev/null 2>&1
echo __REPORT__
grep -E '^(warning\[\]|suggestion\[\]|hardening_index|lynis_version|tests_executed|os_name|os_version)=' "$R" 2>/dev/null
rm -f "$D/$J.lynis.log"
`

// LynisItem is one warning or suggestion from the report.
type LynisItem struct {
	Test     string `json:"test"`
	Text     string `json:"text"`
	Details  string `json:"details,omitempty"`
	Solution string `json:"solution,omitempty"`
}

// LynisReport is what the panel keeps from one audit.
type LynisReport struct {
	HardeningIndex int         `json:"hardeningIndex"`
	Version        string      `json:"version"`
	OS             string      `json:"os"`
	Tests          int         `json:"tests"`
	Warnings       []LynisItem `json:"warnings"`
	Suggestions    []LynisItem `json:"suggestions"`
}

func cleanLynisField(value string) string {
	value = strings.TrimSpace(value)
	if value == "-" {
		return ""
	}
	return clip(value, 600)
}

func parseLynisItem(value string) (LynisItem, bool) {
	fields := strings.Split(value, "|")
	if len(fields) < 2 || strings.TrimSpace(fields[0]) == "" {
		return LynisItem{}, false
	}
	item := LynisItem{Test: clip(fields[0], 40), Text: cleanLynisField(fields[1])}
	if len(fields) > 2 {
		item.Details = cleanLynisField(fields[2])
	}
	if len(fields) > 3 {
		item.Solution = cleanLynisField(fields[3])
	}
	return item, true
}

var containerInterface = regexp.MustCompile(`^(veth|docker|br-|cni|flannel|cali|vxlan|virbr|tun|tap|kube)`)

// containerPromiscuous reports NETW-3015 warnings raised only by container
// and VM bridge interfaces, which run in promiscuous mode by design. A real
// network card in promiscuous mode (possible sniffing) is still reported.
func containerPromiscuous(item LynisItem) bool {
	if item.Test != "NETW-3015" {
		return false
	}
	names := strings.FieldsFunc(item.Details, func(r rune) bool { return r == ',' || r == ' ' })
	for _, name := range names {
		if !containerInterface.MatchString(name) {
			return false
		}
	}
	return len(names) > 0
}

func parseLynisReport(output string) (LynisReport, bool) {
	report := LynisReport{Warnings: []LynisItem{}, Suggestions: []LynisItem{}}
	index := strings.Index(output, "__REPORT__")
	if index < 0 {
		return report, false
	}
	var osName, osVersion string
	for _, line := range strings.Split(output[index:], "\n") {
		key, value, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !ok {
			continue
		}
		switch key {
		case "warning[]":
			if item, ok := parseLynisItem(value); ok && len(report.Warnings) < 200 && !containerPromiscuous(item) {
				report.Warnings = append(report.Warnings, item)
			}
		case "suggestion[]":
			if item, ok := parseLynisItem(value); ok && len(report.Suggestions) < 300 {
				report.Suggestions = append(report.Suggestions, item)
			}
		case "hardening_index":
			report.HardeningIndex, _ = strconv.Atoi(strings.TrimSpace(value))
		case "lynis_version":
			report.Version = clip(value, 40)
		case "tests_executed":
			report.Tests = len(strings.Split(strings.Trim(value, "|"), "|"))
		case "os_name":
			osName = clip(value, 60)
		case "os_version":
			osVersion = clip(value, 40)
		}
	}
	report.OS = strings.TrimSpace(osName + " " + osVersion)
	return report, true
}

// lynisEvents turns report warnings into events (suggestions stay in the
// report). Each warning is keyed by host and Lynis test id.
func lynisEvents(hostID string, report LynisReport) []Event {
	events := make([]Event, 0, len(report.Warnings))
	for _, item := range report.Warnings {
		detail := item.Text
		if item.Details != "" {
			detail += "（" + item.Details + "）"
		}
		if item.Solution != "" {
			detail += "\n建议：" + item.Solution
		}
		events = append(events, Event{
			Category: CategoryBaseline, Rule: "lynis." + item.Test, Severity: Medium, HostID: hostID,
			Fingerprint: "lynis|" + hostID + "|" + item.Test,
			Title:       "加固检查警告：" + item.Text,
			Detail:      detail,
			Evidence:    map[string]string{"tool": "Lynis", "method": MethodConfig, "test": item.Test, "reference": "https://cisofy.com/lynis/controls/" + item.Test + "/"},
		})
	}
	return events
}
