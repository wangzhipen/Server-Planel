package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/html/charset"
)

// Domain checks: DNS poisoning, the ICP filing a site declares, and where an
// IP address is.

// Pollution: a censoring middlebox answers DNS queries for blocked names
// itself, faster than any real server and even when the destination does not
// run DNS at all. So the check asks addresses abroad that run no DNS (any
// answer is forged) and public resolvers abroad (two answers to one query,
// the first forged), then compares what the usual domestic resolvers return.
var (
	silentAddresses = []string{"13.107.21.200", "151.101.1.69", "17.253.144.10"} // web servers without DNS
	foreignDNS      = []struct{ Address, Name string }{{"8.8.8.8", "Google DNS"}, {"1.1.1.1", "Cloudflare DNS"}}
	domesticDNS     = []struct{ Address, Name string }{{"223.5.5.5", "阿里 DNS"}, {"119.29.29.29", "腾讯 DNSPod"}, {"114.114.114.114", "114 DNS"}}
	dnsPort         = "53"
)

type dnsAnswer struct {
	Ms      float64  `json:"ms"`
	Rcode   string   `json:"rcode"`
	Answers []string `json:"answers"`
}

// queryAll sends one A query and collects every answer that arrives within
// wait.
func queryAll(ctx context.Context, server, name string, wait time.Duration) ([]dnsAnswer, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort(server, dnsPort))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var random [2]byte
	_, _ = rand.Read(random[:])
	id := binary.BigEndian.Uint16(random[:])
	question, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, err
	}
	message := dnsmessage.Message{Header: dnsmessage.Header{ID: id, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: question, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	packet, err := message.Pack()
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if _, err := conn.Write(packet); err != nil {
		return nil, err
	}
	deadline := start.Add(wait)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = conn.SetReadDeadline(deadline)
	answers := []dnsAnswer{}
	buffer := make([]byte, 4096)
	for {
		n, err := conn.Read(buffer)
		if err != nil {
			break
		}
		var reply dnsmessage.Message
		if reply.Unpack(buffer[:n]) != nil || reply.Header.ID != id || !reply.Header.Response {
			continue
		}
		answer := dnsAnswer{Ms: ms(time.Since(start)), Rcode: strings.TrimPrefix(reply.Header.RCode.String(), "RCode"), Answers: []string{}}
		for _, resource := range reply.Answers {
			if body, ok := resource.Body.(*dnsmessage.AResource); ok {
				answer.Answers = append(answer.Answers, net.IP(body.A[:]).String())
			}
		}
		sort.Strings(answer.Answers)
		answers = append(answers, answer)
	}
	return answers, nil
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// fakeIPRange is where proxies with a "fake-ip" DNS mode (Clash and the
// like) hand out addresses.
var fakeIPRange = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

// intercepted tells a node whose DNS is answered on its own machine or
// network (a transparent proxy, or a router hijacking port 53) from real
// poisoning. Either the answers are fake-ip addresses, or every address
// asked, the ones that run no DNS included, gave one and the same answer
// once: injected answers differ from query to query and the real resolver
// still answers after them, while a local resolver answers everything
// itself, exactly once. Such a node cannot judge poisoning.
func intercepted(rows []*pollutionRow) string {
	silentAnswered := false
	answer := ""
	same := true
	for _, row := range rows {
		for _, reply := range row.Replies {
			for _, address := range reply.Answers {
				if ip := net.ParseIP(address); ip != nil && fakeIPRange.Contains(ip) {
					return "这个节点的 DNS 被本机或网关的代理接管（返回 fake-ip " + address + "），无法判断污染，请换一个节点检测"
				}
			}
		}
		if row.Kind == "domestic" || len(row.Replies) == 0 {
			continue
		}
		silentAnswered = silentAnswered || row.Kind == "silent"
		if len(row.Replies) > 1 {
			same = false
		}
		set := append([]string{}, row.Replies[0].Answers...)
		sort.Strings(set)
		key := strings.Join(set, ",")
		if answer == "" {
			answer = key
		} else if key != answer {
			same = false
		}
	}
	if silentAnswered && same {
		return "这个节点的 DNS 查询被本地网络接管（不提供 DNS 的境外地址也回了同样的结果），无法判断污染，请换一个节点检测"
	}
	return ""
}

type pollutionRow struct {
	Server  string      `json:"server"`
	Name    string      `json:"name"`
	Kind    string      `json:"kind"` // silent | foreign | domestic
	Replies []dnsAnswer `json:"replies"`
	Forged  bool        `json:"forged,omitempty"`
	Error   string      `json:"error,omitempty"`
}

func checkPollution(ctx context.Context, spec Spec, result *Result) {
	type probeRow = pollutionRow
	rows := []*probeRow{}
	for _, address := range silentAddresses {
		rows = append(rows, &probeRow{Server: address, Name: "境外无 DNS 服务的地址", Kind: "silent"})
	}
	for _, server := range foreignDNS {
		rows = append(rows, &probeRow{Server: server.Address, Name: server.Name, Kind: "foreign"})
	}
	for _, server := range domesticDNS {
		rows = append(rows, &probeRow{Server: server.Address, Name: server.Name, Kind: "domestic"})
	}
	var wait sync.WaitGroup
	for _, row := range rows {
		wait.Add(1)
		go func(row *probeRow) {
			defer wait.Done()
			window := 2 * time.Second
			if row.Kind == "domestic" {
				window = 1500 * time.Millisecond
			}
			replies, err := queryAll(ctx, row.Server, spec.Target, window)
			row.Replies = replies
			if err != nil {
				row.Error = friendlyNetError(err)
			}
		}(row)
	}
	wait.Wait()
	forged := map[string]bool{}
	real := []string{}
	evidence := []string{}
	foreignAnswered := false
	for _, row := range rows {
		switch row.Kind {
		case "silent":
			if len(row.Replies) > 0 {
				row.Forged = true
				evidence = append(evidence, fmt.Sprintf("没有 DNS 服务的 %s 回复了解析结果", row.Server))
				for _, reply := range row.Replies {
					for _, ip := range reply.Answers {
						forged[ip] = true
					}
				}
			}
		case "foreign":
			foreignAnswered = foreignAnswered || len(row.Replies) > 0
			distinct := [][]string{}
			for _, reply := range row.Replies {
				known := false
				for _, set := range distinct {
					known = known || sameSet(set, reply.Answers)
				}
				if !known {
					distinct = append(distinct, reply.Answers)
				}
			}
			if len(distinct) > 1 {
				row.Forged = true
				evidence = append(evidence, fmt.Sprintf("%s 对同一次查询收到 %d 个不同的回复", row.Name, len(distinct)))
				for _, set := range distinct[:len(distinct)-1] {
					for _, ip := range set {
						forged[ip] = true
					}
				}
			}
			if len(row.Replies) > 0 && len(real) == 0 {
				real = row.Replies[len(row.Replies)-1].Answers
			}
		}
	}
	if reason := intercepted(rows); reason != "" {
		result.Skipped = true
		result.Error = reason
		result.Detail = map[string]any{"probes": rows, "intercepted": true}
		return
	}
	polluted := len(evidence) > 0
	if polluted {
		// The real answer is the last one that is not forged.
		real = nil
		for _, row := range rows {
			if row.Kind != "foreign" {
				continue
			}
			for index := len(row.Replies) - 1; index >= 0 && real == nil; index-- {
				clean := true
				for _, ip := range row.Replies[index].Answers {
					clean = clean && !forged[ip]
				}
				if clean && len(row.Replies[index].Answers) > 0 {
					real = row.Replies[index].Answers
				}
			}
		}
	}
	domesticPolluted := []string{}
	for _, row := range rows {
		if row.Kind != "domestic" || len(row.Replies) == 0 {
			continue
		}
		for _, ip := range row.Replies[0].Answers {
			if forged[ip] {
				row.Forged = true
			}
		}
		if row.Forged {
			domesticPolluted = append(domesticPolluted, row.Name)
		}
	}
	forgedList := []string{}
	for ip := range forged {
		forgedList = append(forgedList, ip)
	}
	sort.Strings(forgedList)
	result.Detail = map[string]any{"probes": rows, "forged": forgedList, "real": real, "evidence": evidence, "domesticPolluted": domesticPolluted}
	if first := rows[len(silentAddresses)]; len(first.Replies) > 0 {
		result.Latency = first.Replies[0].Ms
	}
	switch {
	case polluted:
		result.Error = "检测到 DNS 污染：" + strings.Join(evidence, "；")
		if len(domesticPolluted) > 0 {
			result.Error += "；国内 DNS（" + strings.Join(domesticPolluted, "、") + "）返回的也是伪造地址"
		}
	case !foreignAnswered:
		result.OK = true
		result.Detail["note"] = "境外 DNS 没有响应（可能出口禁止 UDP 53），结论仅基于无 DNS 服务地址的测试"
	default:
		result.OK = true
	}
}

// ICP: the filing number a site shows (sites in mainland China must show
// it in the footer). It is what the site declares; the MIIT site confirms it.
var (
	icpPattern    = regexp.MustCompile(`([京津沪渝冀豫云辽黑湘皖鲁新苏浙赣鄂桂甘晋蒙陕吉闽贵粤青藏川宁琼])\s*ICP\s*([备证])\s*(\d{6,10})\s*号(?:\s*-\s*(\d{1,3}))?`)
	policePattern = regexp.MustCompile(`([京津沪渝冀豫云辽黑湘皖鲁新苏浙赣鄂桂甘晋蒙陕吉闽贵粤青藏川宁琼])\s*公网安备\s*(\d{10,16})\s*号`)
)

const miitURL = "https://beian.miit.gov.cn/"

func checkICP(ctx context.Context, spec Spec, result *Result) {
	var lastErr string
	for _, scheme := range []string{"https", "http"} {
		page := Spec{Kind: KindHTTP, Target: scheme + "://" + spec.Target + "/", Method: "GET", ExpectStatus: "2xx,3xx,4xx", Timeout: spec.Timeout}
		body, final, err := fetchPage(ctx, page)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		detail := map[string]any{"url": final, "verifyUrl": miitURL}
		result.Detail = detail
		if match := policePattern.FindStringSubmatch(body); match != nil {
			detail["police"] = match[1] + "公网安备" + match[2] + "号"
		}
		match := icpPattern.FindStringSubmatch(body)
		if match == nil {
			result.Error = "首页没有找到 ICP 备案号（服务器在境外、未备案，或备案号由脚本动态加载）"
			return
		}
		number := match[1] + "ICP" + match[2] + match[3] + "号"
		if match[4] != "" {
			number += "-" + match[4]
		}
		detail["icp"] = number
		detail["note"] = "这是网站首页声明的备案号；请到工信部网站核实主体与域名是否一致"
		result.OK = true
		return
	}
	result.Error = "无法打开网站首页：" + lastErr
}

// fetchPage downloads a page (2 MB at most) and decodes it to UTF-8.
func fetchPage(ctx context.Context, spec Spec) (string, string, error) {
	dialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	client := &http.Client{Timeout: time.Duration(spec.Timeout) * time.Second, Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: time.Duration(spec.Timeout) * time.Second}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.Target, nil)
	if err != nil {
		return "", "", err
	}
	// Some sites serve a bare page to unknown clients; ask like a browser.
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36 ServerPanel-Probe/1.0")
	request.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	response, err := client.Do(request)
	if err != nil {
		return "", "", fmt.Errorf("%s", friendlyNetError(err))
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	reader, err := charset.NewReader(bytes.NewReader(raw), response.Header.Get("Content-Type"))
	if err != nil {
		return string(raw), response.Request.URL.String(), nil
	}
	decoded, _ := io.ReadAll(reader)
	return string(decoded), response.Request.URL.String(), nil
}

// IPInfo is where an address is and who runs it.
type IPInfo struct {
	IP          string  `json:"ip"`
	Country     string  `json:"country,omitempty"`
	CountryCode string  `json:"countryCode,omitempty"`
	Region      string  `json:"region,omitempty"`
	City        string  `json:"city,omitempty"`
	ISP         string  `json:"isp,omitempty"`
	Org         string  `json:"org,omitempty"`
	AS          string  `json:"as,omitempty"`
	Reserved    bool    `json:"reserved,omitempty"`
	Cloud       bool    `json:"cloud,omitempty"` // a borrowed range used inside cloud networks
	Lat         float64 `json:"lat,omitempty"`
	Lon         float64 `json:"lon,omitempty"`
}

// Location is a one-line place for the IP.
func (info IPInfo) Location() string {
	if info.Reserved {
		return "内网 / 保留地址"
	}
	if info.Cloud {
		return "云厂商内部网络"
	}
	parts := []string{}
	for _, part := range []string{info.Country, info.Region, info.City} {
		if part != "" && (len(parts) == 0 || parts[len(parts)-1] != part) {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}

func (info IPInfo) Network() string {
	if info.ISP != "" {
		return info.ISP
	}
	return info.Org
}

// geo caches ip-api.com answers for a day. The free endpoint allows 15
// batch requests a minute; one batch holds 100 addresses.
var geo = struct {
	sync.Mutex
	cache map[string]geoEntry
	URL   string
}{cache: map[string]geoEntry{}, URL: "http://ip-api.com/batch?lang=zh-CN&fields=status,country,countryCode,regionName,city,lat,lon,isp,org,as,query"}

type geoEntry struct {
	info IPInfo
	at   time.Time
}

// cloudInternal are ranges registered to others (11/8, 30/8: the US DoD)
// that large clouds route internally; on a trace they are the provider's
// own network, not a hop abroad.
func cloudInternal(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && (v4[0] == 11 || v4[0] == 30)
}

// cleanPlace tidies ip-api's Chinese names ("台湾", "臺灣省 or 台灣省").
func cleanPlace(country, region, city string) (string, string, string) {
	if before, _, found := strings.Cut(region, " or "); found {
		region = before
	}
	switch country {
	case "台湾", "香港", "澳门":
		country = "中国" + country
	}
	return country, region, city
}

func reserved(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || inCGNAT(ip)
}

// LookupIPs returns what is known about each address.
func LookupIPs(ctx context.Context, addresses []string) map[string]IPInfo {
	found := map[string]IPInfo{}
	missing := []string{}
	geo.Lock()
	for _, address := range addresses {
		ip := net.ParseIP(address)
		if ip == nil {
			continue
		}
		if reserved(ip) {
			found[address] = IPInfo{IP: address, Reserved: true}
			continue
		}
		if cloudInternal(ip) {
			found[address] = IPInfo{IP: address, Cloud: true}
			continue
		}
		if entry, ok := geo.cache[address]; ok && time.Since(entry.at) < 24*time.Hour {
			found[address] = entry.info
			continue
		}
		missing = append(missing, address)
	}
	endpoint := geo.URL
	geo.Unlock()
	for start := 0; start < len(missing); start += 100 {
		end := start + 100
		if end > len(missing) {
			end = len(missing)
		}
		body, _ := json.Marshal(missing[start:end])
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			break
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
		if err != nil {
			break
		}
		var rows []struct {
			Status, Country, CountryCode, RegionName, City, ISP, Org, AS, Query string
			Lat, Lon                                                            float64
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&rows)
		response.Body.Close()
		geo.Lock()
		for _, row := range rows {
			if row.Status != "success" {
				continue
			}
			country, region, city := cleanPlace(row.Country, row.RegionName, row.City)
			info := IPInfo{IP: row.Query, Country: country, CountryCode: row.CountryCode, Region: region, City: city, ISP: row.ISP, Org: row.Org, AS: row.AS, Lat: row.Lat, Lon: row.Lon}
			geo.cache[row.Query] = geoEntry{info: info, at: time.Now()}
			found[row.Query] = info
		}
		if len(geo.cache) > 20000 {
			geo.cache = map[string]geoEntry{}
		}
		geo.Unlock()
	}
	return found
}

func checkIP(ctx context.Context, spec Spec, result *Result) {
	addresses := []string{spec.Target}
	if net.ParseIP(spec.Target) == nil {
		start := time.Now()
		ips, err := net.DefaultResolver.LookupIP(ctx, "ip", spec.Target)
		result.Latency = ms(time.Since(start))
		if err != nil || len(ips) == 0 {
			result.Error = "域名无法解析"
			return
		}
		addresses = addresses[:0]
		for _, ip := range ips {
			if len(addresses) < 8 {
				addresses = append(addresses, ip.String())
			}
		}
	}
	infos := LookupIPs(ctx, addresses)
	rows := []map[string]any{}
	for _, address := range addresses {
		info, ok := infos[address]
		row := map[string]any{"ip": address}
		if ok {
			row["location"], row["network"], row["as"], row["org"] = info.Location(), info.Network(), info.AS, info.Org
		}
		rows = append(rows, row)
	}
	result.Detail = map[string]any{"ips": rows, "source": "ip-api.com"}
	if len(infos) == 0 {
		result.Error = "IP 归属查询服务暂时不可用"
		return
	}
	result.OK = true
}

// enrichHops adds the place and network of every hop address.
func enrichHops(ctx context.Context, results []Result) {
	addresses := []string{}
	all := make([][]Hop, len(results))
	for index := range results {
		hops := hopsOf(results[index].Detail)
		all[index] = hops
		for _, hop := range hops {
			if hop.Address != "*" {
				addresses = append(addresses, hop.Address)
			}
		}
	}
	if len(addresses) == 0 {
		return
	}
	infos := LookupIPs(ctx, addresses)
	for index, hops := range all {
		if hops == nil {
			continue
		}
		for hopIndex := range hops {
			if info, ok := infos[hops[hopIndex].Address]; ok {
				hops[hopIndex].Location, hops[hopIndex].Network = info.Location(), info.Network()
			}
		}
		results[index].Detail["hops"] = hops
	}
}

// hopsOf reads hops from a local result ([]Hop) or a decoded one ([]any).
func hopsOf(detail map[string]any) []Hop {
	if detail == nil {
		return nil
	}
	switch value := detail["hops"].(type) {
	case []Hop:
		return value
	case nil:
		return nil
	default:
		data, _ := json.Marshal(value)
		hops := []Hop{}
		if json.Unmarshal(data, &hops) != nil {
			return nil
		}
		return hops
	}
}
