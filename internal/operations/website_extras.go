package operations

import (
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// websiteSiteContent is the nginx server block of a panel site: static files,
// a reverse proxy, or PHP through PHP-FPM (the socket is filled in on the
// host, see phpSocketStep). Each site logs to its own files, and its extras
// (access rules, Security Center tuning) live in their own include directory
// so editing the site keeps them.
func websiteSiteContent(request protocol.OperationRequest, domain, slug string, port int) string {
	content := "server {\n    listen " + strconv.Itoa(port) + ";\n    server_name " + domain + ";\n" +
		"    access_log /var/log/nginx/" + slug + ".access.log;\n    error_log /var/log/nginx/" + slug + ".error.log;\n" +
		"    include /etc/nginx/server-panel.d/" + slug + "/*.conf;\n"
	switch {
	case request.Proxy != "":
		sslSNI := ""
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.Proxy)), "https://") {
			sslSNI = " proxy_ssl_server_name on;"
		}
		content += "    location / { proxy_pass " + request.Proxy + ";" + sslSNI + " proxy_http_version 1.1; proxy_set_header Upgrade $http_upgrade; proxy_set_header Connection $http_connection; proxy_set_header Host $host; proxy_set_header X-Real-IP $remote_addr; proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for; proxy_set_header X-Forwarded-Proto $scheme; }\n"
	case request.Kind == "php":
		content += "    root " + request.Root + ";\n    index index.php index.html;\n" +
			"    location / { try_files $uri $uri/ /index.php?$query_string; }\n" +
			"    location ~ \\.php$ { try_files $uri =404; include fastcgi_params; fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name; fastcgi_pass " + phpSocketPlaceholder + "; }\n" +
			"    location ~ /\\.(?!well-known) { deny all; }\n"
	default:
		content += "    root " + request.Root + ";\n    index index.html;\n"
	}
	return content + "}\n"
}

const phpSocketPlaceholder = "__SERVER_PANEL_PHP_FPM__"

// phpSocketStep finds the PHP-FPM socket of the site: the one chosen in its
// settings (php.sock beside its include files) while it runs, else the
// first of the host (Debian and RHEL layouts). It writes it into the staged
// config.
func phpSocketStep(slug string) string {
	return `sock=$(sudo -n cat /etc/nginx/server-panel.d/` + slug + `/php.sock 2>/dev/null || true); if [ -z "$sock" ] || ! sudo -n test -S "$sock"; then sock=$(ls /run/php/php*-fpm.sock /run/php-fpm/www.sock /run/php-fpm/*.sock /var/run/php-fpm/*.sock 2>/dev/null | head -n 1); fi; ` +
		`[ -n "$sock" ] || { echo 'PHP-FPM is not running on this host; install PHP from Software first' >&2; exit 1; }; ` +
		`sed -i "s#` + phpSocketPlaceholder + `#unix:$sock#" "$tmp"; `
}

// websiteStatsCommand summarises the last 20000 requests of the site's
// access log (the shared log when the site has none yet): totals, status
// codes, the busiest addresses and paths, and requests per hour.
func websiteStatsCommand(slug string) string {
	return `set -eu; f=; for c in /var/log/nginx/` + slug + `.access.log /var/log/nginx/access.log; do if sudo -n test -r "$c"; then f=$c; break; fi; done; ` +
		`[ -n "$f" ] || { echo 'none'; exit 0; }; echo "file $f"; tmp=$(mktemp); trap 'rm -f -- "$tmp"' EXIT; ` +
		`sudo -n tail -n 20000 -- "$f" | awk '{ n++; ip[$1]++; st[$9]++; p=$7; sub(/\?.*/, "", p); url[p]++; if ($10 ~ /^[0-9]+$/) b+=$10; hr[substr($4, 2, 14)]++ } ` +
		`END { print "total", n+0; print "bytes", b+0; for (k in st) print "status", k, st[k]; for (k in ip) print "ip", ip[k], k; for (k in url) print "url", url[k], k; for (k in hr) print "hour", k, hr[k] }' > "$tmp"; ` +
		`grep -E '^(total|bytes|status) ' "$tmp" || true; grep '^ip ' "$tmp" | sort -k2,2nr | head -n 10 || true; grep '^url ' "$tmp" | sort -k2,2nr | head -n 10 || true; grep '^hour ' "$tmp" | tail -n 72 || true`
}

// websiteAccessCommand writes the site's access rules: an IP allowlist,
// Basic Auth and a per-address request rate. Empty rules remove the files.
// The previous files are restored when nginx rejects the result.
func websiteAccessCommand(request protocol.OperationRequest, slug string) string {
	dir := "/etc/nginx/server-panel.d/" + slug
	zoneName := "sp_" + strings.ReplaceAll(slug, "-", "_")
	rules := "# Managed by Server Panel (website access rules).\n"
	if request.AuthUser != "" {
		rules += "# auth-user: " + request.AuthUser + "\n"
	}
	if request.RateLimit > 0 {
		rules += "# rate: " + strconv.Itoa(request.RateLimit) + "\n"
	}
	for _, entry := range request.Allow {
		rules += "allow " + entry + ";\n"
	}
	if len(request.Allow) > 0 {
		rules += "deny all;\n"
	}
	if request.AuthUser != "" {
		rules += "auth_basic \"Restricted\";\nauth_basic_user_file " + dir + "/htpasswd;\n"
	}
	zone := ""
	if request.RateLimit > 0 {
		burst := max(10, request.RateLimit*2)
		rules += "limit_req zone=" + zoneName + " burst=" + strconv.Itoa(burst) + " nodelay;\nlimit_req_status 429;\n"
		zone = "limit_req_zone $binary_remote_addr zone=" + zoneName + ":10m rate=" + strconv.Itoa(request.RateLimit) + "r/s;\n"
	}
	empty := len(request.Allow) == 0 && request.AuthUser == "" && request.RateLimit == 0
	site := "/etc/nginx/conf.d/server-panel-" + slug + ".conf"
	script := "set -eu; command -v nginx >/dev/null 2>&1 || { echo 'nginx is not installed' >&2; exit 1; }; " +
		"site=" + shellQuote(site) + "; if ! sudo -n test -f \"$site\"; then site=\"$site.disabled\"; fi; " +
		"sudo -n test -f \"$site\" || { echo 'the site does not exist' >&2; exit 1; }; " +
		"sudo -n grep -q " + shellQuote("server-panel.d/"+slug+"/") + " \"$site\" || { echo 'this site predates access rules; save it once in the panel first' >&2; exit 1; }; " +
		"dir=" + shellQuote(dir) + "; rules=\"$dir/access.conf\"; pass=\"$dir/htpasswd\"; zone=" + shellQuote("/etc/nginx/conf.d/sp-limit-"+slug+".conf") + "; " +
		"keep=$(mktemp -d); restore() { for f in access.conf htpasswd; do if [ -e \"$keep/$f\" ]; then sudo -n cp -p -- \"$keep/$f\" \"$dir/$f\"; else sudo -n rm -f -- \"$dir/$f\"; fi; done; if [ -e \"$keep/zone\" ]; then sudo -n cp -p -- \"$keep/zone\" \"$zone\"; else sudo -n rm -f -- \"$zone\"; fi; }; " +
		"trap 'sudo -n rm -rf -- \"$keep\"' EXIT; sudo -n mkdir -p -- \"$dir\"; " +
		"for f in access.conf htpasswd; do if sudo -n test -e \"$dir/$f\"; then sudo -n cp -p -- \"$dir/$f\" \"$keep/$f\"; fi; done; if sudo -n test -e \"$zone\"; then sudo -n cp -p -- \"$zone\" \"$keep/zone\"; fi; "
	if empty {
		script += "sudo -n rm -f -- \"$rules\" \"$pass\" \"$zone\"; "
	} else {
		script += "printf '%s' " + shellQuote(rules) + " | sudo -n tee -- \"$rules\" >/dev/null; sudo -n chmod 644 -- \"$rules\"; "
		switch {
		case request.AuthHash != "":
			// The nginx workers read the password file; it holds a hash only.
			script += "printf '%s\\n' " + shellQuote(request.AuthUser+":"+request.AuthHash) + " | sudo -n tee -- \"$pass\" >/dev/null; " +
				"group=$(ps -C nginx -o group= | awk '$1 != \"root\" {print $1; exit}'); if [ -n \"$group\" ]; then sudo -n chgrp -- \"$group\" \"$pass\"; sudo -n chmod 640 -- \"$pass\"; else sudo -n chmod 644 -- \"$pass\"; fi; "
		case request.AuthUser != "":
			script += "sudo -n test -s \"$pass\" || { restore; echo 'set a password for the new user' >&2; exit 1; }; " +
				"sudo -n sed -i " + shellQuote("s/^[^:]*:/"+request.AuthUser+":/") + " \"$pass\"; "
		default:
			script += "sudo -n rm -f -- \"$pass\"; "
		}
		if zone != "" {
			script += "printf '%s' " + shellQuote(zone) + " | sudo -n tee -- \"$zone\" >/dev/null; sudo -n chmod 644 -- \"$zone\"; "
		} else {
			script += "sudo -n rm -f -- \"$zone\"; "
		}
	}
	return script + "if ! sudo -n nginx -t; then restore; exit 1; fi; if ! sudo -n systemctl reload nginx; then restore; sudo -n systemctl reload nginx || true; exit 1; fi; echo 'access rules applied'"
}
