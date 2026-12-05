package sitessl

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"regexp"
	"sort"
	"strings"
)

// Paths on the managed host. Certificates live under /etc/nginx so the nginx
// master can read them on SELinux hosts; challenge files live under /var/www
// for the same reason.
const (
	sslRoot       = "/etc/nginx/server-panel-ssl"
	acmeRoot      = "/var/www/.server-panel-acme"
	includeRoot   = "/etc/nginx/server-panel.d"
	siteConfRoot  = "/etc/nginx/conf.d/server-panel-"
	challengePath = "/.well-known/acme-challenge/"
)

var (
	labelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	stagePattern = regexp.MustCompile(`^/tmp/sp-ssl\.[A-Za-z0-9]{6,}$`)
)

// asRoot runs a script as root: directly for root, through sudo -n otherwise.
// A long script (site settings with many rules) travels gzip-compressed so it
// stays under the host command limit; short ones need nothing but base64.
func asRoot(script string) string {
	plain := `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(script)) + `' | base64 -d | $S sh`
	if len(plain) <= compressAbove {
		return plain
	}
	var packed bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	_, _ = zw.Write([]byte(script))
	_ = zw.Close()
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString(packed.Bytes()) + `' | base64 -d | gzip -dc | $S sh`
}

const compressAbove = 6000

var shellQuote = shellquote.Quote

// validName accepts a public DNS name the panel may request a certificate
// for: lowercase labels, at least one dot, no wildcard, no IP literal.
func validName(name string) bool {
	if len(name) < 3 || len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return false
		}
	}
	// An all-numeric last label means an IP address or a bogus TLD.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// slugOf mirrors the website module: example.com -> example-com.
func slugOf(domain string) string { return strings.ReplaceAll(domain, ".", "-") }

func siteFile(slug string) string { return siteConfRoot + slug + ".conf" }

// ensureInclude makes sure the site's server block includes its per-site
// directory (older sites predate it). It mirrors the Security Center's site
// optimisation so both features share one include line.
func ensureInclude(slug string) string {
	return fmt.Sprintf(`grep -q "include %[1]s/%[2]s/\*.conf;" "$C" || sed -i "0,/server_name[^;]*;/s##&\n    include %[1]s/%[2]s/*.conf;#" "$C"`, includeRoot, slug)
}

// inspectScript reports the site and its certificate as prefixed lines.
func inspectScript(slug string) string {
	return fmt.Sprintf(`C=%[1]s; K=%[2]s/%[3]s
if [ -f "$C" ]; then echo "site enabled"; elif [ -f "$C.disabled" ]; then echo "site disabled"; C="$C.disabled"; else echo "site missing"; fi
if command -v nginx >/dev/null 2>&1; then nginx -v 2>&1 | sed -n 's#.*nginx/\([0-9.]*\).*#nginx \1#p'; else echo "nginx missing"; fi
if ! command -v nginx >/dev/null 2>&1; then for u in apache2 httpd; do systemctl is-active --quiet "$u" 2>/dev/null && { echo "apache $u"; break; }; done; fi
if [ -f "$C" ]; then
  sed -n 's/^[[:space:]]*server_name[[:space:]][[:space:]]*\([^;]*\);.*/names \1/p' "$C" | head -n 1
  sed -n 's/^[[:space:]]*listen[[:space:]][[:space:]]*\([0-9][0-9]*\).*/port \1/p' "$C" | head -n 1
fi
[ -f %[4]s/%[3]s/aliases.conf ] && sed -n 's/^[[:space:]]*server_name[[:space:]][[:space:]]*\([^;]*\);.*/names \1/p' %[4]s/%[3]s/aliases.conf
[ -f %[4]s/%[3]s/ssl.conf ] && echo "ssl on"
if [ -f "$K/fullchain.pem" ]; then
  openssl x509 -in "$K/fullchain.pem" -noout -enddate -startdate -issuer 2>/dev/null | sed 's/^/cert /'
fi
true`, siteFile(slug), sslRoot, slug, includeRoot)
}

// challengeScript publishes the HTTP-01 answers, routes the challenge path of
// the site to them (once; renewals reuse it) and checks from the host that
// each name reaches this nginx. "reach <name> ok|fail" lines report the check;
// the probe file stays for the panel's own check and is removed by the caller.
func challengeScript(slug string, names []string, answers map[string]string, probeToken, probeValue string) (string, error) {
	if !tokenPattern.MatchString(probeToken) || !tokenPattern.MatchString(probeValue) {
		return "", ErrInvalid
	}
	var writes strings.Builder
	tokens := make([]string, 0, len(answers))
	for token := range answers {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)
	for _, token := range tokens {
		answer := answers[token]
		if !tokenPattern.MatchString(token) || !regexp.MustCompile(`^[A-Za-z0-9_.-]{8,256}$`).MatchString(answer) {
			return "", ErrInvalid
		}
		fmt.Fprintf(&writes, "printf '%%s' '%s' > \"$A/%s\"\n", answer, token)
	}
	var checks strings.Builder
	for _, name := range names {
		if !validName(name) {
			return "", ErrInvalid
		}
		fmt.Fprintf(&checks, `got=$(fetch "http://%[1]s%[2]s%[3]s"); if [ "$got" = '%[4]s' ]; then echo "reach %[1]s ok"; else echo "reach %[1]s fail"; fi
`, name, challengePath, probeToken, probeValue)
	}
	// Challenges stay reachable whatever access rules the site has.
	location := acmeLocation
	return fmt.Sprintf(`C=%[1]s; D=%[2]s/%[3]s; A=%[4]s%[5]s
[ -f "$C" ] || { echo "__FAILED__ site is not enabled"; exit 1; }
command -v nginx >/dev/null 2>&1 || { echo "__FAILED__ nginx not found"; exit 1; }
umask 022; mkdir -p "$A" "$D" || { echo "__FAILED__ mkdir"; exit 1; }
chmod 755 %[4]s %[4]s/.well-known "$A"
command -v restorecon >/dev/null 2>&1 && restorecon -R %[4]s >/dev/null 2>&1
%[6]sprintf '%%s' '%[9]s' > "$A/%[8]s"
if [ ! -f "$D/acme.conf" ]; then
  B=$(mktemp); cp -p "$C" "$B"
  printf '%%s' %[7]s > "$D/acme.conf"
  %[10]s
  if ! nginx -t >/dev/null 2>&1 || ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then cp -p "$B" "$C"; rm -f "$D/acme.conf" "$B"; nginx -s reload 2>/dev/null; echo "__FAILED__ nginx rejected the challenge route"; exit 1; fi
  rm -f "$B"; sleep 1
fi
fetch() { if command -v curl >/dev/null 2>&1; then curl -s -m 10 "$1"; elif command -v wget >/dev/null 2>&1; then wget -q -T 10 -O - "$1"; fi; }
%[11]secho __READY__`, siteFile(slug), includeRoot, slug, acmeRoot, challengePath, writes.String(), shellQuote(location), probeToken, probeValue, ensureInclude(slug), checks.String()), nil
}

// cleanupChallengeScript removes the answers once the order is done.
func cleanupChallengeScript(tokens []string) string {
	var lines strings.Builder
	for _, token := range tokens {
		if tokenPattern.MatchString(token) {
			fmt.Fprintf(&lines, "rm -f %s%s%s\n", acmeRoot, challengePath, token)
		}
	}
	lines.WriteString("true")
	return lines.String()
}

// csrScript makes a fresh P-256 key next to the live one and prints a CSR for
// the names. The private key never leaves the host.
func csrScript(slug string, names []string) (string, error) {
	if len(names) == 0 {
		return "", ErrInvalid
	}
	sans := make([]string, 0, len(names))
	for _, name := range names {
		if !validName(strings.TrimPrefix(name, "*.")) {
			return "", ErrInvalid
		}
		sans = append(sans, "DNS:"+name)
	}
	return fmt.Sprintf(`K=%[1]s/%[2]s; umask 077; mkdir -p "$K" || exit 1
command -v openssl >/dev/null 2>&1 || { echo "__FAILED__ openssl not found"; exit 1; }
openssl ecparam -genkey -name prime256v1 -noout -out "$K/new.key" 2>/dev/null || { echo "__FAILED__ key generation"; exit 1; }
T=$(mktemp)
printf '[req]\ndistinguished_name=dn\nreq_extensions=ext\nprompt=no\n[dn]\nCN=%[3]s\n[ext]\nsubjectAltName=%[4]s\n' > "$T"
openssl req -new -key "$K/new.key" -config "$T" -outform PEM 2>/dev/null || echo "__FAILED__ csr"
rm -f "$T"`, sslRoot, slug, names[0], strings.Join(sans, ",")), nil
}

// sslConf is the per-site include that turns HTTPS on.
func sslConf(slug, nginxVersion string, options Options) string {
	var b strings.Builder
	if versionAtLeast(nginxVersion, 1, 25, 1) {
		b.WriteString("listen 443 ssl;\nhttp2 on;\n")
	} else {
		b.WriteString("listen 443 ssl http2;\n")
	}
	fmt.Fprintf(&b, "ssl_certificate %[1]s/%[2]s/fullchain.pem;\nssl_certificate_key %[1]s/%[2]s/key.pem;\n", sslRoot, slug)
	b.WriteString("ssl_protocols TLSv1.2 TLSv1.3;\nssl_session_cache shared:ServerPanelSSL:10m;\nssl_session_timeout 1d;\n")
	if options.ForceHTTPS {
		// Certificate renewals still need plain HTTP on the challenge path.
		b.WriteString("set $sp_to_https \"\";\nif ($scheme = http) { set $sp_to_https 1; }\nif ($request_uri ~ \"^/\\.well-known/acme-challenge/\") { set $sp_to_https \"\"; }\nif ($sp_to_https = 1) { return 301 https://$host$request_uri; }\n")
	}
	if options.HSTS {
		b.WriteString("add_header Strict-Transport-Security \"max-age=31536000\" always;\n")
	}
	return b.String()
}

func versionAtLeast(version string, major, minor, patch int) bool {
	var parts [3]int
	fmt.Sscanf(version, "%d.%d.%d", &parts[0], &parts[1], &parts[2])
	want := [3]int{major, minor, patch}
	for i := range parts {
		if parts[i] != want[i] {
			return parts[i] > want[i]
		}
	}
	return true
}

// stageScript appends one base64 chunk to a staging file.
func stageScript(stage, name, chunk string, first bool) (string, error) {
	if !stagePattern.MatchString(stage) || (name != "chain" && name != "key") || strings.ContainsAny(chunk, "'\n") {
		return "", ErrInvalid
	}
	redirect := ">>"
	if first {
		redirect = ">"
	}
	return fmt.Sprintf("printf '%%s' '%s' %s %s/%s.b64 && echo __OK__", chunk, redirect, stage, name), nil
}

// installScript puts a certificate (and, for uploads, its key) in place,
// writes the HTTPS include and reloads nginx, restoring everything on any
// failure. keyFrom is "new" (the key csrScript made) or "stage" (uploaded).
func installScript(slug, stage, keyFrom, conf string) (string, error) {
	if !stagePattern.MatchString(stage) || (keyFrom != "new" && keyFrom != "stage") {
		return "", ErrInvalid
	}
	key := `mv -f "$K/new.key" "$K/key.pem"`
	if keyFrom == "stage" {
		key = `base64 -d "$T/key.b64" > "$K/key.pem"`
	}
	return fmt.Sprintf(`C=%[1]s; K=%[2]s/%[3]s; D=%[4]s/%[3]s; T=%[5]s
trap 'rm -rf "$T"' EXIT
[ -f "$C" ] || { echo "__FAILED__ site is not enabled"; exit 1; }
umask 077; mkdir -p "$K" "$D" || exit 1
for f in key.pem fullchain.pem; do [ -f "$K/$f" ] && cp -p "$K/$f" "$T/$f.bak"; done
[ -f "$D/ssl.conf" ] && cp -p "$D/ssl.conf" "$T/ssl.conf.bak"
cp -p "$C" "$T/site.bak"
restore() {
  for f in key.pem fullchain.pem; do if [ -f "$T/$f.bak" ]; then cp -p "$T/$f.bak" "$K/$f"; else rm -f "$K/$f"; fi; done
  if [ -f "$T/ssl.conf.bak" ]; then cp -p "$T/ssl.conf.bak" "$D/ssl.conf"; else rm -f "$D/ssl.conf"; fi
  cp -p "$T/site.bak" "$C"; nginx -s reload 2>/dev/null
}
base64 -d "$T/chain.b64" > "$K/fullchain.pem.new" || { echo "__FAILED__ decode"; exit 1; }
%[6]s || { rm -f "$K/fullchain.pem.new"; echo "__FAILED__ key"; exit 1; }
mv -f "$K/fullchain.pem.new" "$K/fullchain.pem"
a=$(openssl x509 -in "$K/fullchain.pem" -noout -pubkey 2>/dev/null | openssl pkey -pubin -outform DER 2>/dev/null | sha256sum)
b=$(openssl pkey -in "$K/key.pem" -pubout -outform DER 2>/dev/null | sha256sum)
if [ -z "$a" ] || [ "$a" != "$b" ]; then restore; echo "__FAILED__ certificate and key do not match"; exit 1; fi
chmod 600 "$K/key.pem"; chmod 644 "$K/fullchain.pem"
umask 022; printf '%%s' %[7]s > "$D/ssl.conf"
%[8]s
if ! nginx -t > "$T/err" 2>&1; then e=$(tail -n 3 "$T/err" | tr '\n' ' '); restore; echo "__FAILED__ nginx -t: $e"; exit 1; fi
if ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then restore; echo "__FAILED__ reload"; exit 1; fi
echo __INSTALLED__`, siteFile(slug), sslRoot, slug, includeRoot, stage, key, shellQuote(conf), ensureInclude(slug)), nil
}

// confScript rewrites only the HTTPS include (options changed).
func confScript(slug, conf string) string {
	return fmt.Sprintf(`D=%[1]s/%[2]s; K=%[3]s/%[2]s
[ -f "$K/fullchain.pem" ] && [ -f "$K/key.pem" ] || { echo "__FAILED__ no certificate on the host"; exit 1; }
B=$(mktemp); [ -f "$D/ssl.conf" ] && cp -p "$D/ssl.conf" "$B"
mkdir -p "$D"; printf '%%s' %[4]s > "$D/ssl.conf"
if nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then rm -f "$B"; echo __INSTALLED__; else if [ -s "$B" ]; then cp -p "$B" "$D/ssl.conf"; else rm -f "$D/ssl.conf"; fi; rm -f "$B"; nginx -s reload 2>/dev/null; echo "__FAILED__ nginx rejected the change"; exit 1; fi`, includeRoot, slug, sslRoot, shellQuote(conf))
}

// removeScript turns HTTPS off. Certificate files are kept so turning it back
// on with an uploaded certificate is not lost by accident.
func removeScript(slug string) string {
	return fmt.Sprintf(`O=%[1]s/%[2]s/ssl.conf
[ -f "$O" ] || { echo __REMOVED__; exit 0; }
B=$(mktemp); mv "$O" "$B"
if nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then rm -f "$B"; echo __REMOVED__; else mv "$B" "$O"; echo "__FAILED__ nginx rejected the change"; exit 1; fi`, includeRoot, slug)
}
