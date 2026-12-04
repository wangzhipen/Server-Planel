package sitessl

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Site settings beyond HTTPS, each kept as one include file in the site's
// directory so editing the site in the website module keeps them:
//   - aliases.conf  extra server_name entries (nginx merges them),
//   - redirect.conf a 301/302 to another address (challenges still served),
//   - access.conf   IP allow/deny lists and HTTP basic auth,
//   - waf.conf      request filters (guard.go),
//   - balance.conf  retries across the backends of a balanced proxy site.
//
// The first line of each file is "# server-panel <json>", the source of truth
// read back by Settings; there is no copy in the panel database.

// Redirect sends every request of the site elsewhere.
type Redirect struct {
	Target   string `json:"target"`
	Code     int    `json:"code"`
	KeepPath bool   `json:"keepPath"`
}

// Settings are the extra behaviours of one site.
type Settings struct {
	Aliases   []string  `json:"aliases"`
	Redirect  *Redirect `json:"redirect,omitempty"`
	Allow     []string  `json:"allow"`
	Deny      []string  `json:"deny"`
	AuthUsers []string  `json:"authUsers"`
	Waf       []string  `json:"waf"`
	// WafMode "observe" records what the filters would stop without
	// stopping it; "" blocks.
	WafMode  string         `json:"wafMode,omitempty"`
	CC       *CCLimit       `json:"cc,omitempty"`
	Upstream *Upstream      `json:"upstream,omitempty"`
	Rewrite  *Rewrite       `json:"rewrite,omitempty"`
	Paths    []PathRedirect `json:"paths"`
	Tuning   *Tuning        `json:"tuning,omitempty"`
	// PHP is the PHP-FPM socket a PHP site uses; PHPSockets are the ones
	// running on the host (read only).
	PHP        string      `json:"php,omitempty"`
	PHPSockets []PHPSocket `json:"phpSockets,omitempty"`
	// Proxy: the site is a reverse proxy, so it can balance backends.
	Proxy bool `json:"proxy"`
}

// AuthUser is a basic-auth account to keep; an empty password keeps the
// stored hash of an existing user.
type AuthUser struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

var (
	authUserPattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,32}$`)
	targetPattern   = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~%/+=&?#-]*)?$`)
)

const (
	authRoot      = "/etc/nginx/server-panel-auth"
	maxAliases    = 20
	maxAddresses  = 200
	maxAuthUsers  = 20
	settingsMark  = "# server-panel "
	acmeLocation  = "location ^~ " + challengePath + " {\n    root " + acmeRoot + ";\n    default_type text/plain;\n    allow all;\n    auth_basic off;\n    try_files $uri =404;\n}\n"
	settingsFiles = "aliases redirect access waf balance paths rewrite tuning"
)

func normalizeAddresses(values []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if ip := net.ParseIP(value); ip != nil {
			value = ip.String()
		} else if _, network, err := net.ParseCIDR(value); err == nil {
			value = network.String()
		} else {
			return nil, invalid("IP 地址格式不正确：%s（支持单个 IP 或 CIDR 网段，如 10.0.0.0/8）", value)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	if len(out) > maxAddresses {
		return nil, invalid("IP 名单最多 %d 条", maxAddresses)
	}
	return out, nil
}

// normalizeSettings validates the input against the site's own domain.
func normalizeSettings(domain string, settings Settings, users []AuthUser) (Settings, []AuthUser, error) {
	out := Settings{Aliases: []string{}, AuthUsers: []string{}}
	var err error
	if out.Waf, err = normalizeWaf(settings.Waf); err != nil {
		return Settings{}, nil, err
	}
	if out.WafMode, err = normalizeWafMode(settings.WafMode); err != nil {
		return Settings{}, nil, err
	}
	if out.CC, err = normalizeCC(settings.CC); err != nil {
		return Settings{}, nil, err
	}
	if out.Upstream, err = normalizeUpstream(settings.Upstream); err != nil {
		return Settings{}, nil, err
	}
	if out.Rewrite, err = normalizeRewrite(settings.Rewrite, false); err != nil {
		return Settings{}, nil, err
	}
	if out.Paths, err = normalizePaths(settings.Paths); err != nil {
		return Settings{}, nil, err
	}
	if out.Tuning, err = normalizeTuning(settings.Tuning); err != nil {
		return Settings{}, nil, err
	}
	if out.PHP = strings.TrimSpace(settings.PHP); out.PHP != "" && !phpSocketPattern.MatchString(out.PHP) {
		return Settings{}, nil, invalid("PHP-FPM 地址不正确：%s", out.PHP)
	}
	seen := map[string]bool{domain: true}
	for _, alias := range settings.Aliases {
		alias = strings.ToLower(strings.TrimSpace(alias))
		if alias == "" || seen[alias] {
			continue
		}
		if !validName(alias) {
			return Settings{}, nil, invalid("别名 %s 不是有效的域名", alias)
		}
		seen[alias] = true
		out.Aliases = append(out.Aliases, alias)
	}
	if len(out.Aliases) > maxAliases {
		return Settings{}, nil, invalid("别名最多 %d 个", maxAliases)
	}
	if settings.Redirect != nil && strings.TrimSpace(settings.Redirect.Target) != "" {
		target := strings.TrimSpace(settings.Redirect.Target)
		parsed, err := url.Parse(target)
		if err != nil || !targetPattern.MatchString(target) {
			return Settings{}, nil, invalid("跳转地址需以 http:// 或 https:// 开头，且不能包含空格、引号或 $")
		}
		if seen[strings.ToLower(parsed.Hostname())] && (parsed.Path == "" || parsed.Path == "/") {
			return Settings{}, nil, invalid("跳转目标就是这个网站本身，会造成循环跳转")
		}
		code := settings.Redirect.Code
		if code != 302 {
			code = 301
		}
		out.Redirect = &Redirect{Target: strings.TrimSuffix(target, "/"), Code: code, KeepPath: settings.Redirect.KeepPath}
	}
	if out.Allow, err = normalizeAddresses(settings.Allow); err != nil {
		return Settings{}, nil, err
	}
	if out.Deny, err = normalizeAddresses(settings.Deny); err != nil {
		return Settings{}, nil, err
	}
	kept := []AuthUser{}
	names := map[string]bool{}
	for _, user := range users {
		user.User = strings.TrimSpace(user.User)
		if user.User == "" {
			continue
		}
		if !authUserPattern.MatchString(user.User) {
			return Settings{}, nil, invalid("用户名 %s 只能包含字母、数字和 _ . @ -", user.User)
		}
		if names[user.User] {
			continue
		}
		if user.Password != "" && (len(user.Password) < 6 || len(user.Password) > 128 || strings.ContainsAny(user.Password, "\r\n")) {
			return Settings{}, nil, invalid("用户 %s 的密码需为 6–128 个字符", user.User)
		}
		names[user.User] = true
		kept = append(kept, user)
		out.AuthUsers = append(out.AuthUsers, user.User)
	}
	if len(kept) > maxAuthUsers {
		return Settings{}, nil, invalid("访问密码账号最多 %d 个", maxAuthUsers)
	}
	return out, kept, nil
}

// ssha is nginx's {SSHA} password scheme (salted SHA-1, supported by
// auth_basic_user_file on every nginx build, unlike bcrypt).
func ssha(password string) string {
	salt := make([]byte, 8)
	_, _ = rand.Read(salt)
	sum := sha1.Sum(append([]byte(password), salt...))
	return "{SSHA}" + base64.StdEncoding.EncodeToString(append(sum[:], salt...))
}

func markLine(value any) string {
	data, _ := json.Marshal(value)
	return settingsMark + string(data) + "\n"
}

// renderSettings returns the three include files ("" removes one).
func renderSettings(slug string, settings Settings) map[string]string {
	files := map[string]string{"aliases": "", "redirect": "", "access": "", "waf": renderWafFile(slug, settings.Waf, settings.WafMode, settings.CC), "balance": "", "paths": renderPaths(settings.Paths), "rewrite": renderRewrite(settings.Rewrite), "tuning": renderTuning(slug, settings.Tuning)}
	if settings.Upstream != nil {
		files["balance"] = balanceInclude
	}
	if len(settings.Aliases) > 0 {
		files["aliases"] = markLine(settings.Aliases) + "server_name " + strings.Join(settings.Aliases, " ") + ";\n"
	}
	if settings.Redirect != nil {
		target := settings.Redirect.Target
		if settings.Redirect.KeepPath {
			target += "$request_uri"
		}
		files["redirect"] = markLine(settings.Redirect) + "set $sp_redirect 1;\nif ($request_uri ~ \"^/\\.well-known/acme-challenge/\") { set $sp_redirect \"\"; }\nif ($sp_redirect) { return " + fmt.Sprint(settings.Redirect.Code) + " " + target + "; }\n"
	}
	if len(settings.Allow)+len(settings.Deny)+len(settings.AuthUsers) > 0 {
		var b strings.Builder
		b.WriteString(markLine(map[string]any{"allow": settings.Allow, "deny": settings.Deny}))
		for _, address := range settings.Deny {
			b.WriteString("deny " + address + ";\n")
		}
		for _, address := range settings.Allow {
			b.WriteString("allow " + address + ";\n")
		}
		if len(settings.Allow) > 0 {
			b.WriteString("deny all;\n")
		}
		if len(settings.AuthUsers) > 0 {
			b.WriteString("auth_basic \"Restricted\";\nauth_basic_user_file " + authRoot + "/" + slug + ".htpasswd;\n")
		}
		files["access"] = b.String()
	}
	return files
}

func settingsReadScript(slug string) string {
	return fmt.Sprintf(`D=%[1]s/%[2]s; C=%[5]s; [ -f "$C" ] || C="$C.disabled"
for n in %[3]s; do f="$D/$n.conf"; [ -f "$f" ] && printf 'file %%s %%s\n' "$n" "$(head -n 1 "$f")"; done
[ -f "$C" ] && grep -m 1 '^%[6]s' "$C"
grep -q 'proxy_pass' "$C" 2>/dev/null && echo proxy
%[7]s[ -f %[4]s/%[2]s.htpasswd ] && cut -d: -f1 %[4]s/%[2]s.htpasswd | sed 's/^/user /'
true`, includeRoot, slug, settingsFiles, authRoot, siteFile(slug), upstreamMark, phpRead)
}

func parseSettings(output string) Settings {
	settings := Settings{Aliases: []string{}, Allow: []string{}, Deny: []string{}, AuthUsers: []string{}, Waf: []string{}, Paths: []PathRedirect{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if line == "proxy" {
			settings.Proxy = true
			continue
		}
		if parsePHP(line, &settings) {
			continue
		}
		if upstream := parseUpstream(line); upstream != nil {
			settings.Upstream = upstream
			continue
		}
		if user, ok := strings.CutPrefix(line, "user "); ok && authUserPattern.MatchString(strings.TrimSpace(user)) {
			settings.AuthUsers = append(settings.AuthUsers, strings.TrimSpace(user))
			continue
		}
		rest, ok := strings.CutPrefix(line, "file ")
		if !ok {
			continue
		}
		name, mark, _ := strings.Cut(rest, " ")
		data, ok := strings.CutPrefix(mark, settingsMark)
		if !ok {
			continue
		}
		switch name {
		case "aliases":
			_ = json.Unmarshal([]byte(data), &settings.Aliases)
		case "redirect":
			var redirect Redirect
			if json.Unmarshal([]byte(data), &redirect) == nil && redirect.Target != "" {
				settings.Redirect = &redirect
			}
		case "paths":
			var rules []PathRedirect
			if json.Unmarshal([]byte(data), &rules) == nil {
				settings.Paths = rules
			}
		case "rewrite":
			var rewrite Rewrite
			if json.Unmarshal([]byte(data), &rewrite) == nil && rewrite.Template != "" {
				settings.Rewrite = &rewrite
			}
		case "tuning":
			settings.Tuning = parseTuning(data)
		case "waf":
			parseWafMark(data, &settings)
		case "access":
			var access struct{ Allow, Deny []string }
			if json.Unmarshal([]byte(data), &access) == nil {
				settings.Allow, settings.Deny = append(settings.Allow, access.Allow...), append(settings.Deny, access.Deny...)
			}
		}
	}
	sort.Strings(settings.AuthUsers)
	return settings
}

// settingsWriteScript replaces the include files and the password file in
// one validated step; any failure restores all of them.
func settingsWriteScript(slug string, files map[string]string, users []AuthUser, upstream *Upstream, tuning *Tuning, php string, cc *CCLimit) string {
	var writes strings.Builder
	for _, name := range strings.Fields(settingsFiles) {
		if files[name] == "" {
			fmt.Fprintf(&writes, "rm -f \"$D/%s.conf\"\n", name)
		} else {
			fmt.Fprintf(&writes, "printf '%%s' %s > \"$D/%s.conf\"\n", shellQuote(files[name]), name)
		}
	}
	var auth strings.Builder
	if len(users) == 0 {
		auth.WriteString("rm -f \"$P\"\n")
	} else {
		auth.WriteString(": > \"$T/htpasswd\"\n")
		for _, user := range users {
			if user.Password == "" {
				fmt.Fprintf(&auth, "grep -m 1 '^%s:' \"$T/htpasswd.bak\" >> \"$T/htpasswd\" || { echo \"__FAILED__ no stored password for %s\"; restore; exit 1; }\n", user.User, user.User)
			} else {
				fmt.Fprintf(&auth, "printf '%%s\\n' %s >> \"$T/htpasswd\"\n", shellQuote(user.User+":"+ssha(user.Password)))
			}
		}
		auth.WriteString("mkdir -p " + authRoot + " && chmod 755 " + authRoot + " && cp \"$T/htpasswd\" \"$P\" && chmod 644 \"$P\"\n")
		// Readable only by the nginx workers' group when it can be found.
		auth.WriteString("g=$(ps -C nginx -o group= 2>/dev/null | awk '$1 != \"root\" {print $1; exit}'); [ -z \"$g\" ] || { chgrp \"$g\" \"$P\" && chmod 640 \"$P\"; }\n")
	}
	return fmt.Sprintf(`C=%[1]s; D=%[2]s/%[3]s; P=%[4]s/%[3]s.htpasswd; Z=%[12]s
[ -f "$C" ] || { echo "__FAILED__ site is not enabled"; exit 1; }
command -v nginx >/dev/null 2>&1 || { echo "__FAILED__ nginx not found"; exit 1; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
umask 022; mkdir -p "$D"
cp -p "$C" "$T/site.bak"
for n in %[5]s acme; do [ -f "$D/$n.conf" ] && cp -p "$D/$n.conf" "$T/$n.bak"; done
[ -f "$P" ] && cp -p "$P" "$T/htpasswd.bak"
[ -f "$Z" ] && cp -p "$Z" "$T/zone.bak"
[ -d "$D/errors" ] && cp -rp "$D/errors" "$T/errors.bak"
[ -f "$D/php.sock" ] && cp -p "$D/php.sock" "$T/php.sock.bak"
restore() {
  rm -rf "$D/errors"; [ -d "$T/errors.bak" ] && cp -rp "$T/errors.bak" "$D/errors"
  if [ -f "$T/php.sock.bak" ]; then cp -p "$T/php.sock.bak" "$D/php.sock"; else rm -f "$D/php.sock"; fi
  for n in %[5]s acme; do if [ -f "$T/$n.bak" ]; then cp -p "$T/$n.bak" "$D/$n.conf"; else rm -f "$D/$n.conf"; fi; done
  if [ -f "$T/htpasswd.bak" ]; then cp -p "$T/htpasswd.bak" "$P"; else rm -f "$P"; fi
  if [ -f "$T/zone.bak" ]; then cp -p "$T/zone.bak" "$Z"; else rm -f "$Z"; fi
  cp -p "$T/site.bak" "$C"; nginx -s reload 2>/dev/null
}
%[6]s%[13]s%[7]s[ -f "$D/acme.conf" ] && printf '%%s' %[8]s > "$D/acme.conf"
%[9]s
%[10]s%[11]sif ! nginx -t > "$T/err" 2>&1; then e=$(tail -n 3 "$T/err" | tr '\n' ' '); restore; echo "__FAILED__ nginx -t: $e"; exit 1; fi
if ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then restore; echo "__FAILED__ reload"; exit 1; fi
echo __INSTALLED__`, siteFile(slug), includeRoot, slug, authRoot, settingsFiles, writes.String(), auth.String(), shellQuote(acmeLocation), ensureInclude(slug), upstreamScript(slug, upstream), tuningScript(tuning, php), ccZoneFile(slug), wafScript(slug, cc))
}

// SiteSettings reads aliases, redirect and access rules from the host.
func (s *Service) SiteSettings(ctx context.Context, hostID, domain string) (Settings, error) {
	if err := s.ready(); err != nil {
		return Settings{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return Settings{}, err
	}
	output, err := s.run(ctx, hostID, settingsReadScript(slugOf(domain)), 30*time.Second)
	if err != nil {
		return Settings{}, err
	}
	return parseSettings(output), nil
}

// SaveSiteSettings writes them and reloads nginx, rolling back on failure.
func (s *Service) SaveSiteSettings(ctx context.Context, hostID, domain string, settings Settings, users []AuthUser) (Settings, error) {
	if err := s.ready(); err != nil {
		return Settings{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return Settings{}, err
	}
	clean, users, err := normalizeSettings(domain, settings, users)
	if err != nil {
		return Settings{}, err
	}
	id := certID(hostID, domain)
	if !s.claim(id) {
		return Settings{}, ErrBusy
	}
	defer s.release(id)
	current, err := s.SiteSettings(ctx, hostID, domain)
	if err != nil {
		return Settings{}, err
	}
	existing := map[string]bool{}
	for _, user := range current.AuthUsers {
		existing[user] = true
	}
	for _, user := range users {
		if user.Password == "" && !existing[user.User] {
			return Settings{}, invalid("新用户 %s 需要设置密码", user.User)
		}
	}
	slug := slugOf(domain)
	if clean.Upstream != nil && !current.Proxy {
		return Settings{}, invalid("只有反向代理网站可以配置负载均衡")
	}
	php := clean.PHP
	if php == current.PHP {
		php = ""
	} else if php != "" && current.PHP == "" {
		return Settings{}, invalid("只有 PHP 网站可以选择 PHP 版本")
	}
	if clean.Rewrite != nil && clean.Rewrite.Template != "custom" && current.Proxy {
		return Settings{}, invalid("反向代理网站的路径由后端处理，不能使用伪静态模板")
	}
	script := settingsWriteScript(slug, renderSettings(slug, clean), users, clean.Upstream, clean.Tuning, php, clean.CC)
	if len(asRoot(script)) > maxSettingsScript {
		return Settings{}, invalid("规则太多，超出了一次能写入的长度：请减少重定向、自定义规则或防护规则")
	}
	output, err := s.run(ctx, hostID, script, 60*time.Second)
	if err != nil {
		return Settings{}, err
	}
	if !strings.Contains(output, "__INSTALLED__") {
		return Settings{}, errors.New("设置没有生效")
	}
	clean.Allow, clean.Deny = nonNil(clean.Allow), nonNil(clean.Deny)
	clean.Proxy = current.Proxy
	return s.SiteSettings(ctx, hostID, domain)
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
