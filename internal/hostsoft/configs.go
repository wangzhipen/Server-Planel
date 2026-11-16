package hostsoft

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ConfigSpec is a configuration file the panel knows how to check.
type ConfigSpec struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Candidates are the usual locations, first existing wins; Locate is a
	// command that prints the path (php.ini), tried first.
	Candidates []string `json:"-"`
	Locate     string   `json:"-"`
	// Validate checks the file in $F; exit 0 is valid. "" means the program
	// has no checker.
	Validate string `json:"-"`
	// Apply makes the change take effect: a reload that keeps connections,
	// or a restart (Restart true) the operator asks for explicitly.
	Apply   string `json:"-"`
	Restart bool   `json:"restart"`
}

// Configs is the list the editor offers.
var Configs = []ConfigSpec{
	{ID: "nginx", Title: "Nginx", Candidates: []string{"/etc/nginx/nginx.conf", "/usr/local/nginx/conf/nginx.conf", "/www/server/nginx/conf/nginx.conf"},
		Validate: `N=$(command -v nginx || echo /usr/local/nginx/sbin/nginx); "$N" -t -c "$F" 2>&1`,
		Apply:    `N=$(command -v nginx || echo /usr/local/nginx/sbin/nginx); systemctl reload nginx 2>/dev/null || "$N" -s reload`},
	{ID: "php", Title: "PHP (php.ini)", Locate: `command -v php >/dev/null 2>&1 && php -r 'echo php_ini_loaded_file();' 2>/dev/null`,
		Candidates: []string{"/etc/php.ini"},
		Validate:   `O=$(php -n -c "$F" -r 'echo "ok";' 2>&1); printf '%s\n' "$O"; case "$O" in *"syntax error"*|*"Fatal"*) exit 1 ;; esac`,
		Apply:      `for u in $(systemctl list-units --type=service --no-legend 'php*fpm*' 2>/dev/null | awk '{print $1}'); do systemctl reload "$u" || systemctl restart "$u"; done; true`},
	{ID: "mysql", Title: "MySQL / MariaDB", Candidates: []string{"/etc/my.cnf", "/etc/mysql/my.cnf", "/etc/mysql/mysql.conf.d/mysqld.cnf", "/etc/my.cnf.d/server.cnf", "/etc/mysql/mariadb.conf.d/50-server.cnf"},
		Validate: `M=$(command -v mysqld || command -v mariadbd); if [ -n "$M" ] && "$M" --verbose --help 2>/dev/null | grep -q -- '--validate-config'; then "$M" --defaults-file="$F" --validate-config --user=mysql 2>&1; else echo "__NOCHECK__"; fi`,
		Apply:    `systemctl restart mysql 2>/dev/null || systemctl restart mysqld 2>/dev/null || systemctl restart mariadb`, Restart: true},
	{ID: "postgresql", Title: "PostgreSQL", Locate: `command -v psql >/dev/null 2>&1 && su - postgres -c "psql -tAc 'show config_file'" 2>/dev/null | head -n 1 | tr -d ' '`,
		Candidates: []string{"/var/lib/pgsql/data/postgresql.conf", "/var/lib/postgresql/data/postgresql.conf"},
		Apply:      `for u in $(systemctl list-units --type=service --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}'); do systemctl restart "$u"; done; true`, Restart: true},
	{ID: "redis", Title: "Redis", Candidates: []string{"/etc/redis/redis.conf", "/etc/redis.conf", "/etc/redis/6379.conf"},
		Apply: `systemctl restart redis-server 2>/dev/null || systemctl restart redis`, Restart: true},
	{ID: "docker", Title: "Docker (daemon.json)", Candidates: []string{"/etc/docker/daemon.json"},
		Validate: `if dockerd --help 2>/dev/null | grep -q -- '--validate'; then dockerd --validate --config-file "$F" 2>&1; elif command -v python3 >/dev/null 2>&1; then python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$F" 2>&1 && echo "valid JSON"; else echo "__NOCHECK__"; fi`,
		Apply:    `systemctl restart docker`, Restart: true},
}

// ConfigTitle names a known configuration ("Nginx"); the id when unknown.
func ConfigTitle(id string) string {
	if spec, ok := configSpec(id); ok {
		return spec.Title
	}
	return id
}

func configSpec(id string) (ConfigSpec, bool) {
	for _, spec := range Configs {
		if spec.ID == id {
			return spec, true
		}
	}
	return ConfigSpec{}, false
}

// ConfigFile is a known configuration file on a host.
type ConfigFile struct {
	ConfigSpec
	Path      string   `json:"path"`
	Exists    bool     `json:"exists"`
	Checkable bool     `json:"checkable"`
	Content   string   `json:"content,omitempty"`
	Backups   []string `json:"backups"`
}

const maxBackups = 5

var backupName = regexp.MustCompile(`\.sp-bak-[0-9]{14}$`)

// locate prints the file's path, its backups ("B path") and nothing else.
func locateScript(spec ConfigSpec) string {
	var b strings.Builder
	b.WriteString("F=\n")
	if spec.Locate != "" {
		b.WriteString(`L=$(` + spec.Locate + `); [ -n "$L" ] && [ -f "$L" ] && F=$L` + "\n")
	}
	for _, candidate := range spec.Candidates {
		fmt.Fprintf(&b, "[ -z \"$F\" ] && [ -f %s ] && F=%s\n", shellQuote(candidate), shellQuote(candidate))
	}
	b.WriteString(`[ -n "$F" ] && { printf 'P %s\n' "$F"; ls -1t "$F".sp-bak-* 2>/dev/null | head -n ` + fmt.Sprint(maxBackups) + ` | sed 's/^/B /'; }
echo __END__
`)
	return b.String()
}

func (s *Service) find(ctx context.Context, user hosts.User, hostID string, spec ConfigSpec) (ConfigFile, error) {
	output, err := s.run(ctx, user, hostID, locateScript(spec), 30*time.Second)
	if err != nil {
		return ConfigFile{}, err
	}
	file := ConfigFile{ConfigSpec: spec, Backups: []string{}, Checkable: spec.Validate != ""}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if path, ok := strings.CutPrefix(line, "P "); ok {
			file.Path, file.Exists = path, true
		}
		if path, ok := strings.CutPrefix(line, "B "); ok && backupName.MatchString(path) {
			file.Backups = append(file.Backups, path)
		}
	}
	return file, nil
}

// ListConfigs says which of the known files the host has.
func (s *Service) ListConfigs(ctx context.Context, user hosts.User, hostID string) ([]ConfigFile, error) {
	var script strings.Builder
	for _, spec := range Configs {
		script.WriteString("(\n" + strings.Replace(locateScript(spec), "echo __END__", "true", 1) + ") | sed 's/^/" + spec.ID + " /'\n")
	}
	output, err := s.run(ctx, user, hostID, script.String(), 30*time.Second)
	if err != nil {
		return nil, err
	}
	out := []ConfigFile{}
	for _, spec := range Configs {
		file := ConfigFile{ConfigSpec: spec, Backups: []string{}, Checkable: spec.Validate != ""}
		for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
			rest, ok := strings.CutPrefix(line, spec.ID+" ")
			if !ok {
				continue
			}
			if path, ok := strings.CutPrefix(rest, "P "); ok {
				file.Path, file.Exists = path, true
			}
			if path, ok := strings.CutPrefix(rest, "B "); ok && backupName.MatchString(path) {
				file.Backups = append(file.Backups, path)
			}
		}
		out = append(out, file)
	}
	return out, nil
}

// ReadConfig returns the file with its content, or a backup's content.
func (s *Service) ReadConfig(ctx context.Context, user hosts.User, hostID, id, backup string) (ConfigFile, error) {
	spec, ok := configSpec(id)
	if !ok {
		return ConfigFile{}, invalid("未知的配置文件")
	}
	file, err := s.find(ctx, user, hostID, spec)
	if err != nil {
		return ConfigFile{}, err
	}
	if !file.Exists {
		return file, nil
	}
	path := file.Path
	if backup != "" {
		if !contains(file.Backups, backup) {
			return ConfigFile{}, invalid("备份不存在")
		}
		path = backup
	}
	data, _, err := s.Files.Read(ctx, user, hostID, path)
	if err != nil {
		return ConfigFile{}, err
	}
	file.Content = string(data)
	return file, nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// SaveResult is what happened when a file was saved.
type SaveResult struct {
	Saved   bool   `json:"saved"`
	Checked bool   `json:"checked"`
	Check   string `json:"check"` // the validator's output
	Applied bool   `json:"applied"`
	Apply   string `json:"apply,omitempty"`
	Backup  string `json:"backup"`
}

// SaveConfig backs the file up, writes content, checks it and puts the
// backup back when the check fails. apply reloads or restarts the program.
func (s *Service) SaveConfig(ctx context.Context, user hosts.User, hostID, id, content string, apply bool) (SaveResult, error) {
	spec, ok := configSpec(id)
	if !ok {
		return SaveResult{}, invalid("未知的配置文件")
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return SaveResult{}, invalid("内容含有无效字符")
	}
	file, err := s.find(ctx, user, hostID, spec)
	if err != nil {
		return SaveResult{}, err
	}
	if !file.Exists {
		return SaveResult{}, invalid("这台主机上没有找到这个配置文件")
	}
	F := shellQuote(file.Path)
	output, err := s.run(ctx, user, hostID, `B=`+F+`.sp-bak-$(date +%Y%m%d%H%M%S); cp -p `+F+` "$B" && printf 'BACKUP %s\n' "$B" || echo "__FAILED__ could not back the file up"`, 30*time.Second)
	if err != nil {
		return SaveResult{}, err
	}
	result := SaveResult{}
	for _, line := range strings.Split(output, "\n") {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "BACKUP "); ok {
			result.Backup = path
		}
	}
	if !backupName.MatchString(result.Backup) {
		return SaveResult{}, fmt.Errorf("could not back the file up: %s", clip(output, 200))
	}
	if err := s.Files.Write(ctx, user, hostID, file.Path, []byte(content)); err != nil {
		return SaveResult{}, err
	}
	result.Saved = true
	restore := `cat ` + shellQuote(result.Backup) + ` > ` + F
	prune := `ls -1t ` + F + `.sp-bak-* 2>/dev/null | tail -n +` + fmt.Sprint(maxBackups+1) + ` | xargs -r rm -f`
	script := `F=` + F + "\n"
	if spec.Validate != "" {
		script += `C=$( ( ` + spec.Validate + ` ) 2>&1 ); R=$?
printf '%s\n' "$C" | tail -n 30
case "$C" in *__NOCHECK__*) echo __NOCHECK__ ;; *) if [ $R != 0 ]; then ` + restore + `; echo "__INVALID__"; exit 0; fi ;; esac
`
	}
	script += prune + "\n"
	if apply && spec.Apply != "" {
		script += `echo __APPLY__; O=$(mktemp); ( ` + spec.Apply + ` ) >"$O" 2>&1; R=$?; tail -n 20 "$O"; rm -f "$O"; echo "__APPLIED__ $R"` + "\n"
	}
	output, _, err = s.Run(ctx, user, hostID, script, 3*time.Minute)
	if err != nil {
		return result, err
	}
	check, applied, _ := strings.Cut(output, "__APPLY__")
	if strings.Contains(check, "__INVALID__") {
		result.Saved = false
		result.Check = strings.TrimSpace(strings.Replace(check, "__INVALID__", "", 1))
		return result, fmt.Errorf("%w: 检查没通过，已恢复原文件：%s", ErrInvalid, clip(result.Check, 800))
	}
	result.Checked = spec.Validate != "" && !strings.Contains(check, "__NOCHECK__")
	result.Check = strings.TrimSpace(strings.Replace(check, "__NOCHECK__", "", 1))
	if applied != "" {
		result.Apply = strings.TrimSpace(applied)
		result.Applied = strings.Contains(applied, "__APPLIED__ 0")
		if index := strings.Index(result.Apply, "__APPLIED__"); index >= 0 {
			result.Apply = strings.TrimSpace(result.Apply[:index])
		}
	}
	return result, nil
}
