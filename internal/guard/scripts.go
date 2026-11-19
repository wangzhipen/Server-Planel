package guard

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// The host scripts are POSIX sh without literal tabs (the Agent shell
// completes on tab). Every line the panel reads starts with "@@".

var quote = shellquote.Quote

var stampPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{4}Z$`)

// discoverScript lists the directories worth guarding on a host: the
// panel's site root, nginx site roots and /etc.
func discoverScript(dataRoot string) string {
	return `w=` + quote(dataRoot+"/www") + `; [ -d "$w" ] && echo "@@DIR $w"; ` +
		`[ -d /etc ] && echo "@@ETC /etc"; ` +
		`if command -v nginx >/dev/null 2>&1; then nginx -T 2>/dev/null | sed -n 's/^[[:space:]]*root[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' | sort -u | while IFS= read -r r; do [ -d "$r" ] && echo "@@DIR $r"; done; fi; ` +
		`if command -v rsync >/dev/null 2>&1; then echo "@@RSYNC yes"; else echo "@@RSYNC no"; fi; ` +
		`if command -v auditctl >/dev/null 2>&1; then echo "@@AUDITD yes"; else echo "@@AUDITD no"; fi; exit 0`
}

// snapshotScript takes one snapshot of dir into its store folder: rsync
// with --link-dest against the previous one, or cp -al plus an update copy
// without rsync. It refuses when the store disk is short of space.
func snapshotScript(dir, stamp string, textOnly bool) string {
	store := StoreDir(dir)
	text := "0"
	if textOnly {
		text = "1"
	}
	return `d=` + quote(dir) + `; s=` + quote(store) + `; st=` + quote(stamp) + `; t=` + text + `; ` +
		`[ -d "$d" ] || { echo "@@ERROR missing"; exit 0; }; umask 077; mkdir -p -- "$s" || { echo "@@ERROR store"; exit 0; }; printf '%s\n' "$d" > "$s/.path"; ` +
		`prev=$(ls -1 "$s" 2>/dev/null | grep -E '^[0-9]{8}T[0-9]{4}Z$' | sort | tail -n 1); ` +
		`[ "$prev" = "$st" ] && { echo "@@SKIP same"; exit 0; }; ` +
		`free=$(df -P -k "$s" 2>/dev/null | awk 'NR==2 {print $4}'); free=${free:-0}; ` +
		`if [ -z "$prev" ] && [ "$t" = 0 ]; then need=$(du -skx "$d" 2>/dev/null | cut -f1); need=${need:-0}; if [ $((need * 10)) -gt "$free" ]; then echo "@@ERROR space $need $free"; exit 0; fi; fi; ` +
		`if [ "$free" -lt 1048576 ]; then echo "@@ERROR space 0 $free"; exit 0; fi; ` +
		`tmp="$s/.$st.part"; rm -rf -- "$tmp"; ` +
		`if command -v rsync >/dev/null 2>&1; then ` +
		`set -- -a --delete --one-file-system; [ "$t" = 1 ] && set -- "$@" --max-size=` + TextLimit + `; [ -n "$prev" ] && set -- "$@" "--link-dest=$s/$prev"; ` +
		`rsync "$@" "$d/" "$tmp/" >/dev/null 2>&1; rc=$?; if [ $rc -ne 0 ] && [ $rc -ne 24 ]; then rm -rf -- "$tmp"; echo "@@ERROR rsync $rc"; exit 0; fi; ` +
		`else ` +
		`if [ -n "$prev" ]; then cp -al -- "$s/$prev" "$tmp" || { rm -rf -- "$tmp"; echo "@@ERROR copy"; exit 0; }; else mkdir -p -- "$tmp"; fi; ` +
		`cp -a -u --remove-destination -- "$d/." "$tmp/" 2>/dev/null; ` +
		`( cd "$tmp" && find . -depth ! -name . -print 2>/dev/null | while IFS= read -r f; do [ -e "$d/$f" ] || [ -L "$d/$f" ] || rm -rf -- "$tmp/$f"; done ); ` +
		`[ "$t" = 1 ] && find "$tmp" -type f -size +1024k -exec rm -f -- {} + 2>/dev/null; ` +
		`fi; ` +
		`mv -- "$tmp" "$s/$st" || { rm -rf -- "$tmp"; echo "@@ERROR move"; exit 0; }; ` +
		`find "$s/$st" -type f -printf '%s\n' 2>/dev/null | awk -v st="$st" '{n++; b+=$1} END {print "@@SNAP", st, n+0, b+0}'; ` +
		`ls -1 "$s" | grep -E '^[0-9]{8}T[0-9]{4}Z$' | sed 's/^/@@HAVE /'; exit 0`
}

// pruneScript removes snapshots of dir (stamps are checked before).
func pruneScript(dir string, stamps []string) string {
	var b strings.Builder
	b.WriteString(`s=` + quote(StoreDir(dir)) + `; `)
	for _, stamp := range stamps {
		if stampPattern.MatchString(stamp) {
			b.WriteString(`rm -rf -- "$s/` + stamp + `"; `)
		}
	}
	b.WriteString(`exit 0`)
	return b.String()
}

// countScript counts every guarded directory's files and bytes. A missing
// directory counts as empty: removing it is a delete too.
func countScript(dirs []string) string {
	var b strings.Builder
	b.WriteString(`c() { if [ -d "$1" ]; then find "$1" -xdev -type f -printf '%s\n' 2>/dev/null | awk -v i="$2" '{n++; b+=$1} END {print "@@COUNT", i, n+0, b+0}'; else echo "@@COUNT $2 0 0"; fi; }; `)
	for i, dir := range dirs {
		b.WriteString(`c ` + quote(dir) + ` ` + strconv.Itoa(i) + `; `)
	}
	b.WriteString(`exit 0`)
	return b.String()
}

// goneScript lists files of the latest snapshot that are gone from dir
// (the first 50 and the total), and with auditd who deleted in the last
// minutes.
func goneScript(dir, stamp string, auditd bool) string {
	script := ``
	if stampPattern.MatchString(stamp) {
		script += `d=` + quote(dir) + `; p=` + quote(StoreDir(dir)+"/"+stamp) + `; ` +
			`[ -d "$p" ] && ( cd "$p" && find . -type f -print 2>/dev/null | head -n 500000 | while IFS= read -r f; do [ -e "$d/$f" ] || [ -L "$d/$f" ] || printf '%s\n' "$f"; done ) | awk '{n++; if (n <= 50) print "@@DEL", substr($0, 3)} END {print "@@DELTOTAL", n+0}'; `
	}
	if auditd {
		script += actorsScript("recent")
	}
	return script + `exit 0`
}

// actorsScript sums what auditd saw deleting or renaming under the guard
// key: login account, user, command and program.
func actorsScript(since string) string {
	return `if command -v ausearch >/dev/null 2>&1; then ausearch -k sp-guard -ts ` + since + ` -i 2>/dev/null | grep '^type=SYSCALL' | grep -E 'syscall=(unlink|unlinkat|rmdir|rename|renameat|renameat2) ' | ` +
		`awk '{a="-"; u="-"; c="-"; e="-"; for (i = 1; i <= NF; i++) { k = $i; sub(/=.*/, "", k); v = substr($i, length(k) + 2); gsub(/"/, "", v); if (k == "auid") a = v; else if (k == "uid") u = v; else if (k == "comm") c = v; else if (k == "exe") e = v } print "@@ACT", a, u, c, e}' | ` +
		`sort | uniq -c | sort -rn | head -n 10; fi; `
}

const auditRules = "/etc/audit/rules.d/server-panel-guard.rules"

// auditdScript puts watches on dirs (or, with none, removes them) both in
// the running kernel and in the rules file that survives a reboot.
func auditdScript(dirs []string) string {
	var b strings.Builder
	b.WriteString(`command -v auditctl >/dev/null 2>&1 || { echo "@@ERROR noauditd"; exit 0; }; `)
	b.WriteString(`auditctl -l 2>/dev/null | grep -- '-k sp-guard$' | sed 's/^-w /-W /' | while IFS= read -r r; do auditctl $r >/dev/null 2>&1; done; `)
	if len(dirs) == 0 {
		b.WriteString(`rm -f -- ` + quote(auditRules) + `; echo "@@OK"; exit 0`)
		return b.String()
	}
	b.WriteString(`mkdir -p /etc/audit/rules.d; f=` + quote(auditRules) + `; { echo '# server-panel directory guard'; `)
	for _, dir := range dirs {
		b.WriteString(`echo ` + quote("-w "+dir+" -p wa -k sp-guard") + `; `)
	}
	b.WriteString(`} > "$f.tmp" && mv -- "$f.tmp" "$f"; fail=0; `)
	for _, dir := range dirs {
		b.WriteString(`auditctl -w ` + quote(dir) + ` -p wa -k sp-guard >/dev/null 2>&1 || fail=1; `)
	}
	b.WriteString(`if auditctl -s 2>/dev/null | grep -q 'enabled 0'; then echo "@@ERROR disabled"; elif [ $fail = 1 ]; then echo "@@ERROR rules"; else echo "@@OK"; fi; exit 0`)
	return b.String()
}

// lines returns the "@@NAME rest" lines of output.
func lines(output, name string) []string {
	out := []string{}
	prefix := "@@" + name
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if i := strings.Index(trimmed, prefix); i >= 0 {
			rest := trimmed[i+len(prefix):]
			if rest == "" || rest[0] == ' ' {
				out = append(out, strings.TrimPrefix(rest, " "))
			}
		}
	}
	return out
}

// parseActors reads "<count> @@ACT auid uid comm exe" lines.
func parseActors(output string) []Actor {
	out := []Actor{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 6 || fields[1] != "@@ACT" {
			continue
		}
		count, _ := strconv.Atoi(fields[0])
		out = append(out, Actor{Count: count, Auid: fields[2], UID: fields[3], Comm: fields[4], Exe: fields[5]})
	}
	return out
}
