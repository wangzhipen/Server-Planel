package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Public nodes are probes run by Globalping (globalping.io), a free network
// of volunteer probes in many countries and networks, including mainland
// China. They answer "what do users elsewhere see" without owning servers
// there. Anonymous use allows 250 probe results an hour per panel IP; a free
// token raises it. The target is sent to Globalping, so these nodes are off
// until enabled in the probe settings.

type publicGroup struct {
	ID        string
	Name      string
	Detail    string
	Locations []string
	Limit     int // probes per location
}

var publicGroups = []publicGroup{
	{ID: "public:cn", Name: "公共节点 · 中国大陆", Detail: "随机 4 个中国大陆网络（电信、联通、移动、云厂商）", Locations: []string{"China"}, Limit: 4},
	{ID: "public:hk", Name: "公共节点 · 港台", Detail: "香港、台湾各 1 个", Locations: []string{"Hong Kong", "Taiwan"}, Limit: 1},
	{ID: "public:asia", Name: "公共节点 · 亚太", Detail: "日本、新加坡、韩国各 1 个", Locations: []string{"Japan", "Singapore", "South Korea"}, Limit: 1},
	{ID: "public:na", Name: "公共节点 · 北美", Detail: "美国西部、东部，加拿大各 1 个", Locations: []string{"California", "Virginia", "Canada"}, Limit: 1},
	{ID: "public:eu", Name: "公共节点 · 欧洲", Detail: "德国、英国、荷兰各 1 个", Locations: []string{"Germany", "United Kingdom", "Netherlands"}, Limit: 1},
}

func isPublic(id string) bool { return strings.HasPrefix(id, "public:") }

func publicGroupByID(id string) (publicGroup, bool) {
	for _, group := range publicGroups {
		if group.ID == id {
			return group, true
		}
	}
	return publicGroup{}, false
}

func (g publicGroup) size() int { return len(g.Locations) * g.Limit }

// Globalping talks to the measurement API.
type Globalping struct {
	BaseURL string
	Token   func() string
	Client  *http.Client
}

var errQuota = errors.New("公共节点本小时额度已用完")

type gpProbe struct {
	Continent string  `json:"continent"`
	Country   string  `json:"country"`
	State     string  `json:"state"`
	City      string  `json:"city"`
	ASN       int     `json:"asn"`
	Network   string  `json:"network"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type gpResult struct {
	Probe  gpProbe         `json:"probe"`
	Result json.RawMessage `json:"result"`
}

func (g *Globalping) base() string {
	if g.BaseURL != "" {
		return strings.TrimSuffix(g.BaseURL, "/")
	}
	return "https://api.globalping.io"
}

func (g *Globalping) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (g *Globalping) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, g.base()+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "ServerPanel-Probe/1.0")
	if g.Token != nil {
		if token := g.Token(); token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
	}
	return g.client().Do(request)
}

// Measure starts one measurement and waits for its results.
func (g *Globalping) Measure(ctx context.Context, kind, target string, group publicGroup, options map[string]any) ([]gpResult, error) {
	locations := []map[string]any{}
	for _, location := range group.Locations {
		locations = append(locations, map[string]any{"magic": location, "limit": group.Limit})
	}
	response, err := g.do(ctx, http.MethodPost, "/v1/measurements", map[string]any{"type": kind, "target": target, "locations": locations, "measurementOptions": options})
	if err != nil {
		return nil, fmt.Errorf("无法连接公共节点服务：%s", friendlyNetError(err))
	}
	data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	switch {
	case response.StatusCode == http.StatusTooManyRequests:
		wait := ""
		if seconds, err := strconv.Atoi(response.Header.Get("X-RateLimit-Reset")); err == nil {
			wait = fmt.Sprintf("，约 %d 分钟后恢复", int(math.Ceil(float64(seconds)/60)))
		}
		return nil, fmt.Errorf("%w%s（在拨测设置里填写 Globalping Token 可提高额度）", errQuota, wait)
	case response.StatusCode >= 400:
		var problem struct {
			Error struct {
				Message string            `json:"message"`
				Params  map[string]string `json:"params"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &problem)
		for _, reason := range problem.Error.Params {
			problem.Error.Message += " " + reason
		}
		if strings.Contains(strings.ToLower(problem.Error.Message), "no suitable probes") {
			return nil, errors.New("该地区暂时没有可用的公共节点")
		}
		return nil, fmt.Errorf("公共节点拒绝了请求（HTTP %d）：%s", response.StatusCode, clip(problem.Error.Message, 160))
	}
	var created struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &created) != nil || created.ID == "" {
		return nil, errors.New("公共节点返回了无法识别的结果")
	}
	for {
		select {
		case <-ctx.Done():
			return nil, errors.New("公共节点在限定时间内没有完成")
		case <-time.After(700 * time.Millisecond):
		}
		response, err := g.do(ctx, http.MethodGet, "/v1/measurements/"+url.PathEscape(created.ID), nil)
		if err != nil {
			continue
		}
		var measurement struct {
			Status  string     `json:"status"`
			Results []gpResult `json:"results"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&measurement)
		response.Body.Close()
		if decodeErr == nil && measurement.Status != "in-progress" {
			return measurement.Results, nil
		}
	}
}

// Quota reports the anonymous or token quota for creating measurements.
func (g *Globalping) Quota(ctx context.Context) (map[string]any, error) {
	response, err := g.do(ctx, http.MethodGet, "/v1/limits", nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var limits struct {
		RateLimit struct {
			Measurements struct {
				Create struct {
					Type      string `json:"type"`
					Limit     int    `json:"limit"`
					Remaining int    `json:"remaining"`
					Reset     int    `json:"reset"`
				} `json:"create"`
			} `json:"measurements"`
		} `json:"rateLimit"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&limits); err != nil {
		return nil, err
	}
	create := limits.RateLimit.Measurements.Create
	return map[string]any{"type": create.Type, "limit": create.Limit, "remaining": create.Remaining, "resetSeconds": create.Reset}, nil
}

// measurementFor maps a spec onto a Globalping measurement type, target and
// options.
func measurementFor(spec Spec) (string, string, map[string]any, error) {
	switch spec.Kind {
	case KindPing:
		count := spec.Count
		if count > 16 {
			count = 16
		}
		return "ping", spec.Target, map[string]any{"packets": count}, nil
	case KindTCP:
		return "ping", spec.Target, map[string]any{"packets": 3, "protocol": "TCP", "port": spec.Port}, nil
	case KindDNS:
		options := map[string]any{"query": map[string]any{"type": spec.RecordType}}
		if spec.DNSServer != "" {
			options["resolver"] = spec.DNSServer
		}
		return "dns", spec.Target, options, nil
	case KindTrace:
		return "mtr", spec.Target, map[string]any{"packets": 3}, nil
	case KindSSL:
		return "http", spec.Target, map[string]any{"protocol": "HTTPS", "port": spec.Port, "request": map[string]any{"method": "HEAD", "path": "/"}}, nil
	case KindHTTP:
		if spec.Method == "POST" {
			return "", "", nil, errors.New("公共节点不支持 POST 请求")
		}
		parsed, err := url.Parse(spec.Target)
		if err != nil {
			return "", "", nil, err
		}
		protocol := "HTTP"
		if parsed.Scheme == "https" {
			protocol = "HTTPS"
		}
		request := map[string]any{"method": spec.Method, "path": parsed.EscapedPath()}
		if request["path"] == "" {
			request["path"] = "/"
		}
		if parsed.RawQuery != "" {
			request["query"] = parsed.RawQuery // the API refuses an empty query
		}
		headers := map[string]string{}
		for _, line := range spec.Headers {
			name, value, _ := strings.Cut(line, ":")
			if strings.EqualFold(strings.TrimSpace(name), "Host") {
				request["host"] = strings.TrimSpace(value)
				continue
			}
			headers[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
		if len(headers) > 0 {
			request["headers"] = headers
		}
		options := map[string]any{"protocol": protocol, "request": request}
		if port := parsed.Port(); port != "" {
			options["port"], _ = strconv.Atoi(port)
		}
		return "http", parsed.Hostname(), options, nil
	}
	return "", "", nil, errors.New("公共节点不支持这种检测")
}

var (
	cityNames    = map[string]string{"Beijing": "北京", "Shanghai": "上海", "Guangzhou": "广州", "Shenzhen": "深圳", "Hangzhou": "杭州", "Ningbo": "宁波", "Chengdu": "成都", "Wuhan": "武汉", "Nanjing": "南京", "Tianjin": "天津", "Chongqing": "重庆", "Xi'an": "西安", "Xian": "西安", "Qingdao": "青岛", "Jinan": "济南", "Zhengzhou": "郑州", "Changsha": "长沙", "Fuzhou": "福州", "Xiamen": "厦门", "Hefei": "合肥", "Shenyang": "沈阳", "Dalian": "大连", "Harbin": "哈尔滨", "Kunming": "昆明", "Nanning": "南宁", "Suzhou": "苏州", "Wuxi": "无锡", "Dongguan": "东莞", "Foshan": "佛山", "Shijiazhuang": "石家庄", "Taiyuan": "太原", "Nanchang": "南昌", "Guiyang": "贵阳", "Lanzhou": "兰州", "Urumqi": "乌鲁木齐", "Hohhot": "呼和浩特", "Changchun": "长春", "Haikou": "海口", "Hong Kong": "香港", "Taipei": "台北", "Tokyo": "东京", "Osaka": "大阪", "Singapore": "新加坡", "Seoul": "首尔", "Frankfurt": "法兰克福", "London": "伦敦", "Amsterdam": "阿姆斯特丹", "Paris": "巴黎", "Los Angeles": "洛杉矶", "San Jose": "圣何塞", "San Francisco": "旧金山", "Santa Clara": "圣克拉拉", "Ashburn": "阿什本", "New York": "纽约", "Seattle": "西雅图", "Dallas": "达拉斯", "Chicago": "芝加哥", "Toronto": "多伦多", "Montreal": "蒙特利尔", "Vancouver": "温哥华"}
	countryNames = map[string]string{"CN": "中国", "HK": "中国香港", "TW": "中国台湾", "MO": "中国澳门", "JP": "日本", "SG": "新加坡", "KR": "韩国", "US": "美国", "CA": "加拿大", "DE": "德国", "GB": "英国", "NL": "荷兰", "FR": "法国"}
)

func networkName(network string) string {
	lower := strings.ToLower(network)
	switch {
	case strings.Contains(lower, "telecom"), strings.Contains(lower, "chinanet"):
		return "电信"
	case strings.Contains(lower, "unicom"), strings.Contains(lower, "cnc"):
		return "联通"
	case strings.Contains(lower, "mobile"), strings.Contains(lower, "cmnet"):
		return "移动"
	case strings.Contains(lower, "tencent"):
		return "腾讯云"
	case strings.Contains(lower, "alibaba"), strings.Contains(lower, "aliyun"):
		return "阿里云"
	case strings.Contains(lower, "huawei"):
		return "华为云"
	}
	return clip(network, 40)
}

func probeName(probe gpProbe) string {
	city := probe.City
	if name, ok := cityNames[city]; ok {
		city = name
	}
	if probe.Country != "CN" {
		if country, ok := countryNames[probe.Country]; ok && country != city {
			city = country + " " + city
		} else if !ok {
			city = probe.Country + " " + city
		}
	}
	return city + " · " + networkName(probe.Network)
}

type gpTimings struct {
	Total     float64 `json:"total"`
	DNS       float64 `json:"dns"`
	TCP       float64 `json:"tcp"`
	TLS       float64 `json:"tls"`
	FirstByte float64 `json:"firstByte"`
	Download  float64 `json:"download"`
}

type gpStats struct {
	Min   float64 `json:"min"`
	Avg   float64 `json:"avg"`
	Max   float64 `json:"max"`
	Total int     `json:"total"`
	Rcv   int     `json:"rcv"`
	Loss  float64 `json:"loss"`
}

// publicResult judges one Globalping probe answer the same way a local
// probe is judged.
func publicResult(spec Spec, item gpResult) Result {
	result := Result{NodeName: probeName(item.Probe)}
	if item.Probe.Latitude != 0 || item.Probe.Longitude != 0 {
		result.Geo = &GeoPoint{Lat: item.Probe.Latitude, Lon: item.Probe.Longitude, Place: result.NodeName, Source: "auto"}
	}
	var common struct {
		Status          string `json:"status"`
		RawOutput       string `json:"rawOutput"`
		ResolvedAddress string `json:"resolvedAddress"`
	}
	_ = json.Unmarshal(item.Result, &common)
	if common.Status != "finished" {
		result.Error = "公共节点没有完成检测：" + clip(strings.TrimSpace(common.RawOutput), 160)
		if common.Status == "offline" {
			result.Skipped = true
		}
		return result
	}
	switch spec.Kind {
	case KindPing, KindTCP:
		var body struct {
			Stats gpStats `json:"stats"`
		}
		_ = json.Unmarshal(item.Result, &body)
		if spec.Kind == KindTCP {
			if body.Stats.Rcv == 0 {
				result.Error = "端口无法连接（超时或被拒绝）"
				result.Detail = map[string]any{"address": common.ResolvedAddress}
				return result
			}
			result.OK, result.Latency = true, body.Stats.Avg
			result.Detail = map[string]any{"remote": common.ResolvedAddress, "minMs": body.Stats.Min, "maxMs": body.Stats.Max}
			return result
		}
		count := body.Stats.Total
		if count == 0 {
			count = spec.Count
		}
		spec.Count = count
		judgePing(spec, &result, body.Stats.Rcv, body.Stats.Min, body.Stats.Avg, body.Stats.Max, common.ResolvedAddress)
	case KindDNS:
		var body struct {
			StatusCodeName string `json:"statusCodeName"`
			Resolver       string `json:"resolver"`
			Answers        []struct {
				Type  string `json:"type"`
				Value string `json:"value"`
			} `json:"answers"`
			Timings gpTimings `json:"timings"`
		}
		_ = json.Unmarshal(item.Result, &body)
		result.Latency = body.Timings.Total
		answers := []string{}
		for _, answer := range body.Answers {
			if strings.EqualFold(answer.Type, spec.RecordType) {
				answers = append(answers, strings.TrimSuffix(strings.Trim(answer.Value, `"`), "."))
			}
		}
		if len(answers) == 0 && body.StatusCodeName != "" && body.StatusCodeName != "NOERROR" {
			result.Error = "解析失败：" + body.StatusCodeName
			return result
		}
		judgeDNS(spec, &result, answers)
		if body.Resolver != "" {
			result.Detail["server"] = body.Resolver
		}
	case KindHTTP, KindSSL:
		var body struct {
			StatusCode int       `json:"statusCode"`
			RawBody    string    `json:"rawBody"`
			Truncated  bool      `json:"truncated"`
			Timings    gpTimings `json:"timings"`
			TLS        *struct {
				Authorized bool   `json:"authorized"`
				Error      string `json:"error"`
				ExpiresAt  string `json:"expiresAt"`
				Protocol   string `json:"protocol"`
				Subject    struct {
					CN  string `json:"CN"`
					Alt string `json:"alt"`
				} `json:"subject"`
				Issuer struct {
					CN string `json:"CN"`
					O  string `json:"O"`
				} `json:"issuer"`
			} `json:"tls"`
		}
		_ = json.Unmarshal(item.Result, &body)
		detail := map[string]any{"totalMs": body.Timings.Total, "dnsMs": body.Timings.DNS, "connectMs": body.Timings.TCP, "ttfbMs": body.Timings.FirstByte, "remote": common.ResolvedAddress}
		if body.Timings.TLS > 0 {
			detail["tlsMs"] = body.Timings.TLS
		}
		if body.TLS != nil {
			if expires, err := time.Parse(time.RFC3339, body.TLS.ExpiresAt); err == nil {
				days := int(time.Until(expires).Hours() / 24)
				result.CertDays = &days
				detail["certExpires"], detail["notAfter"], detail["daysLeft"] = body.TLS.ExpiresAt, body.TLS.ExpiresAt, days
			}
			detail["subject"], detail["issuer"], detail["tls"] = body.TLS.Subject.CN, firstNonEmpty(body.TLS.Issuer.CN, body.TLS.Issuer.O), body.TLS.Protocol
		}
		result.Detail = detail
		result.Latency = body.Timings.Total
		if spec.Kind == KindSSL {
			switch {
			case body.TLS == nil:
				result.Error = "没有取得证书"
			case result.CertDays != nil && *result.CertDays < 0:
				result.Error = "证书已过期"
			case !body.TLS.Authorized:
				result.Error = "证书校验失败：" + clip(body.TLS.Error, 160)
			default:
				result.OK = true
			}
			detail["valid"] = result.OK
			return result
		}
		result.Code = body.StatusCode
		if spec.Keyword != "" && body.Truncated && !strings.Contains(body.RawBody, spec.Keyword) {
			detail["note"] = "公共节点只返回页面前一部分，关键字可能在后面"
		}
		judgeHTTP(spec, &result, &answer{body: []byte(body.RawBody), totalMs: result.Latency})
	case KindTrace:
		var body struct {
			Hops []struct {
				ResolvedAddress string  `json:"resolvedAddress"`
				ASN             []int   `json:"asn"`
				Stats           gpStats `json:"stats"`
			} `json:"hops"`
		}
		_ = json.Unmarshal(item.Result, &body)
		hops := []Hop{}
		for index, raw := range body.Hops {
			address := raw.ResolvedAddress
			if address == "" {
				address = "*"
			}
			hop := Hop{Hop: index + 1, Address: address, Sent: raw.Stats.Total, Received: raw.Stats.Rcv, Loss: int(math.Round(raw.Stats.Loss)), MinMs: raw.Stats.Min, AvgMs: raw.Stats.Avg, MaxMs: raw.Stats.Max, Ms: raw.Stats.Avg}
			if len(raw.ASN) > 0 {
				hop.Network = "AS" + strconv.Itoa(raw.ASN[0])
			}
			hops = append(hops, hop)
		}
		if len(hops) == 0 {
			result.Error = "路由追踪没有结果"
			return result
		}
		result.OK, result.Latency = true, float64(len(hops))
		result.Detail = map[string]any{"hops": hops, "address": common.ResolvedAddress, "reached": hops[len(hops)-1].Address == common.ResolvedAddress, "method": "mtr"}
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// runPublic probes from one public group: one result per probe.
func (s *Service) runPublic(ctx context.Context, node Node, spec Spec) []Result {
	failed := func(message string, skipped bool) []Result {
		return []Result{{Node: node.ID, NodeName: node.Name, At: s.now(), Error: message, Skipped: skipped}}
	}
	group, ok := publicGroupByID(node.ID)
	if !ok || s.Public == nil {
		return failed("公共节点不可用", true)
	}
	kind, target, options, err := measurementFor(spec)
	if err != nil {
		return failed(err.Error(), true)
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	items, err := s.Public.Measure(ctx, kind, target, group, options)
	if err != nil {
		return failed(err.Error(), true)
	}
	if len(items) == 0 {
		return failed("该地区暂时没有可用的公共节点", true)
	}
	results := make([]Result, 0, len(items))
	for _, item := range items {
		result := publicResult(spec, item)
		result.Node, result.At = node.ID, s.now()
		results = append(results, result)
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].NodeName < results[j].NodeName })
	return results
}

// aggregatePublic folds one group's probes into a single node answer for
// scheduled checks: it passes when at least half of the probes pass.
func aggregatePublic(node Node, results []Result) Result {
	aggregate := Result{Node: node.ID, NodeName: node.Name}
	if len(results) == 0 {
		aggregate.Error, aggregate.Skipped = "没有结果", true
		return aggregate
	}
	aggregate.At = results[0].At
	probes := []map[string]any{}
	latencies := []float64{}
	ok, counted := 0, 0
	failures := []string{}
	for _, result := range results {
		probes = append(probes, map[string]any{"name": result.NodeName, "ok": result.OK, "latencyMs": result.Latency, "error": result.Error, "skipped": result.Skipped})
		if result.Skipped {
			continue
		}
		counted++
		if result.OK {
			ok++
			latencies = append(latencies, result.Latency)
		} else {
			failures = append(failures, result.NodeName+"："+result.Error)
		}
		if result.CertDays != nil && (aggregate.CertDays == nil || *result.CertDays < *aggregate.CertDays) {
			days := *result.CertDays
			aggregate.CertDays = &days
		}
	}
	aggregate.Detail = map[string]any{"probes": probes}
	if counted == 0 {
		aggregate.Error, aggregate.Skipped = results[0].Error, true
		return aggregate
	}
	if len(latencies) > 0 {
		sort.Float64s(latencies)
		aggregate.Latency = latencies[len(latencies)/2]
	}
	if ok*2 >= counted {
		aggregate.OK = true
		return aggregate
	}
	aggregate.Error = fmt.Sprintf("%d/%d 个公共节点失败：%s", counted-ok, counted, clip(strings.Join(failures, "；"), 300))
	return aggregate
}
