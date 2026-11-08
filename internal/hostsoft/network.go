package hostsoft

import (
	"context"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Network depth: how often each firewall rule matched, bandwidth tests with
// a history kept on the host, and one name resolved by several public
// resolvers next to the host's own.

// FirewallHit is one rule with its packet and byte counters.
type FirewallHit struct {
	Source  string `json:"source"` // iptables | ip6tables | nftables
	Chain   string `json:"chain"`
	Target  string `json:"target"`
	Proto   string `json:"proto,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Match   string `json:"match,omitempty"`
	Packets int64  `json:"packets"`
	Bytes   int64  `json:"bytes"`
}

// ChainPolicy is a built-in chain's default action and what fell through to it.
type ChainPolicy struct {
	Source  string `json:"source"`
	Chain   string `json:"chain"`
	Policy  string `json:"policy"`
	Packets int64  `json:"packets"`
	Bytes   int64  `json:"bytes"`
}

const hitsScript = `echo __IPT__; command -v iptables >/dev/null 2>&1 && iptables -w 5 -nvxL 2>/dev/null | head -n 1500
echo __IP6__; command -v ip6tables >/dev/null 2>&1 && ip6tables -w 5 -nvxL 2>/dev/null | head -n 800
echo __NFT__; command -v nft >/dev/null 2>&1 && nft list ruleset 2>/dev/null | grep -n -E 'chain |counter packets' | head -n 1500
echo __END__`

var (
	chainHead   = regexp.MustCompile(`^Chain (\S+) \((?:policy (\S+) (\d+) packets, (\d+) bytes|\d+ references)\)`)
	nftChain    = regexp.MustCompile(`^\d+:\s*chain (\S+)`)
	nftCounter  = regexp.MustCompile(`^\d+:\s*(.*?)\s*counter packets (\d+) bytes (\d+)\s*(.*)$`)
	hitSections = regexp.MustCompile(`(?m)^__(IPT|IP6|NFT|END)__$`)
)

func parseIptables(source, output string) ([]FirewallHit, []ChainPolicy) {
	hits, policies := []FirewallHit{}, []ChainPolicy{}
	chain := ""
	for _, line := range strings.Split(output, "\n") {
		if match := chainHead.FindStringSubmatch(line); match != nil {
			chain = match[1]
			if match[2] != "" {
				packets, _ := strconv.ParseInt(match[3], 10, 64)
				bytes, _ := strconv.ParseInt(match[4], 10, 64)
				policies = append(policies, ChainPolicy{Source: source, Chain: chain, Policy: match[2], Packets: packets, Bytes: bytes})
			}
			continue
		}
		fields := strings.Fields(line)
		if chain == "" || len(fields) < 8 || fields[0] == "pkts" {
			continue
		}
		packets, err1 := strconv.ParseInt(fields[0], 10, 64)
		bytes, err2 := strconv.ParseInt(fields[1], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		// pkts bytes target prot opt in out source destination [match...];
		// newer iptables-nft leave "opt" out for IPv6.
		rest := fields[2:]
		hit := FirewallHit{Source: source, Chain: chain, Packets: packets, Bytes: bytes, Target: rest[0], Proto: rest[1]}
		index := 2
		if len(rest) > index && (rest[index] == "--" || strings.HasPrefix(rest[index], "-") && len(rest[index]) == 2 || rest[index] == "opt") {
			index++
		}
		if len(rest) < index+4 {
			continue
		}
		hit.From, hit.To = rest[index+2], rest[index+3]
		hit.Match = clip(strings.Join(rest[index+4:], " "), 200)
		if rest[index] != "*" {
			hit.Match = strings.TrimSpace("in " + rest[index] + " " + hit.Match)
		}
		if rest[index+1] != "*" {
			hit.Match = strings.TrimSpace("out " + rest[index+1] + " " + hit.Match)
		}
		if hit.Proto == "0" || hit.Proto == "all" {
			hit.Proto = ""
		}
		hits = append(hits, hit)
	}
	return hits, policies
}

func parseNft(output string) []FirewallHit {
	hits := []FirewallHit{}
	chain := ""
	for _, line := range strings.Split(output, "\n") {
		if match := nftChain.FindStringSubmatch(line); match != nil {
			chain = match[1]
			continue
		}
		match := nftCounter.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		packets, _ := strconv.ParseInt(match[2], 10, 64)
		bytes, _ := strconv.ParseInt(match[3], 10, 64)
		target := strings.Fields(match[4])
		hit := FirewallHit{Source: "nftables", Chain: chain, Packets: packets, Bytes: bytes, Match: clip(match[1], 200)}
		if len(target) > 0 {
			hit.Target = target[0]
		}
		hits = append(hits, hit)
	}
	return hits
}

// FirewallHits reads every rule's counters (iptables, ip6tables, and
// nftables rules that keep a counter), busiest first.
func (s *Service) FirewallHits(ctx context.Context, user hosts.User, hostID string) ([]FirewallHit, []ChainPolicy, error) {
	output, err := s.run(ctx, user, hostID, hitsScript, 30*time.Second)
	if err != nil {
		return nil, nil, err
	}
	parts := map[string]string{}
	matches := hitSections.FindAllStringSubmatchIndex(output, -1)
	for index, match := range matches {
		end := len(output)
		if index+1 < len(matches) {
			end = matches[index+1][0]
		}
		parts[output[match[2]:match[3]]] = output[match[1]:end]
	}
	hits, policies := parseIptables("iptables", parts["IPT"])
	hits6, policies6 := parseIptables("ip6tables", parts["IP6"])
	hits = append(append(hits, hits6...), parseNft(parts["NFT"])...)
	policies = append(policies, policies6...)
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Packets > hits[j].Packets })
	return hits, policies, nil
}

// ---- bandwidth tests ----

// SpeedResult is one download test from the host.
type SpeedResult struct {
	At          int64   `json:"at"`
	URL         string  `json:"url"`
	Bytes       int64   `json:"bytes"`
	Seconds     float64 `json:"seconds"`
	BytesPerSec float64 `json:"bytesPerSecond"`
	Status      int     `json:"status"`
	Error       string  `json:"error,omitempty"`
}

var speedURL = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:\d{1,5})?(/[A-Za-z0-9._~!$&()*+,;=:@%/?-]*)?$`)

func (s *Service) validSpeedURL(url string) bool { return speedURL.MatchString(url) && len(url) <= 300 }

// The history lives on the host, next to the panel's other host-side state.
const speedLog = "/var/lib/server-panel/speedtest.log"

func parseSpeedLine(line string) (SpeedResult, bool) {
	fields := strings.Split(strings.TrimSpace(line), "\t")
	if len(fields) < 6 {
		return SpeedResult{}, false
	}
	at, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return SpeedResult{}, false
	}
	result := SpeedResult{At: at, URL: fields[1]}
	result.Bytes, _ = strconv.ParseInt(fields[2], 10, 64)
	result.Seconds, _ = strconv.ParseFloat(fields[3], 64)
	result.BytesPerSec, _ = strconv.ParseFloat(fields[4], 64)
	result.Status, _ = strconv.Atoi(fields[5])
	if len(fields) > 6 {
		result.Error = fields[6]
	}
	if result.Status >= 400 && result.Error == "" {
		result.Error = "HTTP " + fields[5]
	}
	return result, true
}

// SpeedTest downloads up to 100 MB (at most 20 seconds) from url on the
// host, records the result in the host's history and returns it.
func (s *Service) SpeedTest(ctx context.Context, user hosts.User, hostID, url string) (SpeedResult, error) {
	url = strings.TrimSpace(url)
	if !s.validSpeedURL(url) {
		return SpeedResult{}, invalid("测速地址无效，需为 http(s) 网址")
	}
	script := `command -v curl >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 curl"; exit 0; }
U=` + shellQuote(url) + `
R=$(curl -sSL --max-redirs 3 -A 'Mozilla/5.0 (server-panel speedtest)' -o /dev/null -r 0-104857599 --max-time 20 --connect-timeout 8 -w '%{size_download} %{time_total} %{speed_download} %{http_code}' "$U" 2>/tmp/.sp-speed.err); C=$?
E=$(head -c 160 /tmp/.sp-speed.err | tr '\t\n' '  '); rm -f /tmp/.sp-speed.err
set -- $R
[ "$C" = 28 ] && [ "${1:-0}" -gt 0 ] && E=""
L=$(printf '%s\t%s\t%s\t%s\t%s\t%s\t%s' "$(date +%s)" "$U" "${1:-0}" "${2:-0}" "${3:-0}" "${4:-0}" "$E")
mkdir -p /var/lib/server-panel 2>/dev/null && { printf '%s\n' "$L" >> ` + speedLog + `; tail -n 200 ` + speedLog + ` > ` + speedLog + `.t && mv ` + speedLog + `.t ` + speedLog + `; } 2>/dev/null
printf '__SPEED__%s\n' "$L"`
	output, err := s.run(ctx, user, hostID, script, 45*time.Second)
	if err != nil {
		return SpeedResult{}, err
	}
	_, line, found := strings.Cut(output, "__SPEED__")
	if !found {
		return SpeedResult{}, invalid("测速没有返回结果")
	}
	result, ok := parseSpeedLine(strings.SplitN(line, "\n", 2)[0])
	if !ok {
		return SpeedResult{}, invalid("测速没有返回结果")
	}
	return result, nil
}

// SpeedHistory returns the host's past tests, oldest first.
func (s *Service) SpeedHistory(ctx context.Context, user hosts.User, hostID string) ([]SpeedResult, error) {
	output, err := s.run(ctx, user, hostID, `[ ! -f `+speedLog+` ] || tail -n 200 `+speedLog, 30*time.Second)
	if err != nil {
		return nil, err
	}
	results := []SpeedResult{}
	for _, line := range strings.Split(output, "\n") {
		if result, ok := parseSpeedLine(line); ok {
			results = append(results, result)
		}
	}
	return results, nil
}

// ---- DNS comparison ----

// Resolver is a public DNS server to compare.
type Resolver struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// PublicResolvers are the servers DNSCompare asks, domestic first.
var PublicResolvers = []Resolver{
	{"alidns", "阿里 AliDNS", "223.5.5.5"},
	{"dnspod", "腾讯 DNSPod", "119.29.29.29"},
	{"114dns", "114DNS", "114.114.114.114"},
	{"baidu", "百度 BaiduDNS", "180.76.76.76"},
	{"google", "Google", "8.8.8.8"},
	{"cloudflare", "Cloudflare", "1.1.1.1"},
	{"quad9", "Quad9", "9.9.9.9"},
}

// DNSAnswer is what one resolver returned.
type DNSAnswer struct {
	Resolver Resolver `json:"resolver"`
	Records  []string `json:"records"`
	Ms       int64    `json:"ms"`
	Error    string   `json:"error,omitempty"`
}

var (
	dnsName  = regexp.MustCompile(`^(?i)[a-z0-9_]([a-z0-9_-]{0,62}\.)*[a-z0-9_-]{1,63}\.?$`)
	dnsTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "TXT": true, "NS": true}
)

func lookup(ctx context.Context, resolver *net.Resolver, name, kind string) ([]string, error) {
	switch kind {
	case "A", "AAAA":
		network := "ip4"
		if kind == "AAAA" {
			network = "ip6"
		}
		ips, err := resolver.LookupIP(ctx, network, name)
		out := []string{}
		for _, ip := range ips {
			out = append(out, ip.String())
		}
		return out, err
	case "CNAME":
		value, err := resolver.LookupCNAME(ctx, name)
		return []string{value}, err
	case "MX":
		records, err := resolver.LookupMX(ctx, name)
		out := []string{}
		for _, record := range records {
			out = append(out, strconv.Itoa(int(record.Pref))+" "+record.Host)
		}
		return out, err
	case "NS":
		records, err := resolver.LookupNS(ctx, name)
		out := []string{}
		for _, record := range records {
			out = append(out, record.Host)
		}
		return out, err
	default:
		return resolver.LookupTXT(ctx, name)
	}
}

// DNSCompare resolves name with every public resolver at once, from the
// panel server.
func DNSCompare(ctx context.Context, name, kind string) ([]DNSAnswer, error) {
	name, kind = strings.TrimSpace(name), strings.ToUpper(strings.TrimSpace(kind))
	if kind == "" {
		kind = "A"
	}
	if !dnsName.MatchString(name) || len(name) > 253 || !dnsTypes[kind] {
		return nil, invalid("域名或记录类型无效")
	}
	answers := make([]DNSAnswer, len(PublicResolvers))
	var wait sync.WaitGroup
	for index, server := range PublicResolvers {
		wait.Add(1)
		go func(index int, server Resolver) {
			defer wait.Done()
			resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				dialer := net.Dialer{Timeout: 3 * time.Second}
				return dialer.DialContext(ctx, network, net.JoinHostPort(server.Address, "53"))
			}}
			lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			started := time.Now()
			records, err := lookup(lookupCtx, resolver, name, kind)
			answer := DNSAnswer{Resolver: server, Records: records, Ms: time.Since(started).Milliseconds()}
			if answer.Records == nil {
				answer.Records = []string{}
			}
			sort.Strings(answer.Records)
			if err != nil {
				answer.Error = clip(err.Error(), 200)
			}
			answers[index] = answer
		}(index, server)
	}
	wait.Wait()
	return answers, nil
}

// HostResolve resolves name with the host's own resolver (getent, so
// /etc/hosts counts too), for comparison with the public servers.
func (s *Service) HostResolve(ctx context.Context, user hosts.User, hostID, name string) ([]string, error) {
	name = strings.TrimSpace(name)
	if !dnsName.MatchString(name) || len(name) > 253 {
		return nil, invalid("域名或记录类型无效")
	}
	output, err := s.run(ctx, user, hostID, `getent ahosts `+shellQuote(name)+` 2>/dev/null | awk '{print $1}' | sort -u | head -n 50`, 20*time.Second)
	if err != nil {
		return nil, err
	}
	records := []string{}
	for _, line := range strings.Split(output, "\n") {
		if ip := net.ParseIP(strings.TrimSpace(line)); ip != nil {
			records = append(records, ip.String())
		}
	}
	return records, nil
}
