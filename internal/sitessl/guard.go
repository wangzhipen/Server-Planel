package sitessl

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Two more site settings:
//   - waf.conf: request filters that answer common attacks with 403;
//   - load balancing: an upstream block at the top of the site's own file,
//     with proxy_pass pointed at it. Rewriting the site in the website
//     module rewrites the file, so it falls back to a single backend there.

// WafRules are the filters a site can switch on, in the order they apply.
var WafRules = []string{"sqli", "xss", "traversal", "scanners", "methods"}

var wafBlocks = map[string]string{
	// Query strings with the usual injection shapes.
	"sqli": `if ($query_string ~* "(union(\s|%20|\+|/\*.*\*/)+(all(\s|%20|\+)+)?select|select.+from.+information_schema|(sleep|benchmark|pg_sleep)(\s|%20)*\(|load_file\(|into(\s|%20|\+)+(out|dump)file|'(\s|%20)*or(\s|%20)*'?1'?(\s|%20)*=(\s|%20)*'?1)") { return 403; }`,
	"xss":  `if ($query_string ~* "((<|%3c)(\s|%20)*(script|iframe|object|embed|svg)|javascript(:|%3a)|on(error|load|mouseover)(\s|%20)*(=|%3d))") { return 403; }`,
	// Climbing out of the root, and files that should never be served.
	"traversal": `if ($request_uri ~* "(\.\./|\.\.%2f|%2e%2e/|/etc/passwd|/proc/self/)") { return 403; }
location ~* /\.(git|svn|hg|env|htpasswd|DS_Store)(/|$) { deny all; }
location ~* \.(bak|old|orig|swp|sql|sql\.gz|tar\.gz)$ { deny all; }`,
	"scanners": `if ($http_user_agent ~* "(sqlmap|nikto|nmap|masscan|zgrab|acunetix|nessus|dirbuster|gobuster|wpscan|nuclei|havij|fimap)") { return 403; }`,
	"methods":  `if ($request_method !~ ^(GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS)$) { return 405; }`,
}

func normalizeWaf(rules []string) ([]string, error) {
	chosen := map[string]bool{}
	for _, rule := range rules {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		if _, ok := wafBlocks[rule]; !ok {
			return nil, invalid("未知的防护规则 %s", rule)
		}
		chosen[rule] = true
	}
	out := []string{}
	for _, rule := range WafRules {
		if chosen[rule] {
			out = append(out, rule)
		}
	}
	return out, nil
}

func renderWaf(rules []string) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(markLine(rules))
	for _, rule := range rules {
		b.WriteString("# " + rule + "\n" + wafBlocks[rule] + "\n")
	}
	return b.String()
}

// Upstream spreads a proxy site over several backends.
type Upstream struct {
	// Method: "" (round robin), "least_conn" or "ip_hash" (sticky by client).
	Method  string           `json:"method"`
	Servers []UpstreamServer `json:"servers"`
	// Original is the single backend before balancing, restored when it is
	// switched off.
	Original string `json:"original,omitempty"`
}

type UpstreamServer struct {
	Address string `json:"address"`
	Weight  int    `json:"weight,omitempty"`
	// Backup only takes requests when every other backend is down.
	Backup bool `json:"backup,omitempty"`
}

const (
	maxUpstreams  = 16
	upstreamMark  = "# server-panel-upstream "
	upstreamBegin = "# server-panel-upstream-begin"
	upstreamEnd   = "# server-panel-upstream-end"
)

var upstreamHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)

func normalizeUpstream(value *Upstream) (*Upstream, error) {
	if value == nil || len(value.Servers) == 0 {
		return nil, nil
	}
	method := strings.TrimSpace(value.Method)
	if method != "" && method != "least_conn" && method != "ip_hash" {
		return nil, invalid("负载均衡方式只能是轮询、最少连接或按来源 IP")
	}
	out := &Upstream{Method: method, Servers: []UpstreamServer{}}
	seen := map[string]bool{}
	active := 0
	for _, server := range value.Servers {
		address := strings.TrimSpace(server.Address)
		address = strings.TrimPrefix(strings.TrimPrefix(address, "http://"), "https://")
		address = strings.TrimSuffix(address, "/")
		if address == "" {
			continue
		}
		host, port, err := net.SplitHostPort(address)
		number, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || number < 1 || number > 65535 || !(net.ParseIP(host) != nil || upstreamHost.MatchString(host)) {
			return nil, invalid("后端地址 %s 需写成 主机:端口，例如 10.0.0.2:8080", server.Address)
		}
		if seen[address] {
			continue
		}
		seen[address] = true
		weight := server.Weight
		if weight < 1 || weight > 100 {
			weight = 1
		}
		if server.Backup && method == "ip_hash" {
			return nil, invalid("按来源 IP 分配时不能设置备用后端")
		}
		if !server.Backup {
			active++
		}
		out.Servers = append(out.Servers, UpstreamServer{Address: address, Weight: weight, Backup: server.Backup})
	}
	if len(out.Servers) == 0 {
		return nil, nil
	}
	if len(out.Servers) > maxUpstreams {
		return nil, invalid("后端最多 %d 个", maxUpstreams)
	}
	if active == 0 {
		return nil, invalid("至少要有一个不是备用的后端")
	}
	return out, nil
}

func upstreamName(slug string) string { return "sp_up_" + strings.ReplaceAll(slug, "-", "_") }

// renderUpstream is the block written above the site's server block.
func renderUpstream(slug string, value *Upstream) string {
	data, _ := json.Marshal(value)
	var b strings.Builder
	b.WriteString(upstreamBegin + "\n" + upstreamMark + string(data) + "\n")
	b.WriteString("upstream " + upstreamName(slug) + " {\n")
	if value.Method != "" {
		b.WriteString("    " + value.Method + ";\n")
	}
	for _, server := range value.Servers {
		line := "    server " + server.Address
		if server.Weight > 1 {
			line += " weight=" + strconv.Itoa(server.Weight)
		}
		// A backend that fails three times in 30 seconds rests for 30 seconds.
		line += " max_fails=3 fail_timeout=30s"
		if server.Backup {
			line += " backup"
		}
		b.WriteString(line + ";\n")
	}
	b.WriteString("}\n" + upstreamEnd + "\n")
	return b.String()
}

// The retry rules go with the balancing: a failed or overloaded backend's
// request is tried on the next one.
const balanceInclude = "proxy_next_upstream error timeout http_502 http_503 http_504;\nproxy_next_upstream_tries 3;\nproxy_connect_timeout 5s;\n"

// upstreamScript rewrites the site file: the managed block at the top and
// proxy_pass pointing at it, or back at the original backend. It runs inside
// settingsWriteScript, where $C is the site file and restore() undoes it.
func upstreamScript(slug string, value *Upstream) string {
	strip := fmt.Sprintf(`sed -i '/^%s$/,/^%s$/d' "$C"`, regexp.QuoteMeta(upstreamBegin), regexp.QuoteMeta(upstreamEnd))
	if value == nil {
		// Back to one backend: the remembered one, or the first of the list.
		return fmt.Sprintf(`O=$(sed -n 's/^%[1]s//p' "$C" | head -n 1)
if [ -n "$O" ]; then
  B=$(printf '%%s' "$O" | sed -n 's/.*"original":"\([^"]*\)".*/\1/p'); [ -n "$B" ] || B=http://$(printf '%%s' "$O" | sed -n 's/.*"address":"\([^"]*\)".*/\1/p')
  %[2]s
  sed -i "s#proxy_pass [a-z]*://%[3]s;#proxy_pass $B;#" "$C"
fi
`, upstreamMark, strip, upstreamName(slug))
	}
	return fmt.Sprintf(`P=$(sed -n 's/.*proxy_pass[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$C" | head -n 1)
[ -n "$P" ] || { restore; echo "__FAILED__ only a reverse proxy site can balance backends"; exit 1; }
O=$(sed -n 's/^%[1]s//p' "$C" | head -n 1); B=$(printf '%%s' "$O" | sed -n 's/.*"original":"\([^"]*\)".*/\1/p')
case "$P" in *://%[2]s) ;; *) B=$P ;; esac
S=http; case "$B" in https://*) S=https ;; esac
%[3]s
J=$(printf '%%s' %[4]s | sed "s#\"servers\":#\"original\":\"$B\",\"servers\":#")
{ printf '%%s\n' %[5]s; printf '%%s%%s\n' %[6]s "$J"; printf '%%s' %[7]s; cat "$C"; } > "$T/site.new" && cp "$T/site.new" "$C"
sed -i "s#proxy_pass [^;]*;#proxy_pass $S://%[2]s;#" "$C"
`, upstreamMark, upstreamName(slug), strip, shellQuote(upstreamJSON(value)), shellQuote(upstreamBegin), shellQuote(upstreamMark), shellQuote(upstreamBody(slug, value)))
}

func upstreamJSON(value *Upstream) string {
	copy := *value
	copy.Original = ""
	data, _ := json.Marshal(copy)
	return string(data)
}

// upstreamBody is renderUpstream without its first two lines (the begin
// marker and the JSON, which the script writes with the original backend).
func upstreamBody(slug string, value *Upstream) string {
	lines := strings.SplitN(renderUpstream(slug, value), "\n", 3)
	return lines[2]
}

func parseUpstream(line string) *Upstream {
	data, ok := strings.CutPrefix(line, upstreamMark)
	if !ok {
		return nil
	}
	var value Upstream
	if json.Unmarshal([]byte(data), &value) != nil || len(value.Servers) == 0 {
		return nil
	}
	sort.SliceStable(value.Servers, func(i, j int) bool { return !value.Servers[i].Backup && value.Servers[j].Backup })
	return &value
}

// UpstreamHealth is one backend as the site's host sees it.
type UpstreamHealth struct {
	Address string  `json:"address"`
	Status  int     `json:"status"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error,omitempty"`
}

// CheckUpstreams asks each backend of a balanced site for its front page
// from the site's host, five seconds each.
func (s *Service) CheckUpstreams(ctx context.Context, hostID, domain string) ([]UpstreamHealth, error) {
	settings, err := s.SiteSettings(ctx, hostID, domain)
	if err != nil {
		return nil, err
	}
	if settings.Upstream == nil {
		return []UpstreamHealth{}, nil
	}
	scheme := "http"
	if strings.HasPrefix(settings.Upstream.Original, "https://") {
		scheme = "https"
	}
	var script strings.Builder
	script.WriteString("command -v curl >/dev/null 2>&1 || { echo '__FAILED__ curl not found'; exit 1; }\n")
	for _, server := range settings.Upstream.Servers {
		fmt.Fprintf(&script, "printf 'check %%s %%s\n' %s \"$(curl -k -s -o /dev/null -m 5 -w '%%{http_code} %%{time_total}' %s 2>/dev/null || true)\"\n", shellQuote(server.Address), shellQuote(scheme+"://"+server.Address+"/"))
	}
	output, err := s.run(ctx, hostID, script.String(), 60*time.Second)
	if err != nil {
		return nil, err
	}
	out := []UpstreamHealth{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(strings.TrimPrefix(line, "check "))
		if !strings.HasPrefix(line, "check ") || len(fields) == 0 {
			continue
		}
		item := UpstreamHealth{Address: fields[0]}
		if len(fields) >= 3 {
			item.Status, _ = strconv.Atoi(fields[1])
			item.Seconds, _ = strconv.ParseFloat(fields[2], 64)
		}
		if item.Status == 0 {
			item.Error = "no answer"
		}
		out = append(out, item)
	}
	return out, nil
}
