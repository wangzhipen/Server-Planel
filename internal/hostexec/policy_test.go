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
