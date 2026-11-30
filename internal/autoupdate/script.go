package autoupdate

import (
	"encoding/base64"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

const root = "/var/lib/server-panel/updates"

const rebootCheck = `NEEDS() { [ -f /var/run/reboot-required ] && return 0; command -v needs-restarting >/dev/null 2>&1 && { needs-restarting -r >/dev/null 2>&1; [ $? -eq 1 ] && return 0; }; return 1; }
`

const rebootScript = rebootCheck + `echo; if NEEDS; then echo __REBOOT__; else echo __NO_REBOOT__; fi`

// job is what runs on the host. It prints CHANGED, BROKEN and RB lines into
// the log and leaves its exit code in $d/exit. Versions go into the history
// file of internal/hostsoft, so its rollback offers them.
const job = `d=__DIR__
echo $$ > "$d/pid"; exec > "$d/log" 2>&1; umask 022
S=__SECURITY__
set -f; X=__EXCLUDE__
export DEBIAN_FRONTEND=noninteractive LC_ALL=C PATH="$PATH:/usr/local/sbin:/usr/sbin:/sbin"
` + rebootCheck + `SNAP() { if [ $PM = apt ]; then dpkg-query -W -f='${Package}\t${Version}\n'; else rpm -qa --qf '%{NAME}.%{ARCH}\t%{VERSION}-%{RELEASE}\n'; fi; }
BAD() { command -v systemctl >/dev/null 2>&1 && systemctl list-units --type=service --state=failed --plain --no-legend 2>/dev/null | awk '{print $1}' | sort; }
end() { echo "$1" > "$d/exit.new"; mv "$d/exit.new" "$d/exit"; exit "$1"; }
fail() { echo "FAILED $*"; end 1; }
SKIP() { for x in $X; do case "$1" in $x) return 0;; esac; done; return 1; }
if command -v apt-get >/dev/null 2>&1; then PM=apt; elif command -v dnf >/dev/null 2>&1; then PM=dnf; else PM=yum; fi
free=$(df -Pk /var 2>/dev/null | awk 'NR==2 {print $4}')
[ "${free:-999999}" -ge 512000 ] || fail "/var 可用空间不足 500 MB / less than 500 MB free on /var"
SNAP > "$d/before"; BAD > "$d/bad0"
R=0
if [ $PM = apt ]; then
  A="-o DPkg::Lock::Timeout=600 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o Acquire::Retries=2"
  apt-get $A update -qq || fail "apt-get update 失败 / apt-get update failed"
  apt-get -s --with-new-pkgs upgrade > "$d/sim" 2>/dev/null
  if [ $S = 1 ]; then F='/^Inst / && $3 ~ /^\[/ && /-security/ {print $2}'; else F='/^Inst / && $3 ~ /^\[/ {print $2}'; fi
  L=""; for p in $(awk "$F" "$d/sim"); do SKIP "$p" || L="$L $p"; done
  if [ -n "$L" ]; then
    apt-get -s install --only-upgrade $L > "$d/sim2" 2>&1 || fail "软件包之间有冲突 / the packages conflict"
    for p in $(awk '/^Inst / && $3 ~ /^\[/ {print $2}' "$d/sim2"); do SKIP "$p" && fail "这些更新必须同时升级已排除的 $p / these updates also need the excluded $p"; done
    grep -q '^Remv ' "$d/sim2" && fail "这些更新会删除软件包，请手动升级 / these updates would remove packages; upgrade by hand"
    M=$(apt-mark showauto $L 2>/dev/null)
    apt-get $A -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold install --only-upgrade $L || R=$?
    [ -z "$M" ] || apt-mark auto $M >/dev/null
  fi
else
  O=""; [ $S = 1 ] && O="--security"
  for x in $X; do O="$O --exclude=$x"; done
  $PM -y $O upgrade || R=$?
fi
SNAP > "$d/after"
awk -F '\t' -v at="$(date +%s)" 'NR==FNR {a[$1]=$2; h[$1,$2]=1; next} ($1 in a) && !(($1,$2) in h) && $1 !~ /^gpg-pubkey/ {h[$1,$2]=1; print at"\t"$1"\t"a[$1]"\t"$2}' "$d/before" "$d/after" > "$d/changed"
cat "$d/changed" >> /var/lib/server-panel/package-history.tsv
awk -F '\t' '{print "CHANGED " $2 " " $3 " " $4}' "$d/changed"
[ -s "$d/changed" ] && sleep 20
BAD > "$d/bad1"; comm -13 "$d/bad0" "$d/bad1" | sed 's/^/BROKEN /'
NEEDS && echo RB
[ $R = 0 ] || fail "软件包管理器退出码 $R / the package manager exited with $R"
end 0
`

func launchBody(dir string, policy Policy) string {
	security := "0"
	if policy.SecurityOnly {
		security = "1"
	}
	return strings.NewReplacer("__DIR__", dir, "__SECURITY__", security, "__EXCLUDE__", shellquote.Quote(strings.Join(policy.Exclude, " "))).Replace(job)
}

// launchScript writes the job and starts it detached. Sent twice for one id it
// starts once: the directory is the mark.
func launchScript(id string, policy Policy) string {
	dir := root + "/" + id
	body := launchBody(dir, policy)
	return `[ "$(id -u)" = 0 ] || { echo '__FAILED__ 需要 root 权限 / root is required'; exit 0; }
command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || { echo '__FAILED__ 只支持 apt、dnf 和 yum 主机 / only apt, dnf and yum hosts are supported'; exit 0; }
umask 077; d=` + dir + `
mkdir -p ` + root + `
if [ -f "$d/run.sh" ]; then echo; echo __STARTED__; exit 0; fi
mkdir -p "$d" || { echo '__FAILED__ 无法创建工作目录 / the work folder could not be created'; exit 0; }
find ` + root + ` -mindepth 1 -maxdepth 1 -type d -mtime +30 -exec rm -rf {} + 2>/dev/null
printf %s '` + base64.StdEncoding.EncodeToString([]byte(body)) + `' | base64 -d > "$d/new" && mv "$d/new" "$d/run.sh" || { echo '__FAILED__ 无法写入脚本 / the script could not be written'; exit 0; }
if [ -d /run/systemd/system ] && command -v systemd-run >/dev/null 2>&1 && systemd-run --unit="sp-update-` + id + `" --collect /bin/sh "$d/run.sh" >/dev/null 2>&1; then echo; echo __STARTED__; exit 0; fi
if command -v setsid >/dev/null 2>&1; then setsid sh "$d/run.sh" </dev/null >/dev/null 2>&1 & else nohup sh "$d/run.sh" </dev/null >/dev/null 2>&1 & fi
echo; echo __STARTED__`
}

// pollScript reports a run: __NONE__ when the host has no trace of it,
// __EXIT__ with the log when it ended, __LOST__ when its process is gone.
func pollScript(id string) string {
	return `d=` + root + `/` + id + `
echo; echo __POLL__
if [ ! -f "$d/run.sh" ]; then echo __NONE__; exit 0; fi
if [ ! -f "$d/exit" ] && [ -f "$d/pid" ] && ! grep -q "$d" "/proc/$(cat "$d/pid")/cmdline" 2>/dev/null; then sleep 1; [ -f "$d/exit" ] || { echo __LOST__; exit 0; }; fi
if [ -f "$d/exit" ]; then printf '__EXIT__ '; cat "$d/exit"; grep -aE '^(CHANGED|BROKEN|RB|FAILED)' "$d/log" | tail -n 600; echo __LOG__; tail -n 40 "$d/log" | cut -c1-300; echo __END__; fi`
}

func parseResult(run *Run, output string) {
	run.State = StateDone
	if code, err := strconv.Atoi(lineAfter(output, "__EXIT__")); err != nil || code != 0 {
		run.State = StateFailed
	}
	output = "\n" + strings.ReplaceAll(output, "\r", "")
	if _, rest, ok := strings.Cut(output, "\n__EXIT__"); ok {
		output = rest
	}
	results, logText, _ := strings.Cut(output, "\n__LOG__\n")
	for _, line := range strings.Split(results, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 4 && fields[0] == "CHANGED":
			run.Changes = append(run.Changes, Change{Name: fields[1], From: fields[2], To: fields[3]})
		case len(fields) == 2 && fields[0] == "BROKEN":
			run.BrokenServices = append(run.BrokenServices, fields[1])
		case line == "RB":
			run.RebootRequired = true
		case strings.HasPrefix(line, "FAILED "):
			run.State, run.Error = StateFailed, strings.TrimPrefix(line, "FAILED ")
		}
	}
	logText, _, _ = strings.Cut(logText, "\n__END__")
	if run.State == StateFailed {
		run.Log = clip(logText, 3000)
		if run.Error == "" {
			run.Error = "更新没有成功 / The update did not succeed"
		}
	}
}

func clip(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > limit {
		return "…" + string(runes[len(runes)-limit:])
	}
	return string(runes)
}

// has and lineAfter look at line starts only: a channel that echoes the
// script back must not be taken for its output.
func has(output, marker string) bool {
	return strings.Contains("\n"+output, "\n"+marker)
}

func lineAfter(output, marker string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, marker) {
			return strings.TrimSpace(line[len(marker):])
		}
	}
	return ""
}
