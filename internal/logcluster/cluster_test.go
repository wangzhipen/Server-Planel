package logcluster

import "testing"

func TestGroupMergesVariableParts(t *testing.T) {
	lines := []string{
		"2026-10-26T01:00:00+08:00 web nginx[123]: connect() failed (111: Connection refused) while connecting to upstream, client: 1.2.3.4, upstream: \"http://127.0.0.1:9000/a\"",
		"2026-10-26T01:00:05+08:00 web nginx[124]: connect() failed (111: Connection refused) while connecting to upstream, client: 5.6.7.8, upstream: \"http://127.0.0.1:9000/b\"",
		"2026-10-26T01:02:00+08:00 web kernel: Out of memory: Killed process 4567 (java)",
		"-- Boot 1234 --",
		"2026-10-26T01:03:00+08:00 web nginx[125]: connect() failed (111: Connection refused) while connecting to upstream, client: 9.9.9.9, upstream: \"http://127.0.0.1:9000/c\"",
	}
	clusters := Group(lines, 10)
	if len(clusters) != 2 {
		t.Fatalf("clusters=%+v", clusters)
	}
	if clusters[0].Count != 3 || clusters[0].First != "2026-10-26T01:00:00+08:00" || clusters[0].Last != "2026-10-26T01:03:00+08:00" {
		t.Fatalf("first=%+v", clusters[0])
	}
	if clusters[1].Count != 1 || clusters[1].Pattern != "web kernel: Out of memory: Killed process <n> (java)" {
		t.Fatalf("second=%+v", clusters[1])
	}
}

func TestPatternSyslogTimestamp(t *testing.T) {
	if got := Pattern("Oct 26 01:00:00 host sshd[99]: Failed password for root from 10.0.0.1 port 2222 ssh2"); got != "host sshd: Failed password for root from <ip> port <n> ssh2" {
		t.Fatalf("got %q", got)
	}
}
