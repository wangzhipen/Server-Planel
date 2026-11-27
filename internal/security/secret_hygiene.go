package security

import (
	"strings"
	"time"
)

// Secret & Credential Hygiene Scanner (P1-2): checks for overly permissive
// private keys (mode wider than 600) and world-readable .env files in common
// web/app directories. Strictly reports metadata (path + octal mode + risk)
// and NEVER reads or returns any secret file contents.

type SecretHygieneFinding struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Kind     string `json:"kind"`     // private_key | env_file
	Severity string `json:"severity"` // high | medium
	NoteZh   string `json:"noteZh"`
	NoteEn   string `json:"noteEn"`
}

type SecretHygieneReport struct {
	HostID    string                 `json:"hostId"`
	CheckedAt time.Time              `json:"checkedAt"`
	Findings  []SecretHygieneFinding `json:"findings"`
}

// BuildSecretHygieneCommand returns a bounded, read-only find command that
// emits "<kind>\t<octal_mode>\t<path>" without reading file contents.
func BuildSecretHygieneCommand() string {
	return `sh -c '
for d in /root/.ssh /home/*/.ssh /etc/ssl/private; do
  [ -d "$d" ] && find "$d" -maxdepth 2 -type f \( -name "id_rsa" -o -name "id_ed25519" -o -name "*.key" -o -name "*.pem" \) -perm /077 -printf "private_key\t%m\t%p\n" 2>/dev/null
done
for d in /var/www /www /srv /opt; do
  [ -d "$d" ] && find "$d" -maxdepth 4 -type f -name ".env*" -perm /004 -printf "env_file\t%m\t%p\n" 2>/dev/null
done
' | head -n 100`
}

// ParseSecretHygieneOutput parses the read-only find output into findings.
func ParseSecretHygieneOutput(hostID, output string) SecretHygieneReport {
	rep := SecretHygieneReport{
		HostID:    hostID,
		CheckedAt: time.Now().UTC(),
		Findings:  []SecretHygieneFinding{},
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		kind, mode, p := parts[0], parts[1], parts[2]
		switch kind {
		case "private_key":
			// Debian/Ubuntu standard snakeoil TLS key is root:ssl-cert 0640 by design.
			if p == "/etc/ssl/private/ssl-cert-snakeoil.key" && (mode == "640" || mode == "0640") {
				continue
			}
			rep.Findings = append(rep.Findings, SecretHygieneFinding{
				Path: p, Mode: mode, Kind: kind, Severity: "high",
				NoteZh: "私钥文件权限过宽（" + mode + "），建议立即执行 chmod 600 收紧权限。",
				NoteEn: "Private key permissions too broad (" + mode + "); tighten with chmod 600.",
			})
		case "env_file":
			rep.Findings = append(rep.Findings, SecretHygieneFinding{
				Path: p, Mode: mode, Kind: kind, Severity: "medium",
				NoteZh: ".env 配置文件对其他用户可读（" + mode + "），请确认不在公网 Web 根目录并收敛权限为 600。",
				NoteEn: ".env file is world-readable (" + mode + "); ensure it is outside webroot and chmod 600.",
			})
		}
	}
	return rep
}
