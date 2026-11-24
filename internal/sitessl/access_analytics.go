package sitessl

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Website access log analytics: parses standard Nginx/Apache combined access
// logs into status code buckets, top paths, and top client IPs (with 4xx/5xx
// error counts) so operators can spot attacks or slow/broken endpoints fast.

type AccessIPStat struct {
	IP       string `json:"ip"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
}

type AccessPathStat struct {
	Path     string `json:"path"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
}

type AccessLogAnalytics struct {
	TotalRequests int              `json:"totalRequests"`
	Status2xx     int              `json:"status2xx"`
	Status3xx     int              `json:"status3xx"`
	Status4xx     int              `json:"status4xx"`
	Status5xx     int              `json:"status5xx"`
	UniqueIPs     int              `json:"uniqueIps"`
	TopIPs        []AccessIPStat   `json:"topIps"`
	TopPaths      []AccessPathStat `json:"topPaths"`
}

var combinedLogRe = regexp.MustCompile(`^(\S+)\s+\S+\s+\S+\s+\[[^\]]+\]\s+"[A-Z]+\s+([^\s?"]+)(?:\?[^\s"]*)?\s+[^"]+"\s+(\d{3})\b`)

// AnalyzeAccessLogs parses raw combined-format access log lines.
func AnalyzeAccessLogs(raw string, topN int) AccessLogAnalytics {
	if topN <= 0 || topN > 50 {
		topN = 10
	}
	res := AccessLogAnalytics{
		TopIPs:   []AccessIPStat{},
		TopPaths: []AccessPathStat{},
	}
	ipCounts := map[string]*AccessIPStat{}
	pathCounts := map[string]*AccessPathStat{}

	for _, line := range strings.Split(raw, "\n") {
		m := combinedLogRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 4 {
			continue
		}
		ip, reqPath := m[1], m[2]
		code, err := strconv.Atoi(m[3])
		if err != nil {
			continue
		}
		res.TotalRequests++
		isErr := code >= 400
		switch {
		case code >= 200 && code < 300:
			res.Status2xx++
		case code >= 300 && code < 400:
			res.Status3xx++
		case code >= 400 && code < 500:
			res.Status4xx++
		case code >= 500:
			res.Status5xx++
		}
		st := ipCounts[ip]
		if st == nil {
			st = &AccessIPStat{IP: ip}
			ipCounts[ip] = st
		}
		st.Requests++
		if isErr {
			st.Errors++
		}
		ps := pathCounts[reqPath]
		if ps == nil {
			ps = &AccessPathStat{Path: reqPath}
			pathCounts[reqPath] = ps
		}
		ps.Requests++
		if isErr {
			ps.Errors++
		}
	}
	res.UniqueIPs = len(ipCounts)
	for _, v := range ipCounts {
		res.TopIPs = append(res.TopIPs, *v)
	}
	sort.Slice(res.TopIPs, func(i, j int) bool {
		if res.TopIPs[i].Errors != res.TopIPs[j].Errors {
			return res.TopIPs[i].Errors > res.TopIPs[j].Errors
		}
		return res.TopIPs[i].Requests > res.TopIPs[j].Requests
	})
	if len(res.TopIPs) > topN {
		res.TopIPs = res.TopIPs[:topN]
	}

	for _, v := range pathCounts {
		res.TopPaths = append(res.TopPaths, *v)
	}
	sort.Slice(res.TopPaths, func(i, j int) bool {
		return res.TopPaths[i].Requests > res.TopPaths[j].Requests
	})
	if len(res.TopPaths) > topN {
		res.TopPaths = res.TopPaths[:topN]
	}
	return res
}
