package sitestage

import (
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// prelude finds the site and its folder. What a staging copy holds:
//
//	$F     its files, where nginx can read them (also under SELinux)
//	$M     what the panel notes about it, for root only
//	$H     beside the live folder, closed to nginx: the copy on its way in
//	       and the folder as it was before the last publish
const prelude = `LC_ALL=C; export LC_ALL PATH="$PATH:/usr/local/sbin:/usr/sbin:/sbin"; umask 022
fail() { echo; echo "__FAILED__ $*"; exit 0; }
g=__SLUG__
C=/etc/nginx/conf.d/server-panel-$g.conf; N=/etc/nginx/conf.d/sp-staging-$g.conf
F=/var/www/.sp-staging/$g; M=/var/lib/server-panel/staging/$g
[ -f "$C" ] || fail inactive
command -v nginx >/dev/null 2>&1 || fail nginx-missing
grep -qE 'proxy_pass|fastcgi_pass' "$C" && fail dynamic
R=$(sed -n 's/^[[:space:]]*root[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$C" | head -n 1); R=${R%/}
case "$R" in /home/*|/root/*|/etc/*|/usr/*|/boot/*|/dev/*|/proc/*|/sys/*|/run/*|/tmp/*|/var/lib/*|/var/log/*|/var/www/.*) fail folder;; /*/*) ;; *) fail folder;; esac
[ -d "$R" ] && [ "$(readlink -f -- "$R")" = "$R" ] || fail folder
H=${R%/*}/.sp-staging-$g
LIST() { (cd "$1" && find . ! -type d -printf '%P\t%s %T@ %l\n' | sort); }
MARK() { LIST "$1" | cksum; }
SIZE() { du -sk -- "$1" | awk '{print $1}'; }
ROOM() { [ "$(df -Pk -- "$1" | awk 'NR==2 {print $4}')" -gt $(($2 + 204800)) ] || fail space; }
LABEL() { command -v restorecon >/dev/null 2>&1 && restorecon -RF "$1" >/dev/null 2>&1; :; }
PORT() { sed -n 's/^ *listen \([0-9]*\);$/\1/p' "$N" 2>/dev/null | head -n 1; }
TAKEN() { command -v ss >/dev/null 2>&1 && ss -Hltn "sport = :$1" | grep -q .; }
RELOAD() { nginx -t >"$M/err" 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload 2>/dev/null; }; }
`

const statusBody = `echo; echo "ROOT $R"
[ -d "$H/prev" ] && echo PREVIOUS
[ -d "$F/files" ] || { echo "SIZE $(SIZE "$R")"; echo __OK__; exit 0; }
echo "FILES $F/files"
[ -f "$N" ] && echo "PORT $(PORT)" && sed -n 's/^ *allow \(.*\);$/ALLOW \1/p' "$N"
[ -f "$M/created" ] && echo "CREATED $(cat "$M/created")"
[ -f "$M/published" ] && echo "PUBLISHED $(cat "$M/published")"
[ "$(MARK "$R")" = "$(cat "$M/mark" 2>/dev/null)" ] || echo DRIFT
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
LIST "$R" > "$T/live"; LIST "$F/files" > "$T/stage"
awk -F '\t' 'FILENAME==ARGV[1] {a[$1]=$2; next} !($1 in a) {print "A\t" $1; next} {if (a[$1]!=$2) print "M\t" $1; delete a[$1]} END {for (k in a) print "D\t" k}' "$T/live" "$T/stage" | while IFS="$(printf '\t')" read -r k p; do
  # Copied again without a change is no change.
  if [ "$k" = M ] && [ ! -h "$R/$p" ] && [ ! -h "$F/files/$p" ] && cmp -s -- "$R/$p" "$F/files/$p"; then continue; fi
  printf 'DIFF %s %s\n' "$k" "$p"
done > "$T/diff"
echo "CHANGES $(wc -l < "$T/diff")"; sort "$T/diff" | head -n 200
echo __OK__`

// confBody writes the staging server and takes it back if nginx refuses it.
const confBody = `mkdir -p "$M"; chmod 700 "$M"
[ ! -f "$N" ] || cp -p "$N" "$M/conf.old"
[ "$(PORT)" = __PORT__ ] || ! TAKEN __PORT__ || fail port
printf %s __CONF__ > "$N"
# The market's nginx loads only the panel's sites unless told otherwise.
main=/opt/server-panel/apps/nginx/current/conf/nginx.conf
[ -f "$main" ] && grep -q 'conf.d/server-panel-\*.conf' "$main" && ! grep -q 'conf.d/sp-staging-' "$main" && sed -i '/^http *{/a\    include /etc/nginx/conf.d/sp-staging-*.conf;' "$main"
# A reload that cannot open the port still reports success.
why=""
if ! RELOAD; then why="nginx $(grep -aE 'emerg|error' "$M/err" | tail -n 1 | cut -c1-200)"
elif command -v ss >/dev/null 2>&1; then
  why=closed; for i in 1 2 3 4 5 6; do sleep 1; TAKEN __PORT__ && { why=""; break; }; done
fi
if [ -n "$why" ]; then
  if [ -f "$M/conf.old" ]; then mv "$M/conf.old" "$N"; else rm -f "$N"; fi
  nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload 2>/dev/null; }
  fail "$why"
fi
rm -f "$M/conf.old"
echo; echo __OK__`

// copyBody copies the live folder into $F/files.
const copyBody = `n=$(SIZE "$R"); [ "$n" -le 5242880 ] || fail big
mkdir -p "$F" "$M"; chmod 700 "$M"; chmod 755 /var/www/.sp-staging "$F"
ROOM "$F" "$n"
rm -rf "$F/new"; mark=$(MARK "$R")
cp -a -- "$R" "$F/new" || { rm -rf "$F/new"; fail copy; }
LABEL "$F"
rm -rf "$F/old"; [ ! -d "$F/files" ] || mv "$F/files" "$F/old"
mv "$F/new" "$F/files" || fail copy
rm -rf "$F/old"
printf '%s\n' "$mark" > "$M/mark"; date +%s > "$M/created"; rm -f "$M/published"
`

const publishBody = `[ -d "$F/files" ] || fail none
[ __FORCE__ = 1 ] || [ "$(MARK "$R")" = "$(cat "$M/mark" 2>/dev/null)" ] || fail drift
[ -n "$(ls -A "$F/files")" ] || fail empty
mkdir -p "$H" && chmod 700 "$H" || fail copy
ROOM "$H" "$(SIZE "$F/files")"
rm -rf "$H/next"; cp -a -- "$F/files" "$H/next" || { rm -rf "$H/next"; fail copy; }
chown --reference="$R" "$H/next"; chmod --reference="$R" "$H/next"
rm -rf "$H/prev.old"; [ ! -d "$H/prev" ] || mv "$H/prev" "$H/prev.old"
BACK() { [ ! -d "$H/prev.old" ] || mv "$H/prev.old" "$H/prev"; rm -rf "$H/next"; fail locked; }
mv "$R" "$H/prev" || BACK
mv "$H/next" "$R" || { mv "$H/prev" "$R"; BACK; }
rm -rf "$H/prev.old"; LABEL "$R"
MARK "$R" > "$M/mark"; date +%s > "$M/published"
echo; echo __OK__`

// rollbackBody swaps the live folder with the one before the last publish,
// so it can be undone the same way.
const rollbackBody = `[ -d "$H/prev" ] || fail none
rm -rf "$H/swap"; mv "$R" "$H/swap" || fail locked
if ! mv "$H/prev" "$R"; then mv "$H/swap" "$R"; fail locked; fi
mv "$H/swap" "$H/prev"; LABEL "$R"
[ ! -d "$M" ] || { MARK "$R" > "$M/mark"; date +%s > "$M/published"; }
echo; echo __OK__`

const removeBody = `mkdir -p "$M"
if [ -f "$N" ]; then mv "$N" "$M/conf.old"; RELOAD || { mv "$M/conf.old" "$N"; fail "nginx $(tail -n 1 "$M/err" | cut -c1-200)"; }; fi
rm -rf "$F" "$H" "$M"
echo; echo __OK__`

func script(slug, body string) string {
	return strings.ReplaceAll(prelude, "__SLUG__", slug) + body
}

func conf(slug string, port int, allow []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `# Managed by Server Panel (staging copy of %[1]s).
server {
    listen %[2]d;
    server_name _;
    root /var/www/.sp-staging/%[1]s/files;
    index index.html;
    access_log off;
    add_header X-Robots-Tag "noindex, nofollow" always;
`, slug, port)
	for _, entry := range allow {
		fmt.Fprintf(&b, "    allow %s;\n", entry)
	}
	if len(allow) > 0 {
		b.WriteString("    deny all;\n")
	}
	// Globs: a file that is not there is no error.
	for _, name := range []string{"access", "waf", "paths", "rewrite"} {
		fmt.Fprintf(&b, "    include /etc/nginx/server-panel.d/%s/%s*.conf;\n", slug, name)
	}
	b.WriteString("}\n")
	return b.String()
}

func confScript(slug string, port int, allow []string, copyFirst bool) string {
	body := "[ -d \"$F/files\" ] || fail none\n" + confBody
	if copyFirst {
		body = "[ ! -d \"$F/files\" ] || fail exists\nTAKEN __PORT__ && fail port\n" + copyBody +
			// Refused by nginx, a new copy is not kept.
			strings.Replace(confBody, `  fail "$why"`, `  rm -rf "$F" "$M"; fail "$why"`, 1)
	}
	return strings.NewReplacer("__PORT__", fmt.Sprint(port), "__CONF__", shellquote.Quote(conf(slug, port, allow))).Replace(script(slug, body))
}

func publishScript(slug string, force bool) string {
	value := "0"
	if force {
		value = "1"
	}
	return script(slug, strings.ReplaceAll(publishBody, "__FORCE__", value))
}

func refreshScript(slug string) string {
	return script(slug, "[ -d \"$F/files\" ] || fail none\n"+copyBody+"echo; echo __OK__")
}
