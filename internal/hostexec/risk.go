package hostexec

import (
	"regexp"
	"strings"
)

// Risk levels shared with the AI tools and the confirmation card:
// L1 runs without asking, L2 changes the host and needs a confirmation,
// L3 can destroy data or cut off access and needs an explicit second
// confirmation.
const (
	RiskRead        = "L1"
	RiskChange      = "L2"
	RiskDestructive = "L3"
)

// destructivePatterns match commands whose effect is hard or impossible to
// undo: deleting trees, wiping disks or tables, killing access to the host.
var destructivePatterns = []*regexp.Regexp{
	// Any rm, unlink or find -delete: the file is gone, with no recycle bin
	// to bring it back (a single-file rm was L2 while the file manager's
	// recoverable delete was L3, O5 in acceptance, r390).
	regexp.MustCompile(`(^|[;&|\s])(rm|unlink)\s+\S`),
	regexp.MustCompile(`(^|[;&|\s])find\s.*\s-delete\b`),
	regexp.MustCompile(`(^|[;&|\s])(mkfs(\.\w+)?|wipefs|shred|fdisk|sfdisk|parted|gdisk|blkdiscard)\b`),
	regexp.MustCompile(`(^|[;&|\s])dd\s+.*\bof=/dev/`),
	regexp.MustCompile(`>\s*/dev/(sd|vd|nvme|xvd|hd)[a-z0-9]*`),
	regexp.MustCompile(`(^|[;&|\s])(shutdown|poweroff|halt|reboot|init\s+[06])\b`),
	regexp.MustCompile(`(^|[;&|\s])systemctl\s+(poweroff|reboot|halt|kexec)\b`),
	regexp.MustCompile(`(^|[;&|\s])(userdel|deluser|groupdel|passwd\s+-d|chpasswd)\b`),
	regexp.MustCompile(`(^|[;&|\s])(iptables|ip6tables)\s+(-F|--flush|-X|-P\s+\w+\s+DROP)`),
	regexp.MustCompile(`(^|[;&|\s])(nft\s+flush|ufw\s+(reset|deny|enable))`),
	regexp.MustCompile(`(^|[;&|\s])chmod\s+(-R\s+)?[0-7]*\s+/(\s|$)`),
	regexp.MustCompile(`(^|[;&|\s])chown\s+-R\s+\S+\s+/(\s|$)`),
	regexp.MustCompile(`(?i)\b(drop\s+(database|schema|table)|truncate\s+table|flushall|flushdb)\b`),
	regexp.MustCompile(`(^|[;&|\s])docker\s+(system\s+prune|volume\s+(rm|prune)|rm\s+-f)`),
	regexp.MustCompile(`(^|[;&|\s])(crontab\s+-r|history\s+-c)\b`),
	regexp.MustCompile(`:\(\)\s*\{\s*:\|:&\s*\};:`),
	regexp.MustCompile(`(^|[;&|\s])(curl|wget)\b[^|]*\|\s*(ba|z)?sh\b`),
	regexp.MustCompile(`>\s*/etc/(passwd|shadow|sudoers|fstab|ssh/sshd_config)\b`),
}

// CommandRisk grades a shell command for the confirmation flow. Read-only
// diagnostics are L1, destructive commands L3 and everything else L2.
func CommandRisk(command string) string {
	command = strings.TrimSpace(command)
	if ReadOnly(command) {
		return RiskRead
	}
	if Destructive(command) {
		return RiskDestructive
	}
	return RiskChange
}

// Destructive reports whether command matches a known destructive pattern.
func Destructive(command string) bool {
	for _, pattern := range destructivePatterns {
		if pattern.MatchString(command) {
			return true
		}
	}
	return false
}
