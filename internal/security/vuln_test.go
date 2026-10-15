package security

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestParseVulnReportDnf(t *testing.T) {
	output := strings.Join([]string{
		"OS\talinux\t3\tAlibaba Cloud Linux 3 (Soaring Falcon)",
		"KR\t5.10.134-16.3.al8.x86_64",
		"PM\tdnf",
		"A\tALINUX3-SA-2024:0123 Important/Sec. openssl-libs-1:1.1.1k-12.al8.x86_64",
		"A\tALINUX3-SA-2024:0123 Important/Sec. openssl-1:1.1.1k-12.al8.x86_64",
		"A\tALINUX3-SA-2024:0200 Moderate/Sec.  curl-7.61.1-34.al8.x86_64",
		"A\tALINUX3-SA-2024:0200 Moderate/Sec.  curl-7.61.1-34.al8.x86_64",
		"A\tFEDORA-2024-1a2b3c4d5e security Critical glibc-2.39-5.fc40.x86_64 2024-05-01 10:00:00",
		"A\tLast metadata expiration check: 0:01:02 ago",
		"U\topenssl-libs.x86_64\t1:1.1.1k-12.al8\talinux3-updates",
		"U\tvim-minimal.x86_64\t2:8.0.1763-19.al8\talinux3-os",
		"KL\tkernel-5.10.134-17.2.al8.x86_64",
		"__END__",
	}, "\n")
	report, ok := parseVulnReport(output)
	if !ok || report.PackageManager != "dnf" || len(report.Advisories) != 4 || !report.SecurityData {
		t.Fatalf("report=%+v", report)
	}
	if report.Advisories[3].Severity != "critical" || report.Advisories[3].Package != "glibc-2.39-5.fc40.x86_64" {
		t.Fatalf("dnf5 line: %+v", report.Advisories[3])
	}
	if !report.Updates[0].Security || report.Updates[1].Security {
		t.Fatalf("updates=%+v", report.Updates)
	}
	keys := map[string]bool{}
	for _, finding := range report.Findings {
		keys[finding.Key] = true
	}
	if !keys["vuln.reboot"] || keys["vuln.updates"] || keys["vuln.eol"] {
		t.Fatalf("findings=%+v", report.Findings)
	}
	events := vulnEvents("h1", report)
	// Advisories are grouped into one event per severity level.
	bySeverity := map[Severity]Event{}
	for _, event := range events {
		if event.Rule == "vuln.advisory" {
			if _, dup := bySeverity[event.Severity]; dup {
				t.Fatalf("one event per severity: %+v", events)
			}
			bySeverity[event.Severity] = event
		}
		if event.Evidence["method"] == "" {
			t.Fatalf("every finding must say how it was detected: %+v", event)
		}
	}
	high := bySeverity[High]
	if high.Fingerprint != "vuln|h1|advisories|high" || !strings.Contains(high.Detail, "ALINUX3-SA-2024:0123") || !strings.Contains(high.Detail, "未做利用验证") || high.Evidence["advisories"] != "1" {
		t.Fatalf("high advisories=%+v", high)
	}
	if !strings.Contains(bySeverity[Critical].Detail, "FEDORA-2024-1a2b3c4d5e") {
		t.Fatalf("critical advisories=%+v", bySeverity[Critical])
	}
}

func TestParseVulnReportEOLAndApt(t *testing.T) {
	centos, ok := parseVulnReport("OS\tcentos\t7\tCentOS Linux 7 (Core)\nKR\t3.10.0-1160.el7.x86_64\nPM\tyum\nU\tbash.x86_64\t4.2.46-35.el7_9\tupdates\nKL\tkernel-3.10.0-1160.el7.x86_64\n__END__\n")
	if !ok {
		t.Fatal("not parsed")
	}
	keys := map[string]string{}
	for _, finding := range centos.Findings {
		keys[finding.Key] = finding.Method
	}
	// CentOS publishes no advisories: version matching only, and the end of support is reported.
	if keys["vuln.eol"] != MethodVersion || keys["vuln.updates"] != MethodVersion || keys["vuln.reboot"] != "" || centos.SecurityData {
		t.Fatalf("findings=%+v", centos.Findings)
	}
	apt, _ := parseVulnReport(strings.Join([]string{"OS\tubuntu\t22.04\tUbuntu 22.04.4 LTS", "KR\t5.15.0-100-generic", "PM\tapt",
		"AP\tInst libssl3 [3.0.2-0ubuntu1.14] (3.0.2-0ubuntu1.15 Ubuntu:22.04/jammy-updates, Ubuntu:22.04/jammy-security [amd64])",
		"AP\tInst tzdata [2024a-0ubuntu0.22.04] (2024a-0ubuntu0.22.04.1 Ubuntu:22.04/jammy-updates [all])",
		"RB\t1", "__END__"}, "\n"))
	if len(apt.Updates) != 2 || !apt.Updates[0].Security || apt.Updates[1].Security || apt.Updates[0].Current != "3.0.2-0ubuntu1.14" || !apt.RebootRequired {
		t.Fatalf("apt=%+v", apt)
	}
	methods := map[string]string{}
	for _, finding := range apt.Findings {
		methods[finding.Key] = finding.Method
	}
	if methods["vuln.security-repo"] != MethodRepo || methods["vuln.reboot"] != MethodConfig {
		t.Fatalf("findings=%+v", apt.Findings)
	}
	if _, ok := parseVulnReport("OS\tcentos\t7\n"); ok {
		t.Fatal("a truncated run must not count as a result")
	}
}

func TestVulnJobAndPatchFlow(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	service.Hosts = func(context.Context) []HostRef { return []HostRef{{ID: "h1", Mode: "agent", Enabled: true}} }
	files := map[string]string{}
	longest := 0
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		longest = max(longest, len(script))
		if match := uploadChunk.FindStringSubmatch(script); match != nil {
			if match[2] == ">" {
				files[match[3]] = ""
			}
			files[match[3]] += match[1]
			return "__OK__\n", 0, nil
		}
		if match := uploadDone.FindStringSubmatch(script); match != nil {
			data, _ := base64.StdEncoding.DecodeString(files[match[1]+".part"])
			files[match[1]] = string(data)
			sum := sha256.Sum256(data)
			return hex.EncodeToString(sum[:]) + "\n", 0, nil
		}
		if strings.Contains(payloadNoT(script), "__STARTED__") {
			return "__STARTED__\n", 0, nil
		}
		return "", 1, nil
	}
	job, err := service.StartScan(ctx, "h1", "vuln", "", "admin")
	if err != nil || job.Tool != "vuln" {
		t.Fatalf("job=%+v err=%v", job, err)
	}
	if longest > 3800 {
		t.Fatalf("a command of %d bytes", longest)
	}
	if script, _ := startJobScript(job.ID, vulnJobBody); len(script) > 3800 {
		uploaded := files[workDir+"/"+job.ID+".body"]
		if !strings.HasSuffix(uploaded, vulnJobBody) || !strings.HasPrefix(uploaded, "D="+workDir+"\nJ="+job.ID+"\n") {
			t.Fatalf("a large body must be uploaded intact first: %d bytes", len(uploaded))
		}
	}
	if script, _ := startJobScript("sec-0123456789abcdef01234567", patchJobBody); len(script) > 3800 {
		t.Logf("patch body is uploaded (%d bytes inline)", len(script))
	}
}
