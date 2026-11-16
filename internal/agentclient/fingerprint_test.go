package agentclient

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		local := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func stateOf(t *testing.T, f *Fingerprinter) map[string]map[string]string {
	t.Helper()
	out := map[string]map[string]string{}
	for _, item := range f.Items() {
		if item.Category != FingerprintCategory || item.Key == "sessions" || item.Key == "collected_at" {
			continue
		}
		values := map[string]string{}
		if err := json.Unmarshal([]byte(item.Value), &values); err != nil {
			t.Fatalf("%s: %v", item.Key, err)
		}
		out[item.Key] = values
	}
	return out
}

func TestFingerprintNeverOpensSecretsAndHashesWatchedFiles(t *testing.T) {
	root := t.TempDir()
	key := "AAAAC3NzaC1lZDI1NTE5AAAAIJ9yZ7aQx1b8m3vQm0bqkq0b2m7c1u0r2C6m8i8k0aQ7"
	fixture(t, root, map[string]string{
		"/etc/ssh/sshd_config":               "PermitRootLogin no\n",
		"/etc/ssh/ssh_host_ed25519_key":      "-----BEGIN OPENSSH PRIVATE KEY-----\n",
		"/etc/ssh/sshd_config.d/10.conf":     "PasswordAuthentication no\n",
		"/etc/shadow":                        "root:$6$secret:19000::::::\n",
		"/etc/nginx/nginx.conf":              "events {}\n",
		"/etc/nginx/ssl/site.key":            "-----BEGIN PRIVATE KEY-----\n",
		"/etc/server-panel-agent/watch.list": "+/etc/shadow\n+/etc/ssh\n-/etc/hosts\n",
		"/etc/passwd":                        "root:x:0:0:root:/root:/bin/bash\nbin:x:2:2:bin:/bin:/usr/sbin/nologin\nann:x:1000:1000::/home/ann:/bin/bash\n",
		"/etc/group":                         "sudo:x:27:ann\n",
		"/home/ann/.ssh/authorized_keys":     "from=\"10.0.0.1\" ssh-ed25519 " + key + " ann@laptop\n",
		"/home/ann/.ssh/id_ed25519":          "-----BEGIN OPENSSH PRIVATE KEY-----\n",
		"/etc/crontab":                       "0 1 * * * root true\n",
		"/etc/cron.d/backup":                 "5 2 * * * root true\n",
		"/proc/net/tcp":                      "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n   0: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1234 1 0\n   1: 0100007F:8000 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1235 1 0\n   2: 0100007F:0050 0200007F:9000 01 00000000:00000000 00:00000000 00000000     0        0 1236 1 0\n",
	})
	opened := []string{}
	f := &Fingerprinter{Root: root, Open: func(name string) (io.ReadCloser, error) {
		opened = append(opened, filepath.ToSlash(name))
		return os.Open(name)
	}, Run: func(command string, args ...string) (string, error) {
		switch command {
		case "systemctl":
			if args[0] == "list-unit-files" {
				return "ssh.service enabled enabled\nnginx.service enabled enabled\n", nil
			}
			return "ssh.service loaded active running OpenSSH\n", nil
		case "iptables-save":
			return "# Generated\n*filter\n:INPUT ACCEPT [10:200]\n-A INPUT -p tcp --dport 22 -j ACCEPT\n[5:100] -A INPUT -p tcp --dport 80 -j ACCEPT\nCOMMIT\n", nil
		case "docker":
			return "web|nginx:1.27|0.0.0.0:80->80/tcp\n", nil
		case "who":
			return "ann      pts/0        2026-11-16 09:00 (203.0.113.9)\n", nil
		}
		return "", os.ErrNotExist
	}}
	state := stateOf(t, f)
	for _, path := range opened {
		inside := strings.TrimPrefix(path, filepath.ToSlash(root))
		for _, secret := range []string{"/etc/shadow", "ssh_host_ed25519_key", "site.key", "/id_ed25519"} {
			if strings.HasSuffix(inside, secret) {
				t.Fatalf("opened a secret: %s", inside)
			}
		}
	}
	if len(opened) < 5 {
		t.Fatalf("opened only %v", opened)
	}
	config := state["config"]
	if _, ok := config["/etc/ssh/sshd_config"]; !ok {
		t.Fatalf("sshd_config not watched: %v", config)
	}
	if _, ok := config["/etc/ssh/sshd_config.d/10.conf"]; !ok {
		t.Fatalf("sshd_config.d not watched: %v", config)
	}
	for name := range config {
		if neverRead(name) {
			t.Fatalf("secret listed: %s", name)
		}
	}
	if fields := strings.Fields(config["/etc/nginx/nginx.conf"]); len(fields) != 3 || len(fields[0]) != 16 || fields[1] != "10" {
		t.Fatalf("nginx.conf entry: %q", config["/etc/nginx/nginx.conf"])
	}
	if got := state["listen"]; len(got) != 1 || !hasKey(got, "tcp:0.0.0.0:22") {
		t.Fatalf("listen = %v (want only port 22: 32768 is ephemeral, 80 is a connection)", got)
	}
	if state["unit"]["ssh.service"] != "enabled running" || state["unit"]["nginx.service"] != "enabled" {
		t.Fatalf("units = %v", state["unit"])
	}
	if !strings.HasSuffix(state["firewall"]["iptables"], " rules:2") {
		t.Fatalf("firewall = %v", state["firewall"])
	}
	if state["container"]["web"] != "nginx:1.27 0.0.0.0:80->80/tcp" {
		t.Fatalf("containers = %v", state["container"])
	}
	accounts := state["account"]
	if accounts["user:ann"] == "" || accounts["user:root"] == "" || accounts["user:bin"] != "" || accounts["sudo:ann"] != "sudo" {
		t.Fatalf("accounts = %v", accounts)
	}
	keys := 0
	for name := range accounts {
		if strings.HasPrefix(name, "key:ann:SHA256:") {
			keys++
		}
	}
	if keys != 1 {
		t.Fatalf("authorized key not fingerprinted: %v", accounts)
	}
	if len(state["cron"]) != 2 {
		t.Fatalf("cron = %v", state["cron"])
	}
}

func TestFingerprintFirewallIgnoresCountersAndIsCachedTenMinutes(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	counter := 1
	runs := 0
	f := &Fingerprinter{Root: t.TempDir(), Now: func() time.Time { return now }, Run: func(command string, args ...string) (string, error) {
		if command != "iptables-save" {
			return "", os.ErrNotExist
		}
		runs++
		counter++
		return ":INPUT ACCEPT [" + strings.Repeat("9", counter) + ":1]\n-A INPUT -j ACCEPT\n", nil
	}}
	first := stateOf(t, f)["firewall"]["iptables"]
	stateOf(t, f)
	if runs != 1 {
		t.Fatalf("read %d times within ten minutes", runs)
	}
	now = now.Add(FingerprintEvery)
	if second := stateOf(t, f)["firewall"]["iptables"]; second != first || runs != 2 {
		t.Fatalf("counters changed the hash: %s vs %s (runs %d)", first, second, runs)
	}
}

func TestDecodeSocket(t *testing.T) {
	if address, port := decodeSocket("0100007F:0016"); address != "127.0.0.1" || port != 22 {
		t.Fatalf("ipv4 = %s %d", address, port)
	}
	if address, port := decodeSocket("00000000000000000000000000000000:01BB"); address != "[::]" || port != 443 {
		t.Fatalf("ipv6 any = %s %d", address, port)
	}
	if _, port := decodeSocket("zz:01"); port != 0 {
		t.Fatal("bad input decoded")
	}
}

func hasKey(values map[string]string, key string) bool {
	_, ok := values[key]
	return ok
}
