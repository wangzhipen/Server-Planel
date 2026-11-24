package sitessl

import "testing"

func TestAnalyzeAccessLogs(t *testing.T) {
	sample := `
1.2.3.4 - - [24/Nov/2026:10:00:01 +0800] "GET /api/orders?page=1 HTTP/1.1" 200 512 "-" "curl"
1.2.3.4 - - [24/Nov/2026:10:00:02 +0800] "GET /api/orders HTTP/1.1" 502 128 "-" "curl"
9.9.9.9 - - [24/Nov/2026:10:00:03 +0800] "POST /wp-login.php HTTP/1.1" 404 64 "-" "bot"
9.9.9.9 - - [24/Nov/2026:10:00:04 +0800] "POST /wp-login.php HTTP/1.1" 404 64 "-" "bot"
`
	rep := AnalyzeAccessLogs(sample, 5)
	if rep.TotalRequests != 4 || rep.Status2xx != 1 || rep.Status4xx != 2 || rep.Status5xx != 1 || rep.UniqueIPs != 2 {
		t.Fatalf("unexpected analytics: %+v", rep)
	}
	if len(rep.TopIPs) == 0 || rep.TopIPs[0].IP != "9.9.9.9" || rep.TopIPs[0].Errors != 2 {
		t.Fatalf("expected attacker IP 9.9.9.9 ranked first by errors, got %+v", rep.TopIPs)
	}
}
