package operations

import (
	"encoding/json"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

var processPIDPattern = regexp.MustCompile(`pid=([0-9]+)`)

// ParseProcessOutput parses the stable, whitespace-delimited ps shape emitted
// by the operation adapter. It is tolerant of a legacy header and legacy
// five-column output during rolling upgrades.
func ParseProcessOutput(raw string) []protocol.ProcessEntry {
	if entries := parseProcessJSON(raw); len(entries) > 0 {
		return entries
	}
	entries := make([]protocol.ProcessEntry, 0)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 5 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		cpu, cpuErr := strconv.ParseFloat(fields[3], 64)
		memory, memoryErr := strconv.ParseFloat(fields[4], 64)
		if cpuErr != nil || memoryErr != nil {
			continue
		}
		entry := protocol.ProcessEntry{PID: pid, User: fields[1], Name: fields[2], Command: fields[2], CPUPercent: cpu, MemoryPercent: memory}
		if len(fields) >= 11 {
			if elapsed, elapsedErr := strconv.ParseInt(fields[5], 10, 64); elapsedErr == nil {
				entry.ElapsedSeconds = elapsed
			}
			// ps lstart is five tokens: weekday month day time year.
			entry.StartTime = strings.Join(fields[6:11], " ")
			// args (the full command line) follows; kernel threads show as
			// "[kworker/0:1]".
			if len(fields) > 11 {
				entry.Command = strings.Join(fields[11:], " ")
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

func parseProcessJSON(raw string) []protocol.ProcessEntry {
	rows := jsonRows(raw)
	if len(rows) == 0 {
		return nil
	}
	entries := make([]protocol.ProcessEntry, 0, len(rows))
	for _, row := range rows {
		var fields map[string]any
		if json.Unmarshal(row, &fields) != nil {
			continue
		}
		pid := jsonInt(fields, "pid", "PID", "id", "Id")
		if pid < 1 {
			continue
		}
		name := jsonString(fields, "name", "Name", "processName", "ProcessName", "command", "Command")
		entries = append(entries, protocol.ProcessEntry{
			PID:            pid,
			User:           jsonString(fields, "user", "User"),
			Name:           name,
			Command:        jsonStringDefault(fields, name, "command", "Command"),
			CPUPercent:     jsonFloat(fields, "cpuPercent", "CPUPercent", "cpu", "CPU"),
			MemoryPercent:  jsonFloat(fields, "memoryPercent", "MemoryPercent", "memory", "Memory"),
			StartTime:      jsonString(fields, "startTime", "StartTime"),
			ElapsedSeconds: int64(jsonInt(fields, "elapsedSeconds", "ElapsedSeconds")),
		})
	}
	return entries
}

// ParsePortOutput parses ss -H output at the adapter boundary. The raw
// output remains available for diagnostics, but consumers should use this
// normalized result.
func ParsePortOutput(raw string) []protocol.PortEntry {
	if entries := parsePortJSON(raw); len(entries) > 0 {
		return entries
	}
	entries := make([]protocol.PortEntry, 0)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 5 || fields[0] == "Netid" {
			continue
		}
		entry := protocol.PortEntry{Protocol: strings.ToUpper(fields[0]), State: fields[1]}
		entry.LocalAddress, entry.LocalPort = splitEndpoint(fields[4])
		if len(fields) > 5 {
			entry.RemoteAddress, entry.RemotePort = splitEndpoint(fields[5])
		}
		if len(fields) > 6 {
			entry.Process, entry.PID = parseSSProcess(strings.Join(fields[6:], " "))
		}
		entries = append(entries, entry)
	}
	return entries
}

func parsePortJSON(raw string) []protocol.PortEntry {
	rows := jsonRows(raw)
	if len(rows) == 0 {
		return nil
	}
	entries := make([]protocol.PortEntry, 0, len(rows))
	for _, row := range rows {
		var fields map[string]any
		if json.Unmarshal(row, &fields) != nil {
			continue
		}
		localPort := jsonInt(fields, "localPort", "LocalPort")
		localAddress := jsonString(fields, "localAddress", "LocalAddress")
		if localPort < 1 && localAddress == "" {
			continue
		}
		protocolName := jsonStringDefault(fields, "TCP", "protocol", "Protocol")
		entries = append(entries, protocol.PortEntry{
			Protocol:      strings.ToUpper(protocolName),
			LocalAddress:  localAddress,
			LocalPort:     localPort,
			State:         jsonString(fields, "state", "State"),
			PID:           jsonInt(fields, "pid", "PID", "owningProcess", "OwningProcess"),
			Process:       jsonString(fields, "process", "Process", "processName", "ProcessName"),
			User:          jsonString(fields, "user", "User"),
			RemoteAddress: jsonString(fields, "remoteAddress", "RemoteAddress"),
			RemotePort:    jsonInt(fields, "remotePort", "RemotePort"),
		})
	}
	return entries
}

func jsonRows(raw string) []json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || (trimmed[0] != '[' && trimmed[0] != '{') {
		return nil
	}
	if trimmed[0] == '[' {
		var rows []json.RawMessage
		if json.Unmarshal([]byte(trimmed), &rows) == nil {
			return rows
		}
		return nil
	}
	return []json.RawMessage{json.RawMessage(trimmed)}
}

func jsonValue(fields map[string]any, names ...string) any {
	for _, name := range names {
		if value, ok := fields[name]; ok {
			return value
		}
	}
	return nil
}

func jsonString(fields map[string]any, names ...string) string {
	return jsonStringDefault(fields, "", names...)
}

func jsonStringDefault(fields map[string]any, fallback string, names ...string) string {
	value := jsonValue(fields, names...)
	if text, ok := value.(string); ok {
		return text
	}
	if value != nil {
		return strings.TrimSpace(toJSONNumberString(value))
	}
	return fallback
}

func jsonInt(fields map[string]any, names ...string) int {
	value := jsonValue(fields, names...)
	switch value := value.(type) {
	case float64:
		return int(value)
	case json.Number:
		parsed, _ := strconv.Atoi(value.String())
		return parsed
	case string:
		parsed, _ := strconv.Atoi(strings.TrimSpace(value))
		return parsed
	default:
		return 0
	}
}

func jsonFloat(fields map[string]any, names ...string) float64 {
	value := jsonValue(fields, names...)
	switch value := value.(type) {
	case float64:
		return value
	case json.Number:
		parsed, _ := strconv.ParseFloat(value.String(), 64)
		return parsed
	case string:
		parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return parsed
	default:
		return 0
	}
}

func toJSONNumberString(value any) string {
	switch value := value.(type) {
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case json.Number:
		return value.String()
	default:
		return ""
	}
}

// WindowsProcessCommand and WindowsPortCommand return bounded PowerShell
// commands that emit the same normalized JSON shape as the Unix adapter.
func WindowsProcessCommand() string {
	return "$os=Get-CimInstance Win32_OperatingSystem;$perf=@{};Get-CimInstance Win32_PerfFormattedData_PerfProc_Process -ErrorAction SilentlyContinue | ForEach-Object {$perf[[int]$_.IDProcess]=[double]$_.PercentProcessorTime};Get-Process | Sort-Object CPU -Descending | Select-Object -First 50 Id,ProcessName,WorkingSet64,StartTime | ForEach-Object {$started=$null;try{$started=$_.StartTime}catch{};$startText='';$elapsed=0;if($started){$startText=$started.ToString('o');$elapsed=[int64]((Get-Date)-$started).TotalSeconds};$cpu=0;if($perf.ContainsKey([int]$_.Id)){$cpu=$perf[[int]$_.Id]};$mem=0;if($os.TotalVisibleMemorySize -gt 0){$mem=([double]$_.WorkingSet64/($os.TotalVisibleMemorySize*1024))*100};[pscustomobject]@{pid=[int]$_.Id;user='';name=$_.ProcessName;command=$_.ProcessName;cpuPercent=$cpu;memoryPercent=$mem;startTime=$startText;elapsedSeconds=$elapsed}} | ConvertTo-Json -Depth 3 -Compress"
}

func WindowsPortCommand() string {
	return "Get-NetTCPConnection -ErrorAction SilentlyContinue | Select-Object LocalAddress,LocalPort,RemoteAddress,RemotePort,State,OwningProcess | ForEach-Object {[pscustomobject]@{protocol='TCP';localAddress=$_.LocalAddress;localPort=[int]$_.LocalPort;remoteAddress=$_.RemoteAddress;remotePort=[int]$_.RemotePort;state=$_.State;pid=[int]$_.OwningProcess}} | ConvertTo-Json -Depth 3 -Compress"
}

func splitEndpoint(value string) (string, int) {
	value = strings.TrimSpace(value)
	if value == "" || value == "*:*" {
		return "", 0
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		return host, portNumber(port)
	}
	index := strings.LastIndex(value, ":")
	if index < 0 {
		return value, 0
	}
	return strings.Trim(value[:index], "[]"), portNumber(value[index+1:])
}

func portNumber(value string) int {
	port, _ := strconv.Atoi(strings.TrimSpace(value))
	return port
}

func parseSSProcess(value string) (string, int) {
	match := processPIDPattern.FindStringSubmatch(value)
	pid := 0
	if len(match) == 2 {
		pid, _ = strconv.Atoi(match[1])
	}
	name := ""
	if start := strings.Index(value, `(("`); start >= 0 {
		remaining := value[start+3:]
		if end := strings.Index(remaining, `"`); end >= 0 {
			name = remaining[:end]
		}
	}
	return name, pid
}

func structuredOperation(area, action, output string) (processes []protocol.ProcessEntry, ports []protocol.PortEntry) {
	switch strings.ToLower(strings.TrimSpace(area)) {
	case "processes":
		if strings.EqualFold(action, "list") {
			processes = ParseProcessOutput(output)
		}
	case "ports":
		if strings.EqualFold(action, "list") || strings.EqualFold(action, "connections") {
			ports = ParsePortOutput(output)
		}
	case "network":
		if strings.EqualFold(action, "ports") || strings.EqualFold(action, "connections") {
			ports = ParsePortOutput(output)
		}
	}
	return processes, ports
}

// StructuredOperation parses process or port tables only for operations that
// list them, so unrelated output (a crontab, a log) is never misread as ports.
func StructuredOperation(area, action, output string) ([]protocol.ProcessEntry, []protocol.PortEntry) {
	return structuredOperation(area, action, output)
}
