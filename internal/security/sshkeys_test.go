package security

import (
	"strings"
	"testing"
	"time"
)

func TestParseSSHKeyLines(t *testing.T) {
	output := strings.Join([]string{
		"__SSHD__", "port 22", "__KEYS__",
		"K\troot\t2",
		"P\troot\t256\tSHA256:AbCdEf0123456789xyz\talice@laptop (ED25519)",
		"P\troot\t1024\tSHA256:Weak0123456789abcdef\tno comment (RSA)",
		"P\troot\tx\tSHA256:Broken000000000\tbad (RSA)",
		"P\troot\t2048\tnot-a-fingerprint\tbad (RSA)",
		"__AUTH__",
		"A\t2026-11-08T10:00:00+0800\tpublickey\troot\t10.0.0.9\tSHA256:AbCdEf0123456789xyz",
		"A\t2026-11-08T11:00:00+0800\tpassword\troot\t10.0.0.8\t",
	}, "\n")
	report := parseSSHReport(output)
	if len(report.KeyList) != 2 {
		t.Fatalf("keys=%+v", report.KeyList)
	}
	first, second := report.KeyList[0], report.KeyList[1]
	if first.Type != "ED25519" || first.Comment != "alice@laptop" || first.Bits != 256 || first.Weak {
		t.Fatalf("first=%+v", first)
	}
	if second.Type != "RSA" || second.Comment != "" || !second.Weak {
		t.Fatalf("second=%+v", second)
	}
	if len(report.Logins) != 2 || report.Logins[0].Key != "SHA256:AbCdEf0123456789xyz" || report.Logins[1].Key != "" {
		t.Fatalf("logins=%+v", report.Logins)
	}
	weak := 0
	for _, event := range sshEvents("h1", report) {
		if event.Rule == "ssh.weak_key" {
			weak++
		}
	}
	if weak != 1 {
		t.Fatal("a 1024-bit RSA key must raise one weak key event")
	}
}

func TestBuildSSHKeyAudit(t *testing.T) {
	shared := SSHKey{User: "root", Bits: 256, Fingerprint: "SHA256:shared", Type: "ED25519", Comment: "ops"}
	reports := map[string]SSHReport{
		"h1": {KeyList: []SSHKey{shared, {User: "deploy", Bits: 1024, Fingerprint: "SHA256:old", Type: "RSA", Weak: true}}, Logins: []SSHLogin{{Time: "t1", User: "root", From: "10.0.0.1", Key: "SHA256:shared"}, {Time: "t2", User: "root", From: "10.0.0.2", Key: "SHA256:shared"}}},
		"h2": {KeyList: []SSHKey{{User: "admin", Bits: 256, Fingerprint: "SHA256:shared", Type: "ED25519", Comment: "ops-2"}}},
		"h3": {},
	}
	hosts := []HostRef{{ID: "h2", Name: "web02"}, {ID: "h1", Name: "web01"}, {ID: "h3", Name: "web03"}, {ID: "h4", Name: "web04"}}
	audit := buildSSHKeyAudit(hosts, reports, map[string]time.Time{"h1": time.Unix(1, 0)})
	if len(audit.Keys) != 2 || audit.Keys[0].Fingerprint != "SHA256:old" || !audit.Keys[0].Weak {
		t.Fatalf("weak keys come first: %+v", audit.Keys)
	}
	row := audit.Keys[1]
	if len(row.Placements) != 2 || row.Placements[0].HostName != "web01" || row.Placements[0].LastUsed != "t2" || row.Placements[0].From != "10.0.0.2" || !row.Root || len(row.Comments) != 2 {
		t.Fatalf("shared=%+v", row)
	}
	missing := map[string]bool{}
	for _, host := range audit.Hosts {
		missing[host.HostID] = host.Missing
	}
	if missing["h1"] || missing["h2"] || !missing["h3"] || !missing["h4"] || audit.Hosts[0].HostName != "web01" || audit.Hosts[0].CheckedAt == "" {
		t.Fatalf("hosts=%+v", audit.Hosts)
	}
}
