package sitessl

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

// Tuning is how a site serves: compression, browser caching, hotlink
// protection, the upload limit, a bandwidth cap and its own error pages.
// It is one more include file (tuning.conf); error pages live beside it in
// errors/, served from an internal location.
type Tuning struct {
	Gzip bool `json:"gzip"`
	// CacheDays lets browsers keep static files (images, CSS, scripts, fonts)
	// for that many days; 0 leaves caching to the backend.
	CacheDays int      `json:"cacheDays"`
	Hotlink   *Hotlink `json:"hotlink,omitempty"`
	// UploadMB is the largest request body; 0 keeps nginx's default (1 MB).
	UploadMB int `json:"uploadMB"`
	// RateKB caps each connection's download speed (KB/s); 0 is no cap.
	RateKB int `json:"rateKB"`
	// ErrorPages maps "404" and "50x" to the text shown instead of nginx's
	// own page.
	ErrorPages map[string]string `json:"errorPages,omitempty"`
}

// Hotlink refuses images and media requested from other sites' pages.
type Hotlink struct {
	// Allowed are further sites that may embed the files (the site's own
	// names always may).
	Allowed []string `json:"allowed"`
	// Empty lets requests without a Referer through (typed addresses, apps).
	Empty      bool     `json:"empty"`
	Extensions []string `json:"extensions"`
}

var (
	extensionPattern = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
	// A referer pattern nginx accepts: a name, optionally with a leading *.
	refererPattern = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	// The sockets the panel may point a PHP site at.
	phpSocketPattern = regexp.MustCompile(`^/(var/)?run/php(-fpm)?/[A-Za-z0-9._-]+\.sock$`)
)

var defaultHotlinkExtensions = []string{"jpg", "jpeg", "png", "gif", "webp", "svg", "mp4", "mp3"}

const (
	errorRoot    = "/.server-panel-error/"
	maxErrorText = 2000
)

func normalizeTuning(t *Tuning) (*Tuning, error) {
	if t == nil {
		return nil, nil
	}
	out := &Tuning{Gzip: t.Gzip}
	if t.CacheDays < 0 || t.CacheDays > 365 {
		return nil, invalid("浏览器缓存天数需在 0–365 之间")
	}
	if t.UploadMB < 0 || t.UploadMB > 10240 {
		return nil, invalid("上传大小需在 0–10240 MB 之间")
	}
	if t.RateKB < 0 || t.RateKB > 1048576 {
		return nil, invalid("限速需在 0–1048576 KB/s 之间")
	}
	out.CacheDays, out.UploadMB, out.RateKB = t.CacheDays, t.UploadMB, t.RateKB
	if t.Hotlink != nil {
		hotlink := &Hotlink{Allowed: []string{}, Empty: t.Hotlink.Empty, Extensions: []string{}}
		seen := map[string]bool{}
		for _, value := range t.Hotlink.Allowed {
			value = strings.ToLower(strings.TrimSpace(value))
			if value == "" || seen[value] {
				continue
			}
			if !refererPattern.MatchString(value) {
				return nil, invalid("允许引用的网站 %s 不是有效的域名（可以写 *.example.com）", value)
			}
			seen[value] = true
			hotlink.Allowed = append(hotlink.Allowed, value)
		}
		for _, value := range t.Hotlink.Extensions {
			value = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), "."))
			if value == "" || seen["."+value] {
				continue
			}
			if !extensionPattern.MatchString(value) {
				return nil, invalid("文件类型 %s 不正确", value)
			}
			seen["."+value] = true
			hotlink.Extensions = append(hotlink.Extensions, value)
		}
		if len(hotlink.Allowed) > 50 || len(hotlink.Extensions) > 30 {
			return nil, invalid("防盗链的网站最多 50 个，文件类型最多 30 个")
		}
		if len(hotlink.Extensions) == 0 {
			hotlink.Extensions = append(hotlink.Extensions, defaultHotlinkExtensions...)
		}
		out.Hotlink = hotlink
	}
	for code, text := range t.ErrorPages {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if code != "404" && code != "50x" {
			return nil, invalid("只能设置 404 和 50x 错误页")
		}
		if len(text) > maxErrorText {
			return nil, invalid("错误页文字最长 %d 个字符", maxErrorText)
		}
		if out.ErrorPages == nil {
			out.ErrorPages = map[string]string{}
		}
		out.ErrorPages[code] = text
	}
	if !out.Gzip && out.CacheDays == 0 && out.Hotlink == nil && out.UploadMB == 0 && out.RateKB == 0 && len(out.ErrorPages) == 0 {
		return nil, nil
	}
	return out, nil
}

const staticFiles = `\.(css|js|mjs|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3)$`

func renderTuning(slug string, t *Tuning) string {
	if t == nil {
		return ""
	}
	mark, _ := json.Marshal(t)
	var b strings.Builder
	b.WriteString(settingsMark + string(mark) + "\n")
	if t.Gzip {
		b.WriteString("gzip on;\ngzip_vary on;\ngzip_proxied any;\ngzip_comp_level 5;\ngzip_min_length 1024;\ngzip_types text/plain text/css text/xml text/javascript application/javascript application/json application/xml application/rss+xml image/svg+xml font/ttf font/otf;\n")
	}
	if t.CacheDays > 0 {
		// expires takes a variable, so only static files get the header.
		fmt.Fprintf(&b, "set $sp_expires off;\nif ($uri ~* \"%s\") { set $sp_expires %dd; }\nexpires $sp_expires;\n", staticFiles, t.CacheDays)
	}
	if t.Hotlink != nil {
		b.WriteString("valid_referers")
		if t.Hotlink.Empty {
			b.WriteString(" none blocked")
		}
		b.WriteString(" server_names")
		for _, name := range t.Hotlink.Allowed {
			b.WriteString(" " + name)
		}
		fmt.Fprintf(&b, ";\nset $sp_hotlink \"\";\nif ($uri ~* \"\\.(%s)$\") { set $sp_hotlink 1; }\nif ($invalid_referer) { set $sp_hotlink \"${sp_hotlink}1\"; }\nif ($sp_hotlink = 11) { return 403; }\n", strings.Join(t.Hotlink.Extensions, "|"))
	}
	if t.UploadMB > 0 {
		fmt.Fprintf(&b, "client_max_body_size %dm;\n", t.UploadMB)
	}
	if t.RateKB > 0 {
		fmt.Fprintf(&b, "limit_rate %dk;\n", t.RateKB)
	}
	if len(t.ErrorPages) > 0 {
		if _, ok := t.ErrorPages["404"]; ok {
			b.WriteString("error_page 404 " + errorRoot + "404.html;\n")
		}
		if _, ok := t.ErrorPages["50x"]; ok {
			b.WriteString("error_page 500 502 503 504 " + errorRoot + "50x.html;\n")
		}
		b.WriteString("location ^~ " + errorRoot + " {\n    internal;\n    alias " + includeRoot + "/" + slug + "/errors/;\n    auth_basic off;\n    allow all;\n}\n")
	}
	return b.String()
}

// errorPage is the page shown for code: the operator's text, line by line.
func errorPage(code, text string) string {
	title := map[string]string{"404": "404 Not Found", "50x": "Service unavailable"}[code]
	var body strings.Builder
	for _, line := range strings.Split(text, "\n") {
		body.WriteString("<p>" + html.EscapeString(strings.TrimSpace(line)) + "</p>")
	}
	return "<!doctype html><html><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>" + title + "</title><style>body{font-family:system-ui,sans-serif;max-width:40rem;margin:15vh auto;padding:0 1rem;color:#333;line-height:1.6}h1{font-size:1.4rem}</style></head><body><h1>" + title + "</h1>" + body.String() + "</body></html>\n"
}

// tuningScript writes the error pages and points a PHP site at a socket.
// It runs inside settingsWriteScript, after its backups were made.
func tuningScript(t *Tuning, php string) string {
	var b strings.Builder
	b.WriteString("rm -rf \"$D/errors\"\n")
	if t != nil && len(t.ErrorPages) > 0 {
		b.WriteString("mkdir -p \"$D/errors\"\n")
		codes := make([]string, 0, len(t.ErrorPages))
		for code := range t.ErrorPages {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		for _, code := range codes {
			fmt.Fprintf(&b, "printf '%%s' %s > \"$D/errors/%s.html\"\n", shellQuote(errorPage(code, t.ErrorPages[code])), code)
		}
	}
	if php != "" {
		fmt.Fprintf(&b, "[ -S %[1]s ] || { echo \"__FAILED__ PHP-FPM socket %[2]s is not running\"; restore; exit 1; }\nsed -i 's#fastcgi_pass unix:[^;]*;#fastcgi_pass unix:%[2]s;#' \"$C\"\nprintf '%%s\\n' %[1]s > \"$D/php.sock\"\n", shellQuote(php), php)
	}
	return b.String()
}

// phpRead lists the PHP-FPM sockets of the host and the site's own.
const phpRead = `grep -m 1 -o 'fastcgi_pass unix:[^;]*' "$C" 2>/dev/null | sed 's/^fastcgi_pass unix:/php /'
for s in /run/php/*.sock /run/php-fpm/*.sock /var/run/php-fpm/*.sock; do [ -S "$s" ] && echo "phpsock $s"; done
`

// PHPSocket is a running PHP-FPM of the host, with its version when the
// socket's name says it.
type PHPSocket struct {
	Path    string `json:"path"`
	Version string `json:"version,omitempty"`
}

var phpVersion = regexp.MustCompile(`php(\d+(\.\d+)?)`)

func parsePHP(line string, settings *Settings) bool {
	if path, ok := strings.CutPrefix(line, "php "); ok {
		settings.PHP = strings.TrimSpace(path)
		return true
	}
	if path, ok := strings.CutPrefix(line, "phpsock "); ok {
		path = strings.TrimSpace(path)
		socket := PHPSocket{Path: path}
		if match := phpVersion.FindStringSubmatch(path[strings.LastIndex(path, "/"):]); match != nil {
			socket.Version = match[1]
		}
		for _, known := range settings.PHPSockets {
			if known.Path == path {
				return true
			}
		}
		settings.PHPSockets = append(settings.PHPSockets, socket)
		return true
	}
	return false
}

func parseTuning(data string) *Tuning {
	var tuning Tuning
	if json.Unmarshal([]byte(data), &tuning) != nil {
		return nil
	}
	clean, err := normalizeTuning(&tuning)
	if err != nil {
		return nil
	}
	return clean
}
