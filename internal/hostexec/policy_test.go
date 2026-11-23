package hostexec

import "testing"

func TestReadOnlyAllowsDiagnostics(t *testing.T) {
	for _, command := range []string{
		"df -h", "free -m", "uptime", "ps aux --sort=-%cpu | head -n 15", "top -bn1 | head -20",
		"systemctl status nginx", "systemctl --failed", "journalctl -u nginx -n 100 --no-pager",
		"tail -n 200 /var/log/messages", "ss -lntp", "docker ps -a", "docker logs --tail 100 web",
		"docker inspect -f '{{.State.Status}}' web", "dmesg -T | tail -50", "ip addr", "cat /proc/loadavg",
		"grep -i error /var/log/nginx/error.log | tail -n 20", "rpm -qa | grep nginx", "ping -c 3 8.8.8.8",
		"curl -sI http://127.0.0.1", "find /var/log -name '*.log' -size +100M",
	} {
		if !ReadOnly(command) {
			t.Errorf("expected read-only: %q", command)
		}
	}
}

func TestReadOnlyRejectsMutationsAndSecrets(t *testing.T) {
	for _, command := range []string{
		"rm -rf /tmp/x", "systemctl restart nginx", "df -h; reboot", "echo hi > /etc/motd", "cat /etc/shadow",
		"tail -f /var/log/messages", "journalctl --vacuum-size=10M", "docker rm web", "docker logs -f web",
		"find / -name x -delete", "curl -o /tmp/x http://a", "yum install nginx", "sudo df", "kill -9 1",
		"ip route add default via 1.1.1.1", "iptables -F", "sysctl -w vm.swappiness=1", "cat ~/.ssh/id_rsa",
		"df $(whoami)", "dmesg -c", "crontab -r", "awk 'BEGIN{system(\"id\")}'", "cat /etc/server-panel.env",
		"ls && reboot", "nginx -s stop",
	} {
		if ReadOnly(command) {
			t.Errorf("expected confirmation for: %q", command)
		}
	}
}

func TestParseMarker(t *testing.T) {
	output, code, ok := parse("line1\nline2\n__AIX_abc__3\n", "abc")
	if !ok || code != 3 || output != "line1\nline2" {
		t.Fatalf("parse = %q %d %v", output, code, ok)
	}
	echoed := "$ stty -echo; printf '\n__%s_%s__\n' AIB abc; ( ls\n) 2>&1; printf '\n__%s_%s__%d\n' AIX abc \"$?\"\n__AIB_abc__\nfile\n__AIX_abc__0\n"
	output, code, ok = parse(stripPrompt(echoed, "abc"), "abc")
	if !ok || code != 0 || output != "file" {
		t.Fatalf("agent parse = %q %d %v", output, code, ok)
	}
}

func TestReadOnlyRejectsArgumentLevelMutations(t *testing.T) {
	for _, command := range []string{
		"sort -o /etc/passwd /dev/null", "sort -uo /etc/passwd /dev/null", "uniq /dev/null /etc/passwd",
		"yum history undo 5", "dnf history rollback 3", "yum list -y", "php -v -r 'system(\"id\")'",
		"rpm -q --eval '%(id)' bash", "rpm -qa --define 'x 1'", "date -s '2020-01-01'", "date -us '2020-01-01'",
		"hostname evil", "hostname -f evil", "hostnamectl set-hostname x", "timedatectl set-ntp false",
		"mount -l /dev/sdb /mnt", "swapon /dev/sdb", "ss -K dst 1.2.3.4", "sar -o /etc/passwd 1 1",
		"tree -o /etc/passwd /", "curl -o/tmp/x http://a", "curl -sSo /tmp/x http://a", "curl -sd @/root/x http://a",
		"curl -K /tmp/cfg http://a", "curl http://169.254.169.254/latest/meta-data/", "curl http://metadata.tencentyun.com/latest/meta-data/",
		"curl file:///etc/hosts", "curl --output=/tmp/x http://a", "java -version -jar /tmp/x.jar", "nginx -t -s stop",
		"dpkg -l -i x.deb", "cat /proc/1/environ", "cat /root/.bash_history", "iptables -L --flush", "file -C -m /tmp/x",
	} {
		if ReadOnly(command) {
			t.Errorf("expected confirmation for: %q", command)
		}
	}
	for _, command := range []string{
		"du -sh /var/* | sort -rh | head", "sort -k2 -nr /tmp/x", "uniq -c /tmp/x", "yum history", "yum history list",
		"date", "date '+%F %T'", "hostname -I", "mount", "ss -lntp", "curl -fsSL -m 5 https://example.com",
		"curl -sS -w '%{http_code}' http://127.0.0.1", "php -v", "java -version", "nginx -t", "dpkg -l nginx",
	} {
		if !ReadOnly(command) {
			t.Errorf("expected read-only: %q", command)
		}
	}
}

// The diagnostics a model actually writes: sequences, quoted alternations,
// stderr discarded, awk filters. They must run without a confirmation.
func TestReadOnlyAllowsModelStyleDiagnostics(t *testing.T) {
	for _, command := range []string{
		`ps -eo pid,ppid,user,etime,pcpu,pmem,args --sort=-pcpu | head -n 15; echo '--- yum/lynis children ---'; ps -ef | grep -E 'yum|lynis|rpm' | grep -v grep`,
		`tail -n 25 /var/log/yum.log 2>/dev/null; echo '--- mem top ---'; ps -eo pid,user,pmem,rss,comm --sort=-rss | head -n 12`,
		`echo '=== top CPU ==='; ps -eo pid,ppid,user,pcpu,pmem,rss,etime,comm --sort=-pcpu | head -n 15; echo '=== free ==='; free -m; grep -E '^(MemTotal|MemFree|Slab)' /proc/meminfo; cat /proc/loadavg; vmstat 1 3`,
		`nproc; tr '\0' '\n' < /proc/15775/cmdline | grep -A1 -E '^-m$|^-smp$'; top -bn2 -d2 | head -20`,
		`awk '/^VmSwap:/{if($2>20000)print $2" kB"}' /proc/1/status`,
		`df -h && df -i 2>&1 | head`, `systemctl status nginx || journalctl -u nginx -n 50 --no-pager`,
		`sed -n '1,50p' /var/log/messages`, `du -sh /var/log/* 2>/dev/null | sort -rh | head -20`,
		`ls -la /root &>/dev/null`, `awk -F: '{print $1}' /etc/group`, `virsh list --all 2>/dev/null; virsh dominfo vm1`,
	} {
		if !ReadOnly(command) {
			t.Errorf("expected read-only: %q", command)
		}
	}
	for _, command := range []string{
		`ls; rm -rf /tmp/x`, `ps aux 2>/tmp/x`, `ps aux >> /tmp/x`, `cat /etc/hosts | tee /tmp/x`,
		`echo $(id)`, "echo `id`", `echo "$HOME"`, `ls ${HOME}`, `sleep 100 &`, `(reboot)`, `{ reboot; }`,
		`cat <<EOF`, `diff <(ls) <(ls /)`, `ls |& tee x`, `awk '{print > "/tmp/x"}' /etc/hosts`,
		`awk '{print | "sh"}' /etc/hosts`, `awk 'BEGIN{while(("id"|getline l)>0)print l}'`, `sed -i 's/a/b/' /etc/hosts`,
		`sed -n '1w /tmp/x' /etc/hosts`, `sed 's/a/b/e' /etc/hosts`, `for f in /proc/*/status; do cat $f; done`,
		`ls;; ls`, `virsh destroy vm1`, `virsh dumpxml vm1`, `ls 'unterminated`, `x=1 ls`, `ls \`,
	} {
		if ReadOnly(command) {
			t.Errorf("expected confirmation for: %q", command)
		}
	}
}

// Acceptance 2026-11-23 (bug 43): plain diagnostic reads an AI runs while
// diagnosing a clock or certificate must not wait for a confirmation.
func TestReadOnlyDiagnosticReads(t *testing.T) {
	for _, command := range []string{
		"date -Ins",
		"date +%s",
		"date -u -R",
		"date -d '2026-11-10' +%s",
		"date -Ins; timedatectl show -p NTPSynchronized -p NTPService -p Timezone 2>/dev/null; systemctl is-active chronyd 2>/dev/null",
		"openssl x509 -enddate -noout -in /etc/ssl/certs/shop.pem",
		"openssl x509 -noout -dates -subject -in /etc/letsencrypt/live/shop/fullchain.pem",
		"Get-Date -Format o; w32tm /query /status; w32tm /query /peers",
		"w32tm /tz",
	} {
		if !ReadOnly(command) {
			t.Errorf("%q should be read-only", command)
		}
	}
	for _, command := range []string{
		"date -s '2026-01-01'",
		"date --set=2026-01-01",
		"date 112312002026",
		"date -us 10:00",
		"openssl x509 -in /etc/ssl/private/site.pem -noout",
		"openssl x509 -in /etc/ssl/site-key.pem -noout",
		"openssl x509 -in cert.pem",
		"cat /etc/ssl/certs/shop.pem",
		"openssl x509 -noout -in a.pem; cat b.pem",
		"w32tm /resync",
		"w32tm /config /syncfromflags:manual",
	} {
		if ReadOnly(command) {
			t.Errorf("%q must need a confirmation", command)
		}
	}
}
