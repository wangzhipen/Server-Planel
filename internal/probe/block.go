package probe

import (
	"context"
	"sync"
)

// BlockReport is the domain block check (拦截检测): is the DNS answer forged
// on the way out of mainland China, and can the site be opened there while
// it opens from abroad.
type BlockReport struct {
	Target      string              `json:"target"`
	Level       string              `json:"level"` // ok | warning | danger
	Verdict     string              `json:"verdict"`
	Findings    []string            `json:"findings"`
	Pollution   Result              `json:"pollution"`
	Domestic    []Result            `json:"domestic"`
	Overseas    []Result            `json:"overseas"`
	URL         string              `json:"url"`
	PublicNodes bool                `json:"publicNodes"`
	Links       []map[string]string `json:"links"`
}

// QQ and WeChat decide link blocks inside their apps and only answer
// through Tencent's own pages (with a captcha), so the report links there.
var tencentLinks = []map[string]string{
	{"name": "腾讯网址安全中心（QQ / 微信拦截查询与申诉）", "url": "https://urlsec.qq.com/check.html"},
	{"name": "工信部 ICP 备案查询", "url": miitURL},
}

func (s *Service) Block(ctx context.Context, target string) (BlockReport, error) {
	pollution, err := Spec{Kind: KindPollution, Target: target}.Normalize()
	if err != nil {
		return BlockReport{}, err
	}
	report := BlockReport{Target: pollution.Target, Findings: []string{}, Links: tencentLinks, PublicNodes: s.Settings(ctx).PublicNodes}
	nodes := map[string]Node{}
	for _, node := range s.Nodes(ctx) {
		nodes[node.ID] = node
	}
	// Only nodes that exist: a missing public node would be an empty one.
	pick := func(list []Node, ids ...string) []Node {
		for _, id := range ids {
			if node, ok := nodes[id]; ok {
				list = append(list, node)
			}
		}
		return list
	}
	domestic := pick([]Node{}, PanelNode)
	overseas := []Node{}
	if report.PublicNodes {
		domestic = pick(domestic, "public:cn")
		overseas = pick(overseas, "public:asia", "public:na")
	}
	reach := func(scheme string) ([]Result, []Result) {
		spec, _ := Spec{Kind: KindHTTP, Target: scheme + "://" + report.Target + "/", Method: "GET", ExpectStatus: "1xx,2xx,3xx,4xx,5xx", Timeout: 10}.Normalize()
		var wait sync.WaitGroup
		inside, outside := []Result{}, []Result{}
		wait.Add(2)
		go func() { defer wait.Done(); inside = s.runSpec(ctx, spec, domestic, true) }()
		go func() {
			defer wait.Done()
			if len(overseas) > 0 {
				outside = s.runSpec(ctx, spec, overseas, true)
			}
		}()
		wait.Wait()
		// Never null in the report: the page reads both lists.
		if inside == nil {
			inside = []Result{}
		}
		if outside == nil {
			outside = []Result{}
		}
		return inside, outside
	}
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		report.Pollution = s.runPanel(ctx, pollution)
	}()
	report.URL = "https://" + report.Target + "/"
	report.Domestic, report.Overseas = reach("https")
	if !anyOK(report.Domestic) && !anyOK(report.Overseas) {
		// Maybe a plain HTTP site.
		inside, outside := reach("http")
		if anyOK(inside) || anyOK(outside) {
			report.URL, report.Domestic, report.Overseas = "http://"+report.Target+"/", inside, outside
		}
	}
	wait.Wait()
	evidence, _ := report.Pollution.Detail["evidence"].([]string)
	polluted := len(evidence) > 0
	domesticOK, overseasOK := anyOK(report.Domestic), anyOK(report.Overseas)
	counted := counted(report.Overseas) > 0
	if polluted {
		report.Findings = append(report.Findings, "域名在出境方向被 DNS 污染（伪造解析结果），境内用户通过境外 DNS 解析会得到错误地址")
	}
	switch {
	case counted && overseasOK && !domesticOK:
		report.Findings = append(report.Findings, "境外节点可以打开，境内节点都无法打开：疑似被拦截（IP 封锁或 TLS/SNI 阻断）")
	case !domesticOK && counted && !overseasOK:
		report.Findings = append(report.Findings, "境内外节点都无法打开：网站本身可能故障，或服务器拒绝了检测")
	case !domesticOK && !counted && report.PublicNodes:
		report.Findings = append(report.Findings, "境内节点无法打开网站；境外公共节点这次没有结果，暂时无法对比判断是否被拦截")
	case !domesticOK && !counted:
		report.Findings = append(report.Findings, "境内节点无法打开网站；开启公共节点可与境外访问对比，判断是否被拦截")
	case domesticOK && !polluted:
		report.Findings = append(report.Findings, "境内节点可以正常打开")
	}
	switch {
	case polluted || counted && overseasOK && !domesticOK:
		report.Level, report.Verdict = "danger", "疑似被拦截"
	case !domesticOK:
		report.Level, report.Verdict = "warning", "境内无法访问"
	default:
		report.Level, report.Verdict = "ok", "未发现拦截"
	}
	if !report.PublicNodes {
		report.Findings = append(report.Findings, "提示：面板服务器在境内时，结论才代表境内访问情况")
	}
	return report, nil
}

func anyOK(results []Result) bool {
	for _, result := range results {
		if result.OK {
			return true
		}
	}
	return false
}

func counted(results []Result) int {
	total := 0
	for _, result := range results {
		if !result.Skipped {
			total++
		}
	}
	return total
}
