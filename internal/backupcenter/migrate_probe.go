package backupcenter

import (
	"strconv"
	"strings"
)

// HostFactsScript prints what the move wizard checks on a Linux host: the
// system, free space under / and the restore tools it has.
const HostFactsScript = `if [ -r /etc/os-release ]; then . /etc/os-release; echo "OS ${PRETTY_NAME:-$ID}"; echo "ID ${ID:-} ${ID_LIKE:-}"; fi
df -Pk / 2>/dev/null | awk 'NR==2 {print "FREE " $4}'
for t in tar mysql psql pg_restore; do command -v "$t" >/dev/null 2>&1 && echo "TOOL $t"; done
echo __OK__`

// ParseHostFacts reads HostFactsScript's output.
func ParseHostFacts(output string) HostFacts {
	facts := HostFacts{Tools: []string{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		value = strings.TrimSpace(value)
		switch key {
		case "__OK__":
			facts.Online = true
		case "OS":
			facts.OS = value
		case "ID":
			facts.Family = osFamily(value)
		case "FREE":
			if kb, err := strconv.ParseInt(value, 10, 64); err == nil {
				facts.FreeBytes = kb * 1024
			}
		case "TOOL":
			facts.Tools = append(facts.Tools, value)
		}
	}
	return facts
}

func osFamily(ids string) string {
	for _, id := range strings.Fields(strings.ToLower(ids)) {
		switch id {
		case "debian", "ubuntu":
			return "debian"
		case "rhel", "centos", "fedora", "rocky", "almalinux", "opencloudos", "tencentos", "anolis", "ol", "amzn":
			return "rhel"
		case "suse", "opensuse", "sles":
			return "suse"
		case "alpine", "arch":
			return id
		}
	}
	return ""
}
