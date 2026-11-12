// Package hostapps runs a project or any long-running command as a systemd
// service the panel manages: a Java jar, a Node, Python or Go project, or a
// command line. Each one is /etc/systemd/system/sp-app-<name>.service with
// its environment in a mode 0600 file, restarted when it stops, started at
// boot and logged to the journal.
//
// The unit is written from validated fields; the start command goes through
// /bin/sh -c inside the unit with systemd's own escaping of "$", "%", "\" and
// quotes, so what is typed reaches the shell exactly as typed. It is an
// administrator's tool: the command itself is theirs to choose.
package hostapps

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

var (
	ErrInvalid     = errors.New("invalid request")
	ErrUnsupported = errors.New("not supported on this host")
	ErrFailed      = errors.New("host refused the change")
	ErrNotFound    = errors.New("no such app")
)

// Runner runs a POSIX shell script as root on the host for user.
type Runner func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error)

type Service struct {
	Run Runner
}

const (
	unitPrefix = "sp-app-"
	timeout    = 90 * time.Second
)

// Where units and environments go; variables so a test can run the scripts.
var (
	unitDir      = "/etc/systemd/system"
	envDir       = "/etc/server-panel/apps"
	systemdCheck = "[ -d /run/systemd/system ] || { echo; echo '__UNSUPPORTED__ 这台主机没有使用 systemd，无法托管为服务'; exit 0; }\n"
)

// Kinds of app; command is any command line (the 「设为守护服务」 wizard).
var kinds = map[string]bool{"java": true, "node": true, "python": true, "go": true, "command": true}

// Spec is what the wizard sends.
type Spec struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Dir is the working directory; it must exist.
	Dir string `json:"dir"`
	// Entry is the jar, script or binary, relative to Dir or absolute.
	// Not used by the command kind.
	Entry string `json:"entry"`
	// Args follow the entry; for java, Options (JVM options) come before -jar.
	Args    string `json:"args"`
	Options string `json:"options"`
	// Command is the whole command line of the command kind.
	Command string `json:"command"`
	// User runs it; empty is the owner of Dir.
	User string `json:"user"`
	// Env is KEY=VALUE per line.
	Env  string `json:"env"`
	Port int    `json:"port"`
	// Description is free text shown in the list.
	Description string `json:"description"`
}

// App is one managed app as the host reports it.
type App struct {
	Name        string `json:"name"`
	Unit        string `json:"unit"`
	Kind        string `json:"kind"`
	Dir         string `json:"dir"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user"`
	Description string `json:"description,omitempty"`
	Command     string `json:"command"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Enabled     bool   `json:"enabled"`
	PID         int    `json:"pid,omitempty"`
	Since       string `json:"since,omitempty"`
	Restarts    int    `json:"restarts"`
	// Listening: the port has a listener (only when Port is set).
	Listening bool `json:"listening"`
	// Spec is what the app was created with, for editing.
	Spec Spec `json:"spec"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

var quote = shellquote.Quote

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	userPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	envKey      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	pathPattern = regexp.MustCompile(`^/[A-Za-z0-9._@+/-]*$`)
	entryChars  = regexp.MustCompile(`^[A-Za-z0-9._@+/-]+$`)
)

func cleanLine(value string) bool { return !strings.ContainsAny(value, "\x00\n\r") }

// Validate checks a spec and fills its defaults.
func (spec *Spec) Validate() error {
	spec.Name, spec.Kind, spec.Dir = strings.TrimSpace(spec.Name), strings.TrimSpace(spec.Kind), strings.TrimSpace(spec.Dir)
	spec.Entry, spec.User = strings.TrimSpace(spec.Entry), strings.TrimSpace(spec.User)
	spec.Args, spec.Options, spec.Command = strings.TrimSpace(spec.Args), strings.TrimSpace(spec.Options), strings.TrimSpace(spec.Command)
	spec.Description = strings.TrimSpace(spec.Description)
	if !namePattern.MatchString(spec.Name) {
		return invalid("名称只能用小写字母、数字和 -，最长 40 个字符")
	}
	if !kinds[spec.Kind] {
		return invalid("不支持的类型 %s", spec.Kind)
	}
	if !pathPattern.MatchString(spec.Dir) || strings.Contains(spec.Dir, "..") || spec.Dir == "/" {
		return invalid("工作目录要写绝对路径，例如 /opt/myapp")
	}
	if spec.Kind == "command" {
		if spec.Command == "" || len(spec.Command) > 2000 || !cleanLine(spec.Command) {
			return invalid("请填写要运行的命令（一行，最长 2000 个字符）")
		}
	} else if spec.Entry == "" || !entryChars.MatchString(spec.Entry) || strings.Contains(spec.Entry, "..") {
		return invalid("请填写启动文件（jar、脚本或程序），只能用字母、数字和 . _ - / @ +")
	}
	if len(spec.Args) > 1000 || len(spec.Options) > 1000 || !cleanLine(spec.Args) || !cleanLine(spec.Options) {
		return invalid("参数要写在一行，最长 1000 个字符")
	}
	if spec.User != "" && !userPattern.MatchString(spec.User) {
		return invalid("运行用户名无效")
	}
	if spec.Port < 0 || spec.Port > 65535 {
		return invalid("端口要在 1 到 65535 之间")
	}
	if len(spec.Description) > 200 || !cleanLine(spec.Description) {
		return invalid("说明最长 200 个字符，写在一行")
	}
	if _, err := parseEnv(spec.Env); err != nil {
		return err
	}
	return nil
}

func parseEnv(text string) ([][2]string, error) {
	pairs := [][2]string{}
	for index, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !envKey.MatchString(strings.TrimSpace(key)) {
			return nil, invalid("环境变量第 %d 行要写成 KEY=VALUE", index+1)
		}
		pairs = append(pairs, [2]string{strings.TrimSpace(key), value})
		if len(pairs) > 100 {
			return nil, invalid("环境变量最多 100 个")
		}
	}
	return pairs, nil
}

// envFile is the EnvironmentFile: values double-quoted with systemd's
// escapes, so spaces, quotes and "$" survive.
func envFile(pairs [][2]string) string {
	var b strings.Builder
	b.WriteString("# Server Panel app environment\n")
	for _, pair := range pairs {
		b.WriteString(pair[0] + `="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(pair[1]) + "\"\n")
	}
	return b.String()
}

// systemdQuote quotes one ExecStart argument: systemd expands "$" and "%"
// and reads C-style escapes inside double quotes.
func systemdQuote(value string) string {
	value = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$", "%", "%%").Replace(value)
	return `"` + value + `"`
}

// commandLine is the shell command the unit runs. Program paths ($JAVA…)
// are resolved on the host first and filled in by the script.
func (spec Spec) commandLine(program string) string {
	entry := spec.Entry
	if entry != "" && !strings.HasPrefix(entry, "/") {
		entry = spec.Dir + "/" + entry
	}
	join := func(parts ...string) string {
		out := []string{}
		for _, part := range parts {
			if strings.TrimSpace(part) != "" {
				out = append(out, part)
			}
		}
		return strings.Join(out, " ")
	}
	switch spec.Kind {
	case "java":
		return join(quote(program), spec.Options, "-jar", quote(entry), spec.Args)
	case "node", "python":
		return join(quote(program), quote(entry), spec.Args)
	case "go":
		return join(quote(entry), spec.Args)
	}
	return spec.Command
}

// meta is the first line of every unit: what the list reads back.
func (spec Spec) meta() string {
	raw := strings.Join([]string{spec.Kind, spec.Dir, spec.Entry, strconv.Itoa(spec.Port), spec.User,
		base64.RawURLEncoding.EncodeToString([]byte(spec.Args)), base64.RawURLEncoding.EncodeToString([]byte(spec.Options)),
		base64.RawURLEncoding.EncodeToString([]byte(spec.Command)), base64.RawURLEncoding.EncodeToString([]byte(spec.Description))}, "|")
	return "# server-panel-app " + raw
}

func parseMeta(line string) (Spec, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(line), "# server-panel-app ")
	if !ok {
		return Spec{}, false
	}
	fields := strings.Split(raw, "|")
	if len(fields) != 9 {
		return Spec{}, false
	}
	decode := func(value string) string {
		data, _ := base64.RawURLEncoding.DecodeString(value)
		return string(data)
	}
	port, _ := strconv.Atoi(fields[3])
	return Spec{Kind: fields[0], Dir: fields[1], Entry: fields[2], Port: port, User: fields[4], Args: decode(fields[5]), Options: decode(fields[6]), Command: decode(fields[7]), Description: decode(fields[8])}, true
}

// unit is the unit file; @PROGRAM@ and @USER@ are filled in on the host.
func (spec Spec) unit() string {
	description := spec.Name + " (Server Panel app)"
	return spec.meta() + "\n" +
		"[Unit]\nDescription=" + description + "\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Service]\nType=simple\nUser=@USER@\nWorkingDirectory=" + spec.Dir + "\n" +
		"EnvironmentFile=-" + envDir + "/" + spec.Name + ".env\n" +
		"ExecStart=/bin/sh -c " + systemdQuote("exec "+spec.commandLine("@PROG@")) + "\n" +
		"Restart=always\nRestartSec=5\nStartLimitIntervalSec=0\nKillMode=mixed\nTimeoutStopSec=30\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
}

func marker(output, name string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			return strings.TrimRight(strings.TrimSpace(line[len(name):]), "\r"), true
		}
	}
	return "", false
}

func markers(output, name string) []string {
	values := []string{}
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			values = append(values, strings.TrimRight(line[len(name):], "\r"))
		}
	}
	return values
}

func (s *Service) run(ctx context.Context, user hosts.User, hostID, script string) (string, error) {
	output, code, err := s.Run(ctx, user, hostID, script, timeout)
	if err != nil {
		return "", err
	}
	if reason, ok := marker(output, "__UNSUPPORTED__"); ok {
		return "", fmt.Errorf("%w: %s", ErrUnsupported, reason)
	}
	if reason, ok := marker(output, "__NOTFOUND__"); ok {
		return "", fmt.Errorf("%w: %s", ErrNotFound, reason)
	}
	if reason, ok := marker(output, "__FAILED__"); ok {
		return "", fmt.Errorf("%w: %s", ErrFailed, reason)
	}
	if _, ok := marker(output, "__OK__"); !ok {
		return "", fmt.Errorf("%w: 主机没有返回完整结果（退出码 %d）", ErrFailed, code)
	}
	return output, nil
}

// List reads every managed app with its state.
func (s *Service) List(ctx context.Context, user hosts.User, hostID string) ([]App, error) {
	script := systemdCheck + `listen=$(ss -ltnH 2>/dev/null | awk '{print $4}' | sed 's/.*://' | sort -u | tr '\n' ' ')
printf '\n__LISTEN__ %s\n' "$listen"
for f in ` + unitDir + `/` + unitPrefix + `*.service; do
  [ -f "$f" ] || continue
  u=$(basename "$f")
  printf '\n__APP__ %s %s\n' "$u" "$(head -n 1 "$f")"
  printf '__EXEC__ %s %s\n' "$u" "$(sed -n 's/^ExecStart=\/bin\/sh -c //p' "$f" | head -n 1)"
  printf '__STATE__ %s|%s\n' "$u" "$(systemctl show "$u" -p ActiveState -p SubState -p UnitFileState -p MainPID -p NRestarts -p ActiveEnterTimestamp -p User --value 2>/dev/null | tr '\n' '|')"
done
echo; echo __OK__
`
	output, err := s.run(ctx, user, hostID, script)
	if err != nil {
		return nil, err
	}
	return parseList(output), nil
}

func parseList(output string) []App {
	listening := map[int]bool{}
	if listen, ok := marker(output, "__LISTEN__"); ok {
		for _, field := range strings.Fields(listen) {
			if port, err := strconv.Atoi(field); err == nil {
				listening[port] = true
			}
		}
	}
	apps := map[string]*App{}
	commands := map[string]string{}
	for _, line := range markers(output, "__EXEC__ ") {
		unit, command, _ := strings.Cut(line, " ")
		commands[unit] = command
	}
	// The unit name has no spaces; the metadata (with its "|") follows it.
	for _, line := range markers(output, "__APP__ ") {
		unit, meta, _ := strings.Cut(line, " ")
		spec, ok := parseMeta(meta)
		if !ok {
			continue
		}
		spec.Name = strings.TrimSuffix(strings.TrimPrefix(unit, unitPrefix), ".service")
		app := &App{Name: spec.Name, Unit: unit, Kind: spec.Kind, Dir: spec.Dir, Port: spec.Port, User: spec.User, Description: spec.Description, Command: unescapeCommand(commands[unit]), Spec: spec}
		app.Listening = spec.Port > 0 && listening[spec.Port]
		apps[unit] = app
	}
	for _, line := range markers(output, "__STATE__ ") {
		unit, rest, _ := strings.Cut(line, "|")
		app := apps[unit]
		if app == nil {
			continue
		}
		// ActiveState, SubState, UnitFileState, MainPID, NRestarts,
		// ActiveEnterTimestamp, User (systemctl prints them in this order).
		fields := strings.Split(rest, "|")
		for len(fields) < 7 {
			fields = append(fields, "")
		}
		app.Active, app.Sub, app.Enabled = fields[0], fields[1], fields[2] == "enabled"
		app.PID, _ = strconv.Atoi(fields[3])
		app.Restarts, _ = strconv.Atoi(fields[4])
		app.Since = fields[5]
		if fields[6] != "" {
			app.User = fields[6]
		}
	}
	list := make([]App, 0, len(apps))
	for _, app := range apps {
		list = append(list, *app)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// unescapeCommand shows the ExecStart argument as the shell sees it.
func unescapeCommand(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2 {
		value = value[1 : len(value)-1]
	}
	value = strings.NewReplacer(`\\`, `\`, `\"`, `"`, "$$", "$", "%%", "%").Replace(value)
	return strings.TrimPrefix(value, "exec ")
}

// Save creates or replaces an app, starts it and reports how it came up.
// create refuses a name already in use.
func (s *Service) Save(ctx context.Context, user hosts.User, hostID string, spec Spec, create bool) (App, string, error) {
	if err := spec.Validate(); err != nil {
		return App{}, "", err
	}
	pairs, _ := parseEnv(spec.Env)
	unitName := unitPrefix + spec.Name + ".service"
	program := map[string]string{"java": "java", "node": "node", "python": "python3"}[spec.Kind]
	var b strings.Builder
	b.WriteString(systemdCheck)
	b.WriteString("umask 077\nprog=\nu=" + quote(unitName) + "\nf=" + unitDir + "/$u\ndir=" + quote(spec.Dir) + "\n")
	if create {
		b.WriteString("[ -e \"$f\" ] && { echo; echo '__FAILED__ 已经有同名的应用，请换一个名称'; exit 0; }\n")
	} else {
		b.WriteString("[ -e \"$f\" ] || { echo; echo '__NOTFOUND__ 应用不存在'; exit 0; }\n")
	}
	b.WriteString("[ -d \"$dir\" ] || { printf '\\n__FAILED__ 工作目录 %s 不存在\\n' \"$dir\"; exit 0; }\n")
	// Run as the directory's owner unless a user was named.
	if spec.User == "" {
		b.WriteString("user=$(stat -c %U \"$dir\")\n")
	} else {
		b.WriteString("user=" + quote(spec.User) + "\n")
	}
	b.WriteString("id \"$user\" >/dev/null 2>&1 || { printf '\\n__FAILED__ 用户 %s 不存在\\n' \"$user\"; exit 0; }\n")
	entry := spec.Entry
	if entry != "" && !strings.HasPrefix(entry, "/") {
		entry = spec.Dir + "/" + entry
	}
	switch spec.Kind {
	case "java", "node", "python":
		if spec.Kind == "python" {
			// A virtual environment next to the project wins.
			b.WriteString("prog=\nfor x in \"$dir/venv/bin/python\" \"$dir/.venv/bin/python\"; do [ -x \"$x\" ] && { prog=$x; break; }; done\n[ -n \"$prog\" ] || prog=$(command -v python3 || command -v python)\n")
		} else {
			b.WriteString("prog=$(command -v " + program + ")\n")
		}
		b.WriteString("[ -n \"$prog\" ] || { echo; echo '__FAILED__ 主机上没有找到 " + program + "，请先在「应用与软件」里安装运行环境'; exit 0; }\n")
		b.WriteString("[ -f " + quote(entry) + " ] || { echo; echo '__FAILED__ 找不到启动文件 " + strings.ReplaceAll(entry, "'", "") + "'; exit 0; }\n")
	case "go":
		b.WriteString("[ -f " + quote(entry) + " ] || { echo; echo '__FAILED__ 找不到程序 " + strings.ReplaceAll(entry, "'", "") + "'; exit 0; }\n")
		b.WriteString("[ -x " + quote(entry) + " ] || chmod +x " + quote(entry) + "\n")
	}
	// The unit comes with its command already systemd-quoted; the host only
	// fills in the program it found and the user, both plain words.
	b.WriteString("case \"$prog$user\" in *[!A-Za-z0-9._/+@-]*) printf '\\n__FAILED__ 运行环境路径或用户名含有特殊字符：%s %s\\n' \"$prog\" \"$user\"; exit 0;; esac\n")
	b.WriteString("t=$(mktemp)\nprintf %s '" + base64.StdEncoding.EncodeToString([]byte(spec.unit())) + "' | base64 -d > \"$t\"\n")
	b.WriteString("SP_USER=\"$user\" SP_PROG=\"$prog\" awk '{gsub(/@USER@/, ENVIRON[\"SP_USER\"]); gsub(/@PROG@/, ENVIRON[\"SP_PROG\"]); print}' \"$t\" > \"$t.unit\" && rm -f \"$t\"\n")
	b.WriteString("mkdir -p " + envDir + " && chmod 700 " + envDir + "\n")
	b.WriteString("printf %s '" + base64.StdEncoding.EncodeToString([]byte(envFile(pairs))) + "' | base64 -d > " + envDir + "/" + spec.Name + ".env\nchmod 600 " + envDir + "/" + spec.Name + ".env\n")
	b.WriteString("install -m 644 \"$t.unit\" \"$f\" && rm -f \"$t.unit\"\n")
	b.WriteString("systemctl daemon-reload\n")
	b.WriteString("if [ \"$(systemctl show \"$u\" -p LoadState --value)\" != loaded ]; then printf '\\n__FAILED__ systemd 无法读取服务文件：%s\\n' \"$(systemctl status \"$u\" 2>&1 | head -n 3 | tr '\\n' ' ' | cut -c1-300)\"; rm -f \"$f\"; systemctl daemon-reload; exit 0; fi\n")
	b.WriteString("systemctl enable \"$u\" >/dev/null 2>&1\nsystemctl restart \"$u\"\nsleep 3\n")
	b.WriteString("printf '\\n__ACTIVE__ %s\\n' \"$(systemctl is-active \"$u\")\"\n")
	b.WriteString("journalctl -u \"$u\" -n 15 --no-pager -o cat 2>/dev/null | tail -n 15 | sed 's/^/__LOG__ /'\n")
	b.WriteString("echo; echo __OK__\n")
	output, err := s.run(ctx, user, hostID, b.String())
	if err != nil {
		return App{}, "", err
	}
	active, _ := marker(output, "__ACTIVE__")
	log := strings.Join(markers(output, "__LOG__ "), "\n")
	apps, listErr := s.List(ctx, user, hostID)
	if listErr == nil {
		for _, app := range apps {
			if app.Name == spec.Name {
				return app, log, nil
			}
		}
	}
	return App{Name: spec.Name, Unit: unitName, Kind: spec.Kind, Dir: spec.Dir, Port: spec.Port, Active: active, Spec: spec}, log, nil
}

func (s *Service) unitOf(name string) (string, error) {
	if !namePattern.MatchString(name) {
		return "", invalid("应用名称无效")
	}
	return unitPrefix + name + ".service", nil
}

// Control starts, stops, restarts, enables or disables an app.
func (s *Service) Control(ctx context.Context, user hosts.User, hostID, name, action string) error {
	unit, err := s.unitOf(name)
	if err != nil {
		return err
	}
	verbs := map[string]string{"start": "start", "stop": "stop", "restart": "restart", "enable": "enable", "disable": "disable"}
	verb, ok := verbs[action]
	if !ok {
		return invalid("不支持的操作 %s", action)
	}
	script := systemdCheck + "u=" + quote(unit) + "\n[ -f " + unitDir + "/\"$u\" ] || { echo; echo '__NOTFOUND__ 应用不存在'; exit 0; }\n" +
		"systemctl " + verb + " \"$u\" 2>/tmp/sp-app-err.$$ || { printf '\\n__FAILED__ %s\\n' \"$(head -n 2 /tmp/sp-app-err.$$ | tr '\\n' ' ' | cut -c1-300)\"; rm -f /tmp/sp-app-err.$$; exit 0; }\nrm -f /tmp/sp-app-err.$$\necho; echo __OK__\n"
	_, err = s.run(ctx, user, hostID, script)
	return err
}

// Logs is the app's latest journal lines.
func (s *Service) Logs(ctx context.Context, user hosts.User, hostID, name string, lines int) (string, error) {
	unit, err := s.unitOf(name)
	if err != nil {
		return "", err
	}
	if lines <= 0 || lines > 1000 {
		lines = 200
	}
	script := systemdCheck + "u=" + quote(unit) + "\n[ -f " + unitDir + "/\"$u\" ] || { echo; echo '__NOTFOUND__ 应用不存在'; exit 0; }\n" +
		"journalctl -u \"$u\" -n " + strconv.Itoa(lines) + " --no-pager -o short-iso 2>/dev/null | sed 's/^/__LOG__ /'\necho; echo __OK__\n"
	output, err := s.run(ctx, user, hostID, script)
	if err != nil {
		return "", err
	}
	return strings.Join(markers(output, "__LOG__ "), "\n"), nil
}

// Delete stops an app and removes its unit and environment; the project's
// own files stay.
func (s *Service) Delete(ctx context.Context, user hosts.User, hostID, name string) error {
	unit, err := s.unitOf(name)
	if err != nil {
		return err
	}
	script := systemdCheck + "u=" + quote(unit) + "\n[ -f " + unitDir + "/\"$u\" ] || { echo; echo '__NOTFOUND__ 应用不存在'; exit 0; }\n" +
		"systemctl disable --now \"$u\" >/dev/null 2>&1\nrm -f " + unitDir + "/\"$u\" " + envDir + "/" + quote(name+".env") + "\nsystemctl daemon-reload\nsystemctl reset-failed \"$u\" 2>/dev/null\necho; echo __OK__\n"
	_, err = s.run(ctx, user, hostID, script)
	return err
}

// Env reads an app's environment for editing (an administrator's own
// values; the file is root's only).
func (s *Service) Env(ctx context.Context, user hosts.User, hostID, name string) (string, error) {
	if _, err := s.unitOf(name); err != nil {
		return "", err
	}
	script := "f=" + envDir + "/" + quote(name+".env") + "\n[ -f \"$f\" ] && grep -v '^#' \"$f\" | sed 's/^/__ENV__ /'\necho; echo __OK__\n"
	output, err := s.run(ctx, user, hostID, script)
	if err != nil {
		return "", err
	}
	lines := []string{}
	for _, line := range markers(output, "__ENV__ ") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2 {
			value = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(value[1 : len(value)-1])
		}
		lines = append(lines, key+"="+value)
	}
	return strings.Join(lines, "\n"), nil
}
