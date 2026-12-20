package hostsoft

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const windowsUpdatesScript = `$ErrorActionPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$wg = Get-Command winget.exe -ErrorAction SilentlyContinue
if (-not $wg) {
  Write-Output 'PM winget'
  Write-Output 'WARN 未检测到 winget，无法自动检查 Windows 软件包更新'
  Write-Output '__END__'
  exit 0
}
Write-Output 'PM winget'
$out = & $wg.Source upgrade --accept-source-agreements --disable-interactivity 2>&1 | Out-String
Write-Output '__WINGET_TABLE__'
Write-Output $out
Write-Output '__END__'
`

func psQuoteSoft(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func (s *Service) windowsUpdates(ctx context.Context, user hosts.User, hostID string) (Updates, error) {
	output, err := s.run(ctx, user, hostID, windowsUpdatesScript, 3*time.Minute)
	if err != nil {
		return Updates{}, err
	}
	return parseWindowsUpdates(output), nil
}

func parseWindowsUpdates(output string) Updates {
	out := Updates{Manager: "winget", Items: []Update{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if strings.HasPrefix(line, "WARN ") {
			out.Warning = strings.TrimPrefix(line, "WARN ")
		}
	}
	_, rest, found := strings.Cut(output, "__WINGET_TABLE__")
	if !found {
		return out
	}
	lines := strings.Split(strings.ReplaceAll(rest, "\r", ""), "\n")
	sepIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 10 && strings.Trim(trimmed, "-") == "" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 1 {
		return out
	}
	for _, line := range lines[sepIdx+1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "__END__" || strings.Contains(trimmed, "upgrades available") || strings.Contains(trimmed, "升级可用") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 4 {
			continue
		}
		// Winget columns: Name | Id | Version | Available | Source
		// From the right: Source (optional winget/msstore), Available, Version, Id
		end := len(fields)
		last := strings.ToLower(fields[end-1])
		if last == "winget" || last == "msstore" {
			end--
		}
		if end < 4 {
			continue
		}
		available := fields[end-1]
		current := fields[end-2]
		id := fields[end-3]
		if !packageName.MatchString(id) {
			continue
		}
		out.Items = append(out.Items, Update{
			Name:      id,
			Current:   current,
			Candidate: available,
		})
	}
	return out
}

func (s *Service) windowsUpgrade(ctx context.Context, user hosts.User, hostID string, names []string) (string, error) {
	for _, name := range names {
		if !packageName.MatchString(name) {
			return "", invalid("软件包 ID %q 不合法", name)
		}
	}
	var sb strings.Builder
	sb.WriteString("[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)\n")
	sb.WriteString("$wg = Get-Command winget.exe -ErrorAction SilentlyContinue\n")
	sb.WriteString("if (-not $wg) { Write-Output '__FAILED__ 未检测到 winget'; exit 1 }\n")
	if len(names) == 0 {
		sb.WriteString("& $wg.Source upgrade --all --silent --accept-package-agreements --accept-source-agreements --disable-interactivity\n")
	} else {
		for _, name := range names {
			sb.WriteString("& $wg.Source upgrade --id " + psQuoteSoft(name) + " --exact --silent --accept-package-agreements --accept-source-agreements --disable-interactivity\n")
		}
	}
	return s.run(ctx, user, hostID, sb.String(), 8*time.Minute)
}
