package restoredrill

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
)

// Scripts run as root inside the throwaway machine, through the panel's
// host command channel. They are POSIX sh, indented with spaces only (a
// literal tab trips the Agent shell's completion), and every value from a
// backup is quoted.

var tableName = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }

// Software lists what a drill installs before the network is cut.
type Software struct {
	Engine string // mysql | mariadb | postgresql | ""
	Web    bool
	PHP    bool
}

// installScript installs the software with the distribution's package
// manager, plus iptables and curl the drill itself needs.
func installScript(software Software) string {
	debian := []string{"iptables", "curl", "ca-certificates"}
	rhel := []string{"iptables", "curl", "ca-certificates"}
	switch software.Engine {
	case "mysql":
		debian, rhel = append(debian, "mysql-server"), append(rhel, "mysql-server")
	case "mariadb":
		debian, rhel = append(debian, "mariadb-server"), append(rhel, "mariadb-server")
	case "postgresql":
		debian, rhel = append(debian, "postgresql"), append(rhel, "postgresql-server")
	}
	if software.Web {
		debian, rhel = append(debian, "nginx"), append(rhel, "nginx")
	}
	if software.PHP {
		debian, rhel = append(debian, "php-fpm", "php-mysql"), append(rhel, "php-fpm", "php-mysqlnd")
	}
	lines := []string{
		"set -e",
		"export DEBIAN_FRONTEND=noninteractive",
		"if command -v apt-get >/dev/null 2>&1; then",
		"  apt-get update -qq",
		"  apt-get install -y -qq " + strings.Join(debian, " ") + " >/dev/null",
		"elif command -v dnf >/dev/null 2>&1; then",
		"  dnf install -y -q " + strings.Join(rhel, " ") + " >/dev/null",
		"elif command -v yum >/dev/null 2>&1; then",
		"  yum install -y -q " + strings.Join(rhel, " ") + " >/dev/null",
		"else",
		"  echo 'no supported package manager'; exit 3",
		"fi",
	}
	switch software.Engine {
	case "mysql", "mariadb":
		lines = append(lines, "for unit in mysql mysqld mariadb; do systemctl enable --now \"$unit\" >/dev/null 2>&1 && break; done")
	case "postgresql":
		lines = append(lines,
			"if command -v postgresql-setup >/dev/null 2>&1; then postgresql-setup --initdb >/dev/null 2>&1 || true; fi",
			"systemctl enable --now postgresql >/dev/null 2>&1 || true")
	}
	if software.PHP {
		lines = append(lines, "for unit in $(systemctl list-unit-files 'php*-fpm.service' --no-legend 2>/dev/null | cut -d' ' -f1); do systemctl enable --now \"$unit\" >/dev/null 2>&1 || true; done")
	}
	return strings.Join(lines, "\n")
}

// lockScript is the in-machine outbound rule, the second layer after the
// sandbox's own: established connections (the panel's), loopback and the
// Agent's current peers stay open. In internet mode DNS and public
// addresses also stay open; private networks and denied addresses do not.
// In none mode nothing new leaves the machine.
func lockScript(mode string, deny []string) string {
	lines := []string{
		"set -e",
		"command -v iptables >/dev/null 2>&1 || { echo 'iptables is missing'; exit 3; }",
		"iptables -N SPDRILL 2>/dev/null || iptables -F SPDRILL",
		"iptables -A SPDRILL -o lo -j ACCEPT",
		"iptables -A SPDRILL -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT",
		"for peer in $(ss -Htnp state established 2>/dev/null | grep -i agent | awk '{print $4}' | sed 's/:[0-9]*$//' | tr -d '[]' | sort -u); do iptables -A SPDRILL -d \"$peer\" -j ACCEPT 2>/dev/null || true; done",
	}
	if mode == "internet" {
		lines = append(lines, "iptables -A SPDRILL -p udp --dport 53 -j ACCEPT", "iptables -A SPDRILL -p tcp --dport 53 -j ACCEPT")
		for _, item := range append(append([]string{}, privateRanges...), deny...) {
			lines = append(lines, "iptables -A SPDRILL -d "+quote(item)+" -j DROP")
		}
		lines = append(lines, "iptables -A SPDRILL -j RETURN")
	} else {
		lines = append(lines, "iptables -A SPDRILL -j DROP")
	}
	lines = append(lines, "iptables -C OUTPUT -j SPDRILL 2>/dev/null || iptables -I OUTPUT 1 -j SPDRILL", "echo LOCKED")
	return strings.Join(lines, "\n")
}

var privateRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}

// probeTargets are tried once outbound is cut: none may answer.
var probeTargets = []string{"1.1.1.1/443", "114.114.114.114/53", "8.8.8.8/53"}

// probeScript reports OPEN when any outside address answers, else CLOSED;
// it also checks the in-machine rule ends in DROP.
func probeScript() string {
	lines := []string{"open=no"}
	for _, target := range probeTargets {
		lines = append(lines, "if timeout 6 bash -c 'exec 3<>/dev/tcp/"+target+"' 2>/dev/null; then open=yes; fi")
	}
	lines = append(lines,
		"iptables -S SPDRILL 2>/dev/null | tail -n 1 | grep -q -- '-j DROP' || open=rule",
		"echo \"PROBE $open\"")
	return strings.Join(lines, "\n")
}

// quietScript stops scheduled jobs and mail in the machine, so nothing a
// restore brings back sends mail or runs jobs.
func quietScript() string {
	return "for unit in cron crond anacron atd postfix exim4 sendmail; do systemctl stop \"$unit\" >/dev/null 2>&1 || true; systemctl mask --runtime \"$unit\" >/dev/null 2>&1 || true; done\necho QUIET"
}

// restoreFilesScript unpacks the archive where the directory was: its top
// entry is the directory's own name.
func restoreFilesScript(archive, directory string) string {
	parent := path.Dir(path.Clean(directory))
	return strings.Join([]string{
		"set -e",
		"mkdir -p -- " + quote(parent),
		"tar --numeric-owner -xzpf " + quote(archive) + " -C " + quote(parent),
		"rm -f -- " + quote(archive),
		"echo RESTORED",
	}, "\n")
}

// filesCheckScript counts the regular files and hashes the samples (paths
// are relative to the directory's parent).
func filesCheckScript(directory string, samples []backupcenter.FileSample) string {
	parent := path.Dir(path.Clean(directory))
	lines := []string{
		"cd -- " + quote(parent) + " || exit 3",
		"echo \"N $(find " + quote(path.Base(path.Clean(directory))) + " -type f 2>/dev/null | wc -l)\"",
	}
	for _, sample := range samples {
		lines = append(lines, "if [ -f "+quote(sample.Path)+" ]; then echo \"H $(sha256sum -- "+quote(sample.Path)+" | cut -d' ' -f1) \""+quote(sample.Path)+"; else echo \"M \""+quote(sample.Path)+"; fi")
	}
	return strings.Join(lines, "\n")
}

// parseFilesCheck reads filesCheckScript's output.
func parseFilesCheck(output string) (int64, map[string]string) {
	count := int64(-1)
	hashes := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "N "):
			if value, err := strconv.ParseInt(strings.TrimSpace(line[2:]), 10, 64); err == nil {
				count = value
			}
		case strings.HasPrefix(line, "H "):
			parts := strings.SplitN(line[2:], " ", 2)
			if len(parts) == 2 {
				hashes[parts[1]] = parts[0]
			}
		case strings.HasPrefix(line, "M "):
			hashes[line[2:]] = ""
		}
	}
	return count, hashes
}

// mysqlClient finds the client: MariaDB may ship only "mariadb".
func mysqlClient(string) string { return `"$(command -v mysql || command -v mariadb)"` }

// restoreDatabaseScript creates the database and imports the dump.
func restoreDatabaseScript(engine, database, dump string) string {
	if engine == "postgresql" {
		return strings.Join([]string{
			"set -e",
			"chmod 0644 " + quote(dump),
			"cd /tmp",
			"su postgres -s /bin/sh -c " + quote("createdb "+quote(database)),
			"su postgres -s /bin/sh -c " + quote("psql -q -v ON_ERROR_STOP=1 -d "+quote(database)+" -f "+quote(dump)) + " >/tmp/sp-drill-import.log 2>&1",
			"rm -f -- " + quote(dump),
			"echo RESTORED",
		}, "\n")
	}
	client := mysqlClient(engine)
	safeDB := strings.ReplaceAll(database, "`", "``")
	return strings.Join([]string{
		"set -e",
		client + " -e " + quote("CREATE DATABASE IF NOT EXISTS `"+safeDB+"`"),
		client + " " + quote(database) + " < " + quote(dump),
		"rm -f -- " + quote(dump),
		"echo RESTORED",
	}, "\n")
}

// listTablesScript prints "T name" for every table of the database.
func listTablesScript(engine, database string) string {
	if engine == "postgresql" {
		return "su postgres -s /bin/sh -c " + quote("psql -At -d "+quote(database)+" -c "+quote("SELECT tablename FROM pg_tables WHERE schemaname='public'")) + " | sed 's/^/T /'"
	}
	return mysqlClient(engine) + " -N -B -e 'SHOW TABLES' " + quote(database) + " | sed 's/^/T /'"
}

// countScript prints "C name rows" for each table (names are checked).
func countScript(engine, database string, tables []string) string {
	lines := []string{}
	for _, table := range tables {
		if !tableName.MatchString(table) {
			continue
		}
		if engine == "postgresql" {
			lines = append(lines, "printf 'C %s %s\\n' "+quote(table)+" \"$(su postgres -s /bin/sh -c "+quote("psql -At -d "+quote(database)+" -c "+quote(`SELECT COUNT(*) FROM "`+table+`"`))+")\"")
		} else {
			lines = append(lines, "printf 'C %s %s\\n' "+quote(table)+" \"$("+mysqlClient(engine)+" -N -B -e "+quote("SELECT COUNT(*) FROM `"+table+"`")+" "+quote(database)+")\"")
		}
	}
	return strings.Join(lines, "\n")
}

func parseTables(output string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if strings.HasPrefix(line, "T ") {
			out[strings.TrimSpace(line[2:])] = true
		}
	}
	return out
}

func parseCounts(output string) map[string]int64 {
	out := map[string]int64{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "C" {
			if value, err := strconv.ParseInt(fields[2], 10, 64); err == nil {
				out[fields[1]] = value
			}
		}
	}
	return out
}

// countedTables is the same subset TableCheck compares: present tables in
// name order, at most limit.
func countedTables(want map[string]int64, present map[string]bool, limit int) []string {
	names := []string{}
	for name := range want {
		if present[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) > limit {
		names = names[:limit]
	}
	return names
}

// Site is a website of the source host whose files the backup holds.
type Site struct {
	Domain string
	Root   string
	PHP    bool
}

// siteScript writes a plain virtual host for each site and restarts the
// web server.
func siteScript(sites []Site) string {
	lines := []string{
		"set -e",
		"sock=$(ls /run/php/php*-fpm.sock /run/php-fpm/www.sock 2>/dev/null | head -n 1 || true)",
		"rm -f /etc/nginx/sites-enabled/default",
	}
	for index, site := range sites {
		file := fmt.Sprintf("/etc/nginx/conf.d/sp-drill-%d.conf", index)
		lines = append(lines, "cat > "+file+" <<'SPDRILL'",
			"server {",
			"    listen 80;",
			"    server_name "+site.Domain+";",
			"    root "+site.Root+";",
			"    index index.php index.html index.htm;",
			"    location / { try_files $uri $uri/ /index.php?$args =404; }",
			"    location ~ \\.php$ { include fastcgi_params; fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name; fastcgi_pass unix:SOCKET; }",
			"}",
			"SPDRILL",
			"sed -i \"s#unix:SOCKET#unix:${sock:-/run/php/php-fpm.sock}#\" "+file)
	}
	lines = append(lines, "nginx -t >/dev/null 2>&1", "systemctl enable --now nginx >/dev/null 2>&1 || true", "systemctl restart nginx", "echo STARTED")
	return strings.Join(lines, "\n")
}

// requestScript asks the machine's own web server for a page with the
// site's Host header and prints the status ("000" when nothing answered).
func requestScript(domain, page string) string {
	return "curl -s -o /dev/null -m 15 -w '%{http_code}' -H " + quote("Host: "+domain) + " " + quote("http://127.0.0.1"+page) + " || true"
}

var siteDomain = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)

// staticSample is a sample file under a site's root that the web server
// serves as it is, for the site check when the home page needs a database
// that is not part of this drill.
func staticSample(root, directory string, samples []backupcenter.FileSample) string {
	parent := path.Dir(path.Clean(directory))
	for _, sample := range samples {
		full := path.Join(parent, sample.Path)
		relative := strings.TrimPrefix(full, path.Clean(root)+"/")
		if relative == full {
			continue
		}
		switch strings.ToLower(path.Ext(relative)) {
		case ".html", ".htm", ".css", ".js", ".txt", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp":
			return "/" + relative
		}
	}
	return ""
}
