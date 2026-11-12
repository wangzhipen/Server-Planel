package sitessl

import (
	"regexp"
	"strings"
)

// Rewrite rules (伪静态) and path redirects, kept as two more include files:
//   - paths.conf   path redirects, before the site-wide redirect,
//   - rewrite.conf a framework's "unknown path → front controller" rule
//     and the operator's own rewrite lines.
//
// Both are server-level rewrite-module directives, never locations: PHP and
// proxy sites already have "location /", and a second one fails nginx -t.
// Server-level rewrites run before a location is chosen, so the template
// skips existing files and the ACME challenge path itself.

// Rewrite is a template name plus custom lines.
type Rewrite struct {
	Template string `json:"template"`
	Custom   string `json:"custom,omitempty"`
}

// PathRedirect sends one path (or every path under a prefix) elsewhere.
type PathRedirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Code   int    `json:"code"`
	Prefix bool   `json:"prefix"`
}

const (
	maxPathRedirects = 30
	maxCustomRewrite = 1500
	// hostexec refuses commands over 8192 characters.
	maxSettingsScript = 8000
)

// rewriteTemplates are the front-controller targets of the templates; the
// rule is applied only when the requested file does not exist.
var rewriteTemplates = map[string]string{
	"wordpress": "rewrite ^ /index.php last;",
	"laravel":   "rewrite ^ /index.php last;",
	"thinkphp":  "rewrite ^(.*)$ /index.php?s=$1 last;",
	"typecho":   "rewrite ^(.*)$ /index.php$1 last;",
	"spa":       "rewrite ^ /index.html last;",
}

var (
	pathPattern     = regexp.MustCompile(`^/[A-Za-z0-9._~%/+@-]*$`)
	pathTarget      = regexp.MustCompile(`^/[A-Za-z0-9._~%/+@=&?-]*$`)
	customStatement = regexp.MustCompile(`^(rewrite\s+\S+\s+\S+(\s+(last|break|redirect|permanent))?;|return\s+[0-9]{3}(\s+\S+)?;|set\s+\$[A-Za-z0-9_]+\s+\S+;|break;)$`)
	customIfOpen    = regexp.MustCompile(`^if\s+\([^{}]+\)\s*\{$`)
	customIfLine    = regexp.MustCompile(`^if\s+\([^{}]+\)\s*\{\s*(.+?)\s*\}$`)
	// Directives a custom line may never mention, even inside an if block.
	customForbidden = regexp.MustCompile(`(?i)(include|root|alias|load_module|lua|perl|js_|proxy_|fastcgi_|uwsgi_|scgi_|ssl_|\.\.)`)
)

func normalizeRewrite(rewrite *Rewrite, proxy bool) (*Rewrite, error) {
	if rewrite == nil {
		return nil, nil
	}
	template := strings.TrimSpace(rewrite.Template)
	custom := strings.TrimSpace(strings.ReplaceAll(rewrite.Custom, "\r", ""))
	if template != "" && template != "custom" {
		if _, ok := rewriteTemplates[template]; !ok {
			return nil, invalid("不支持的伪静态模板 %s", template)
		}
		if proxy {
			return nil, invalid("反向代理网站的路径由后端处理，不能使用伪静态模板")
		}
	}
	if len(custom) > maxCustomRewrite {
		return nil, invalid("自定义规则最长 %d 个字符", maxCustomRewrite)
	}
	depth := 0
	for number, line := range strings.Split(custom, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		allowed := customStatement.MatchString(line) || customIfOpen.MatchString(line) || line == "}"
		if inner := customIfLine.FindStringSubmatch(line); inner != nil {
			allowed = customStatement.MatchString(inner[1])
		}
		if !allowed || customForbidden.MatchString(line) || strings.ContainsAny(line, "'`\\") {
			return nil, invalid("自定义规则第 %d 行不支持：只能写 rewrite、return、set、if 和 break", number+1)
		}
		if customIfOpen.MatchString(line) {
			depth++
		} else if line == "}" {
			depth--
		}
		if depth < 0 || depth > 1 {
			return nil, invalid("自定义规则第 %d 行：花括号不配对，if 不能嵌套", number+1)
		}
	}
	if depth != 0 {
		return nil, invalid("自定义规则的花括号不配对")
	}
	if (template == "" || template == "custom") && custom == "" {
		return nil, nil
	}
	if template == "" {
		template = "custom"
	}
	return &Rewrite{Template: template, Custom: custom}, nil
}

func normalizePaths(rules []PathRedirect) ([]PathRedirect, error) {
	out := []PathRedirect{}
	seen := map[string]bool{}
	for _, rule := range rules {
		from, to := strings.TrimSpace(rule.From), strings.TrimSpace(rule.To)
		if from == "" && to == "" {
			continue
		}
		if !pathPattern.MatchString(from) || strings.Contains(from, "..") {
			return nil, invalid("来源路径 %s 要以 / 开头，只能包含字母、数字和 . _ ~ %% / + @ -", from)
		}
		if strings.HasPrefix(from, "/.well-known/") {
			return nil, invalid("不能重定向 /.well-known/，证书验证要用它")
		}
		if !pathTarget.MatchString(to) && !targetPattern.MatchString(to) {
			return nil, invalid("%s 的目标要写站内路径（/new）或 http:// https:// 开头的地址", from)
		}
		if to == from {
			return nil, invalid("%s 重定向到它自己，会造成循环跳转", from)
		}
		if rule.Prefix && strings.Contains(to, "?") {
			return nil, invalid("%s 是前缀规则，目标里不能带 ?：后面的路径会接在目标末尾", from)
		}
		if rule.Prefix && strings.HasPrefix(to, from) {
			return nil, invalid("%s 的目标在它自己下面，会造成循环跳转", from)
		}
		key := from + map[bool]string{true: "*", false: ""}[rule.Prefix]
		if seen[key] {
			return nil, invalid("来源路径 %s 重复", from)
		}
		seen[key] = true
		code := rule.Code
		if code != 302 {
			code = 301
		}
		out = append(out, PathRedirect{From: from, To: to, Code: code, Prefix: rule.Prefix})
	}
	if len(out) > maxPathRedirects {
		return nil, invalid("重定向规则最多 %d 条", maxPathRedirects)
	}
	return out, nil
}

// nginxRegexQuote escapes a validated path for a PCRE pattern.
func nginxRegexQuote(path string) string {
	return regexp.QuoteMeta(path)
}

func renderPaths(rules []PathRedirect) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(markLine(rules))
	for _, rule := range rules {
		flag := "permanent"
		if rule.Code == 302 {
			flag = "redirect"
		}
		if rule.Prefix {
			// /old/ → /new/ keeps what follows the prefix.
			b.WriteString("rewrite ^" + nginxRegexQuote(rule.From) + "(.*)$ " + rule.To + "$1 " + flag + ";\n")
		} else {
			b.WriteString("rewrite ^" + nginxRegexQuote(rule.From) + "$ " + rule.To + " " + flag + ";\n")
		}
	}
	return b.String()
}

func renderRewrite(rewrite *Rewrite) string {
	if rewrite == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(markLine(rewrite))
	if rule, ok := rewriteTemplates[rewrite.Template]; ok {
		b.WriteString("set $sp_rewrite 1;\nif (-e $request_filename) { set $sp_rewrite \"\"; }\nif ($uri ~ \"^/\\.well-known/\") { set $sp_rewrite \"\"; }\nif ($sp_rewrite) { " + rule + " }\n")
	}
	if rewrite.Custom != "" {
		b.WriteString(rewrite.Custom + "\n")
	}
	return b.String()
}
