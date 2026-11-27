package probe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Host-node probes run through the host's own channel (Agent or SSH). An
// Agent that knows "probe-run" probes natively with the panel's own code;
// older Agents and SSH hosts fall back to a shell script with the tools hosts
// usually have: curl, ping, bash /dev/tcp or nc, dig or getent, openssl,
// tracepath or traceroute. A missing tool is reported with __SKIP__: the node
// could not probe, which says nothing about the target.

const AgentBinary = "/usr/local/libexec/server-panel-v8/server-panel-agent"

var shellQuote = shellquote.Quote

func hostScript(spec Spec) string {
	encoded, _ := json.Marshal(spec)
	native := `A=` + AgentBinary + `
if [ -x "$A" ] && OUT=$("$A" probe-run ` + shellQuote(base64.StdEncoding.EncodeToString(encoded)) + ` 2>/dev/null) && [ "${OUT#\{}" != "$OUT" ]; then printf '__AGENTJSON__ %s\n' "$OUT"; exit 0; fi
`
	return native + legacyScript(spec)
}

// WindowsProbeScript runs the spec with the Windows Agent's own probe-run
// and prints its JSON the way the shell script does.
func WindowsProbeScript(spec Spec) string {
	encoded, _ := json.Marshal(spec)
	return "$a = Join-Path $env:ProgramFiles 'ServerPanel\\Agent\\server-panel-agent.exe'; $o = (& $a probe-run '" + base64.StdEncoding.EncodeToString(encoded) + "' 2>$null) -join ''; " +
		"if ($o.StartsWith('{')) { '__AGENTJSON__ ' + $o } else { '__SKIP__ the Agent could not run the probe' }"
}

func legacyScript(spec Spec) string {
	t := strconv.Itoa(spec.Timeout)
	target := shellQuote(spec.Target)
	switch spec.Kind {
	case KindHTTP:
		// The same request the panel node sends: method, headers, body and
		// redirect handling all come from the spec.
		options, prepare := "", ""
		switch spec.Method {
		case "HEAD":
			options += " -I"
		case "POST", "PUT", "PATCH", "DELETE":
			if spec.Body != "" {
				prepare = `printf '%s' ` + shellQuote(base64.StdEncoding.EncodeToString([]byte(spec.Body))) + ` | base64 -d > "$B.body"
`
				options += ` -X ` + spec.Method + ` --data-binary @"$B.body"`
			} else {
				options += ` -X ` + spec.Method
			}
		case "OPTIONS":
			options += " -X OPTIONS"
		}
		if spec.InsecureSkipVerify {
			options += " -k"
		}
		if spec.ResolveIP != "" {
			if parsed, perr := url.Parse(spec.Target); perr == nil && parsed.Hostname() != "" {
				port := parsed.Port()
				if port == "" {
					if parsed.Scheme == "https" {
						port = "443"
					} else {
						port = "80"
					}
				}
				options += " --resolve " + shellQuote(parsed.Hostname()+":"+port+":"+spec.ResolveIP)
			}
		}
		if !spec.NoRedirect {
			options += " -L --max-redirs 5"
		}
		contentType := false
		for _, line := range spec.Headers {
			options += " -H " + shellQuote(line)
			name, _, _ := strings.Cut(line, ":")
			contentType = contentType || strings.EqualFold(strings.TrimSpace(name), "Content-Type")
		}
		if (spec.Method == "POST" || spec.Method == "PUT" || spec.Method == "PATCH") && spec.Body != "" && !contentType {
			options += " -H 'Content-Type: application/json'"
		}
		keyword := ""
		if spec.Keyword != "" {
			keyword = `KW=$(printf '%s' ` + shellQuote(base64.StdEncoding.EncodeToString([]byte(spec.Keyword))) + ` | base64 -d); if grep -qF -- "$KW" "$B"; then echo "__KW__ 1"; else echo "__KW__ 0"; fi`
		}
		// Assertions read the answer itself: the first 64 KB of the body
		// and the headers come back base64 encoded.
		answer := ""
		if len(spec.Assertions) > 0 {
			options += ` -D "$B.h"`
			answer = `
echo "__BODY__ $(head -c 65536 "$B" | base64 | tr -d '
')"
echo "__HDR__ $(head -c 16384 "$B.h" 2>/dev/null | base64 | tr -d '
')"`
		}
		return `command -v curl >/dev/null 2>&1 || { echo "__SKIP__ 该主机没有安装 curl"; exit 0; }
B=$(mktemp)
` + prepare + `curl -sS --compressed -A 'ServerPanel-Probe/1.0'` + options + ` -m ` + t + ` -o "$B" -w '__HTTP__ %{http_code} %{time_namelookup} %{time_connect} %{time_appconnect} %{time_starttransfer} %{time_total} %{size_download} %{num_redirects} %{remote_ip}\n' ` + target + ` 2>"$B.err" || echo "__ERR__ $(head -c 200 "$B.err" | tr '\n' ' ')"
` + keyword + answer + `
rm -f "$B" "$B.err" "$B.body" "$B.h"`
	case KindPing:
		return `command -v ping >/dev/null 2>&1 || { echo "__SKIP__ 该主机没有 ping"; exit 0; }
I=""; [ "$(id -u)" = 0 ] && I="-i 0.2"
echo "__PING__"; ping -n $I -c ` + strconv.Itoa(spec.Count) + ` -W 2 ` + target + ` 2>&1 | tail -n 4`
	case KindTCP:
		port := strconv.Itoa(spec.Port)
		return `s=$(date +%s%N)
if command -v bash >/dev/null 2>&1 && command -v timeout >/dev/null 2>&1; then
  timeout ` + t + ` bash -c 'cat </dev/null >/dev/tcp/'` + target + `'/` + port + `' 2>/dev/null; rc=$?
elif command -v nc >/dev/null 2>&1; then nc -z -w ` + t + ` ` + target + ` ` + port + ` >/dev/null 2>&1; rc=$?
else echo "__SKIP__ 该主机没有 bash/timeout 或 nc"; exit 0; fi
e=$(date +%s%N)
echo "__TCP__ $rc $(( (e - s) / 1000 ))"`
	case KindDNS:
		server := ""
		if spec.DNSServer != "" {
			server = " @" + spec.DNSServer
		}
		fallback := `echo "__SKIP__ 该主机没有 dig（bind-utils / dnsutils），升级 Agent 后无需 dig"`
		if spec.RecordType == "A" || spec.RecordType == "AAAA" {
			family := map[string]string{"A": "ahostsv4", "AAAA": "ahostsv6"}[spec.RecordType]
			fallback = `s=$(date +%s%N); out=$(getent ` + family + ` ` + target + ` | awk '{print $1}' | sort -u); e=$(date +%s%N); echo "__DNS__ $(( (e - s) / 1000 )) getent"; printf '%s\n' "$out" | sed '/^$/d; s/^/__ANS__ /'`
		}
		return `if command -v dig >/dev/null 2>&1; then
  s=$(date +%s%N); out=$(dig +short +time=` + t + ` +tries=1` + server + ` ` + target + ` ` + spec.RecordType + ` 2>&1); rc=$?; e=$(date +%s%N)
  echo "__DNS__ $(( (e - s) / 1000 )) dig $rc"; printf '%s\n' "$out" | sed '/^$/d; /^;;/d; s/^/__ANS__ /'
else ` + fallback + `; fi`
	case KindSSL:
		return `command -v openssl >/dev/null 2>&1 || { echo "__SKIP__ 该主机没有 openssl"; exit 0; }
s=$(date +%s%N)
out=$(echo | timeout ` + t + ` openssl s_client -connect ` + shellQuote(spec.Target+":"+strconv.Itoa(spec.Port)) + ` -servername ` + target + ` 2>/dev/null)
e=$(date +%s%N)
echo "__SSL__ $(( (e - s) / 1000 ))"
printf '%s\n' "$out" | openssl x509 -noout -subject -issuer -startdate -enddate 2>/dev/null | sed 's/^/__X__ /'
printf '%s\n' "$out" | grep -m 1 'Verify return code' | sed 's/^ */__V__ /'
printf '%s\n' "$out" | grep -m 1 -E '^ *Protocol *:' | sed 's/^ */__P__ /'`
	case KindTrace:
		return `if command -v tracepath >/dev/null 2>&1; then timeout 70 tracepath -n -m 20 ` + target + ` 2>&1
elif command -v traceroute >/dev/null 2>&1; then timeout 70 traceroute -n -q 1 -w 2 -m 20 ` + target + ` 2>&1
else echo "__SKIP__ 该主机没有 tracepath / traceroute"; fi`
	}
	return `echo "__SKIP__ 该主机的 Agent 版本不支持这种检测，请先升级 Agent"`
}

var (
	pingSummary = regexp.MustCompile(`(\d+) packets transmitted, (\d+) (?:packets )?received`)
	pingRTT     = regexp.MustCompile(`= ([\d.]+)/([\d.]+)/([\d.]+)`)
)

func seconds(value string) float64 {
	number, _ := strconv.ParseFloat(value, 64)
	return math.Round(number*100000) / 100
}

// parseHost turns a host script's output into a Result.
func parseHost(spec Spec, output string, result *Result) {
	output = strings.ReplaceAll(output, "\r", "")
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		if payload, ok := strings.CutPrefix(line, "__AGENTJSON__ "); ok {
			var native Result
			if err := json.Unmarshal([]byte(payload), &native); err != nil {
				result.Error, result.Skipped = "Agent 返回了无法识别的结果", true
				return
			}
			native.Node, native.NodeName, native.At, native.CheckID = result.Node, result.NodeName, result.At, result.CheckID
			*result = native
			return
		}
		if message, ok := strings.CutPrefix(line, "__SKIP__"); ok {
			result.Error, result.Skipped = strings.TrimSpace(message), true
			return
		}
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "__ERR__") && spec.Kind != KindHTTP {
			result.Error = strings.TrimSpace(strings.TrimPrefix(line, "__ERR__"))
			return
		}
	}
	switch spec.Kind {
	case KindHTTP:
		var body []byte
		got := &answer{}
		for _, line := range lines {
			switch {
			case strings.HasPrefix(line, "__HTTP__ "):
				f := strings.Fields(strings.TrimPrefix(line, "__HTTP__ "))
				if len(f) < 8 {
					continue
				}
				result.Code, _ = strconv.Atoi(f[0])
				result.Latency = seconds(f[5])
				detail := map[string]any{"dnsMs": seconds(f[1]), "connectMs": seconds(f[2]) - seconds(f[1]), "ttfbMs": seconds(f[4]), "totalMs": seconds(f[5]), "redirects": f[7]}
				if appconnect := seconds(f[3]); appconnect > 0 {
					detail["tlsMs"] = math.Round((appconnect-seconds(f[2]))*100) / 100
				}
				size, _ := strconv.ParseFloat(f[6], 64)
				detail["bytes"] = int(size)
				if total := seconds(f[5]); total > 0 && size > 0 {
					detail["speedKBs"] = math.Round(size / 1024 / (total / 1000))
				}
				if len(f) > 8 {
					detail["remote"] = f[8]
				}
				result.Detail = detail
			case strings.HasPrefix(line, "__KW__ "):
				// Hand the keyword verdict to judgeHTTP through a stand-in body.
				if strings.TrimSpace(strings.TrimPrefix(line, "__KW__ ")) == "1" {
					body = []byte(spec.Keyword)
				}
			case strings.HasPrefix(line, "__BODY__"):
				got.body, _ = base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(line, "__BODY__")))
			case strings.HasPrefix(line, "__HDR__"):
				raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(line, "__HDR__")))
				got.header = parseHeaderDump(string(raw))
			case strings.HasPrefix(line, "__ERR__") && result.Code == 0:
				result.Error = "请求失败：" + strings.TrimSpace(strings.TrimPrefix(line, "__ERR__"))
			}
		}
		if result.Code == 0 {
			if result.Error == "" {
				result.Error = "没有响应"
			}
			return
		}
		result.Error = ""
		if got.body == nil {
			got.body = body
		} else if len(body) > 0 && !bytes.Contains(got.body, body) {
			// The keyword was found past the first 64 KB.
			got.body = append(got.body, body...)
		}
		if total, ok := result.Detail["totalMs"].(float64); ok {
			got.totalMs = total
		}
		judgeHTTP(spec, result, got)
	case KindPing:
		sent, received := spec.Count, 0
		if match := pingSummary.FindStringSubmatch(output); match != nil {
			sent, _ = strconv.Atoi(match[1])
			received, _ = strconv.Atoi(match[2])
		}
		if sent == 0 {
			sent = spec.Count
		}
		spec.Count = sent
		minimum, average, maximum := 0.0, 0.0, 0.0
		if match := pingRTT.FindStringSubmatch(output); match != nil && received > 0 {
			minimum, _ = strconv.ParseFloat(match[1], 64)
			average, _ = strconv.ParseFloat(match[2], 64)
			maximum, _ = strconv.ParseFloat(match[3], 64)
		}
		judgePing(spec, result, received, minimum, average, maximum, spec.Target)
		if received == 0 && !strings.Contains(output, "transmitted") {
			if detail := clip(strings.TrimSpace(strings.TrimPrefix(output, "__PING__")), 200); detail != "" {
				result.Error = detail
			}
		}
	case KindTCP:
		for _, line := range lines {
			if f := strings.Fields(strings.TrimPrefix(line, "__TCP__ ")); strings.HasPrefix(line, "__TCP__ ") && len(f) == 2 {
				micro, _ := strconv.ParseFloat(f[1], 64)
				result.Latency = math.Round(micro/10) / 100
				if f[0] == "0" {
					result.OK = true
				} else if f[0] == "124" {
					result.Error = "连接超时"
				} else {
					result.Error = "连接失败（端口未监听或被拒绝）"
				}
			}
		}
		if !result.OK && result.Error == "" {
			result.Error = "没有结果"
		}
	case KindDNS:
		answers := []string{}
		failed := false
		for _, line := range lines {
			switch {
			case strings.HasPrefix(line, "__DNS__ "):
				f := strings.Fields(strings.TrimPrefix(line, "__DNS__ "))
				micro, _ := strconv.ParseFloat(f[0], 64)
				result.Latency = math.Round(micro/10) / 100
				failed = len(f) > 2 && f[2] != "0"
			case strings.HasPrefix(line, "__ANS__ "):
				answer := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "__ANS__ ")), ".")
				answer = strings.Trim(answer, `"`)
				// dig +short follows CNAMEs for A/AAAA; keep the addresses only.
				if (spec.RecordType == "A" || spec.RecordType == "AAAA") && !regexp.MustCompile(`^[0-9a-fA-F:.]+$`).MatchString(answer) {
					continue
				}
				answers = append(answers, answer)
			}
		}
		if failed && len(answers) == 0 {
			result.Error = "解析超时或服务器无响应"
			return
		}
		judgeDNS(spec, result, answers)
	case KindSSL:
		detail := map[string]any{}
		verify := ""
		for _, line := range lines {
			switch {
			case strings.HasPrefix(line, "__SSL__ "):
				micro, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "__SSL__ ")), 64)
				result.Latency = math.Round(micro/10) / 100
			case strings.HasPrefix(line, "__X__ "):
				key, value, _ := strings.Cut(strings.TrimPrefix(line, "__X__ "), "=")
				detail[strings.TrimSpace(key)] = strings.TrimSpace(value)
			case strings.HasPrefix(line, "__V__ "):
				verify = strings.TrimSpace(strings.TrimPrefix(line, "__V__ "))
			case strings.HasPrefix(line, "__P__ "):
				_, value, _ := strings.Cut(line, ":")
				detail["tls"] = strings.TrimSpace(value)
			}
		}
		notAfter, err := time.Parse("Jan _2 15:04:05 2006 MST", fmtSpaces(detail["notAfter"]))
		if err != nil {
			result.Error = "没有取得证书（连接失败或不是 TLS 端口）"
			return
		}
		days := int(time.Until(notAfter).Hours() / 24)
		result.CertDays = &days
		result.Detail = map[string]any{"subject": cn(detail["subject"]), "issuer": cn(detail["issuer"]), "notAfter": notAfter.Format(time.RFC3339), "daysLeft": days, "tls": detail["tls"], "verify": verify}
		switch {
		case days < 0:
			result.Error = "证书已过期（" + notAfter.Format("2006-01-02") + "）"
		case verify != "" && !strings.Contains(verify, " 0 (ok)"):
			result.Error = "证书校验失败：" + strings.TrimPrefix(verify, "Verify return code: ")
		default:
			result.OK = true
		}
	case KindTrace:
		hops := parseTraceroute(output)
		if strings.Contains(output, "pmtu") || len(hops) == 0 {
			hops = parseHops(output)
		}
		result.Detail = map[string]any{"hops": hops, "raw": clip(output, 6000)}
		if len(hops) == 0 {
			result.Error = "路由追踪没有结果：" + clip(strings.TrimSpace(output), 200)
			return
		}
		result.OK = true
		result.Latency = float64(len(hops))
	}
}

func fmtSpaces(value any) string {
	text, _ := value.(string)
	return strings.Join(strings.Fields(text), " ")
}

// cn picks CN out of an openssl subject line in either notation.
func cn(value any) string {
	text, _ := value.(string)
	for _, part := range regexp.MustCompile(`[,/]`).Split(text, -1) {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "CN") {
			_, name, _ := strings.Cut(part, "=")
			return strings.TrimSpace(name)
		}
	}
	return text
}

func (s *Service) runHost(ctx context.Context, node Node, spec Spec) Result {
	result := Result{Node: node.ID, NodeName: node.Name, At: s.now()}
	if s.Runner == nil {
		result.Error = "主机节点不可用"
		return result
	}
	timeout := time.Duration(spec.Timeout+15) * time.Second
	if spec.Kind == KindPing {
		timeout += time.Duration(spec.Count) * time.Second
	}
	if spec.Kind == KindTrace {
		timeout = 90 * time.Second
	}
	if spec.Kind == KindPollution {
		timeout = 30 * time.Second
	}
	var output string
	var err error
	handled := false
	if s.SpecRunner != nil {
		output, handled, err = s.SpecRunner(ctx, node.ID, spec, timeout)
	}
	if !handled {
		output, _, err = s.Runner(ctx, node.ID, hostScript(spec), timeout)
	}
	if err != nil {
		result.Error, result.Skipped = "无法在该节点执行："+clip(err.Error(), 160), true
		return result
	}
	parseHost(spec, output, &result)
	return result
}
