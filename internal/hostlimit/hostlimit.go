// Package hostlimit is the shell preamble for heavy work on a managed host
// (package managers, malware scans, image scans), shared by the security
// center, software management and the app market. A small host must survive
// the work: only one such job runs at a time, it runs at the lowest priority
// inside a memory-capped scope, and it is refused when too little is free.
package hostlimit

import (
	"regexp"
	"strings"
)

// Prefix defines $SPL, the command prefix to run heavy commands with, after
// waiting for the host's other heavy jobs. It exits 5 with __LOWMEM__ when the
// host has under 300 MB available, and 6 with __BUSY__ after three hours of
// waiting. flock keeps the lock until the script ends; a killed job frees it.
// It has no percent signs, so it can pass through fmt, and stays short because
// scripts have to fit in one terminal line. Without root it only lowers the
// priority.
const Prefix = `SPF=/var/lib/server-panel/heavy.lock
if { mkdir -p "${SPF%/*}" && : >>"$SPF"; } 2>/dev/null && command -v flock >/dev/null 2>&1; then exec 9>>"$SPF"; flock -w 10800 9 || { echo "__BUSY__ waited 3 hours for other installs or scans"; exit 6; }; fi
SPA=$(awk '/^MemAvailable/{print int($2/1024)}' /proc/meminfo 2>/dev/null); SPA=${SPA:-999}
[ "$SPA" -lt 300 ] && { echo "__LOWMEM__ under 300 MB of memory is free"; exit 5; }
SPL="nice -n 19"; command -v ionice >/dev/null 2>&1 && SPL="ionice -c3 $SPL"
SPS="systemd-run --scope -q --no-ask-password -p MemoryMax=$((SPA*7/10))M"; $SPS true 2>/dev/null && SPL="$SPS $SPL"
export SPL
`

var packageCommand = regexp.MustCompile(`\b(apt-get|dnf|yum|apk) +(install|update|upgrade|remove|reinstall|add|del|fix|makecache|--setopt=)`)

// Wrap adds Prefix to a script and runs its package manager commands through
// $SPL. Text inside double quotes is a message, and stays as it is.
func Wrap(script string) string {
	lines := strings.Split(script, "\n")
	for index, line := range lines {
		if !packageCommand.MatchString(line) {
			continue
		}
		var out strings.Builder
		last := 0
		for _, match := range packageCommand.FindAllStringIndex(line, -1) {
			out.WriteString(line[last:match[0]])
			if strings.Count(line[:match[0]], `"`)%2 == 0 {
				out.WriteString("$SPL ")
			}
			out.WriteString(line[match[0]:match[1]])
			last = match[1]
		}
		out.WriteString(line[last:])
		lines[index] = out.String()
	}
	return Prefix + strings.Join(lines, "\n")
}

// Message explains a job that ended with one of Prefix's markers, in the words
// shown to the user, or returns "" for any other output.
func Message(output string) string {
	switch {
	case strings.Contains(output, "__LOWMEM__"):
		return "主机可用内存不足 300 MB，为保证主机稳定已跳过，请释放内存后重试 / under 300 MB of memory is free on this host; skipped so the host stays responsive"
	case strings.Contains(output, "__BUSY__"):
		return "等待其它安装或扫描任务超过 3 小时，已放弃 / gave up after waiting 3 hours for other installs or scans on this host"
	}
	return ""
}
