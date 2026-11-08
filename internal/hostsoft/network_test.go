package hostsoft

import (
	"context"
	"testing"
)

const iptablesSample = `Chain INPUT (policy DROP 120 packets, 7200 bytes)
    pkts      bytes target     prot opt in     out     source               destination
  904521 812345678 ACCEPT     all  --  lo     *       0.0.0.0/0            0.0.0.0/0
    5120   307200 ACCEPT     tcp  --  *      *       0.0.0.0/0            0.0.0.0/0            tcp dpt:22
       0        0 ACCEPT     tcp  --  *      *       10.0.0.0/8           0.0.0.0/0            tcp dpt:3306

Chain FORWARD (policy ACCEPT 0 packets, 0 bytes)
    pkts      bytes target     prot opt in     out     source               destination

Chain DOCKER (1 references)
    pkts      bytes target     prot opt in     out     source               destination
      12      720 ACCEPT     tcp  --  !docker0 docker0  0.0.0.0/0            172.17.0.2           tcp dpt:80
`

func TestParseIptables(t *testing.T) {
	hits, policies := parseIptables("iptables", iptablesSample)
	if len(policies) != 2 || policies[0].Policy != "DROP" || policies[0].Packets != 120 {
		t.Fatalf("policies = %+v", policies)
	}
	if len(hits) != 4 {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Packets != 904521 || hits[0].Match != "in lo" || hits[0].Proto != "" {
		t.Fatalf("loopback = %+v", hits[0])
	}
	if hits[1].Proto != "tcp" || hits[1].Match != "tcp dpt:22" || hits[1].From != "0.0.0.0/0" {
		t.Fatalf("ssh = %+v", hits[1])
	}
	if hits[2].From != "10.0.0.0/8" {
		t.Fatalf("mysql = %+v", hits[2])
	}
	if hits[3].Chain != "DOCKER" || hits[3].Match != "out docker0 in !docker0 tcp dpt:80" {
		t.Fatalf("docker = %+v", hits[3])
	}
}

func TestParseNft(t *testing.T) {
	hits := parseNft("3:\tchain filter_INPUT {\n9:\t\ttcp dport 22 ct state new counter packets 51 bytes 3060 accept\n12:\t\tcounter packets 7 bytes 420 drop\n")
	if len(hits) != 2 || hits[0].Chain != "filter_INPUT" || hits[0].Target != "accept" || hits[0].Match != "tcp dport 22 ct state new" || hits[1].Packets != 7 {
		t.Fatalf("hits = %+v", hits)
	}
}

func TestParseSpeedLine(t *testing.T) {
	result, ok := parseSpeedLine("1762588800\thttps://example.com/f\t52428800\t4.2\t12483047.6\t206\t")
	if !ok || result.Bytes != 52428800 || result.Status != 206 || result.BytesPerSec < 12e6 {
		t.Fatalf("result = %+v", result)
	}
	if _, ok := parseSpeedLine("junk"); ok {
		t.Fatal("junk parsed")
	}
}

func TestDNSCompareRejectsBadInput(t *testing.T) {
	if _, err := DNSCompare(context.Background(), "bad name;", "A"); err == nil {
		t.Fatal("bad name accepted")
	}
	if _, err := DNSCompare(context.Background(), "example.com", "SRV"); err == nil {
		t.Fatal("bad type accepted")
	}
	if (&Service{}).validSpeedURL("https://mirrors.aliyun.com/ubuntu-releases/24.04/ubuntu.iso") != true || (&Service{}).validSpeedURL("https://x.com/'; rm") {
		t.Fatal("speed url check")
	}
}

func TestMarkerNeedsLineStart(t *testing.T) {
	echoed := "command -v ps >/dev/null 2>&1 || { echo \"__UNSUPPORTED__ no ps\"; exit 0; }\n   1   0 root 0.0 0.1 systemd /sbin/init"
	if _, found := marker(echoed, "__UNSUPPORTED__"); found {
		t.Fatal("echoed script line taken as a marker")
	}
	if reason, found := marker("noise\n__FAILED__ disk full\n", "__FAILED__"); !found || reason != "disk full" {
		t.Fatalf("reason = %q", reason)
	}
}
