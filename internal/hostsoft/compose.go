package hostsoft

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Compose projects in place: the compose file (validated with
// "docker compose config" before it is kept), its .env with secret-looking
// values masked, and the state and health of each service.

var (
	composeFile = regexp.MustCompile(`^/[A-Za-z0-9._@+/-]+/(compose|docker-compose)\.ya?ml$`)
	envKey      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
	envLine     = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_.-]*)\s*=(.*)$`)
)

const maskedValue = "••••••"

var plainEnv = regexp.MustCompile(`^[A-Za-z0-9_./:@,+=-]+$`)

func checkComposeFile(file string) (string, error) {
	file = strings.TrimSpace(file)
	if !composeFile.MatchString(file) || strings.Contains(file, "/../") || strings.Contains(file, "/./") {
		return "", invalid("Compose 文件路径无效，需为 compose.yml 或 docker-compose.yml 的完整路径")
	}
	return file, nil
}

// EnvEntry is one variable of a project's .env.
type EnvEntry struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
	// Keep, on save, leaves a masked value as it is on the host.
	Keep bool `json:"keep,omitempty"`
}

// ComposeService is one service of the project as "docker compose ps" sees it.
type ComposeService struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Health  string `json:"health,omitempty"`
	Status  string `json:"status"`
	Ports   string `json:"ports,omitempty"`
}

// ComposeProject is the project as the dialog edits it.
type ComposeProject struct {
	File      string           `json:"file"`
	Content   string           `json:"content"`
	Env       []EnvEntry       `json:"env"`
	EnvExists bool             `json:"envExists"`
	Services  []ComposeService `json:"services"`
	PsError   string           `json:"psError,omitempty"`
}

func parseEnv(content string) []EnvEntry {
	entries := []EnvEntry{}
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r", ""), "\n") {
		match := envLine.FindStringSubmatch(line)
		if match == nil || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		value := strings.TrimSpace(match[2])
		if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
		entry := EnvEntry{Key: match[1], Value: value}
		if secretKey.MatchString(entry.Key) && value != "" {
			entry.Secret, entry.Value = true, maskedValue
		}
		entries = append(entries, entry)
	}
	return entries
}

// quoteEnv writes a value so docker compose reads it back unchanged.
func quoteEnv(value string) string {
	if value == "" || plainEnv.MatchString(value) {
		return value
	}
	if !strings.Contains(value, "'") {
		return "'" + value + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// mergeEnv rewrites old .env content with the given entries: comments and
// order stay, kept secrets keep their host value, removed keys go, new ones
// are appended.
func mergeEnv(old string, entries []EnvEntry) (string, error) {
	oldValues := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(old, "\r", ""), "\n") {
		if match := envLine.FindStringSubmatch(line); match != nil && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			oldValues[match[1]] = match[2]
		}
	}
	wanted := map[string]string{}
	order := []string{}
	for _, entry := range entries {
		entry.Key = strings.TrimSpace(entry.Key)
		if !envKey.MatchString(entry.Key) {
			return "", invalid("变量名无效：%s", entry.Key)
		}
		// Inside double quotes Compose would expand "$"; single quotes
		// cannot hold a single quote.
		if !entry.Keep && strings.Contains(entry.Value, "'") && strings.Contains(entry.Value, "$") {
			return "", invalid("变量 %s 的值同时含有单引号和 $，请在主机上直接编辑 .env", entry.Key)
		}
		if strings.ContainsAny(entry.Value, "\r\n\x00") {
			return "", invalid("变量 %s 的值不能换行", entry.Key)
		}
		if _, seen := wanted[entry.Key]; seen {
			return "", invalid("变量 %s 重复", entry.Key)
		}
		if entry.Keep {
			raw, ok := oldValues[entry.Key]
			if !ok {
				return "", invalid("变量 %s 在主机上已不存在，请重新填写", entry.Key)
			}
			wanted[entry.Key] = strings.TrimSpace(raw)
		} else {
			wanted[entry.Key] = quoteEnv(entry.Value)
		}
		order = append(order, entry.Key)
	}
	lines := []string{}
	written := map[string]bool{}
	for _, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(old, "\r", ""), "\n"), "\n") {
		match := envLine.FindStringSubmatch(line)
		if match == nil || strings.HasPrefix(strings.TrimSpace(line), "#") {
			if old != "" {
				lines = append(lines, line)
			}
			continue
		}
		value, keep := wanted[match[1]]
		if !keep || written[match[1]] {
			continue
		}
		lines = append(lines, match[1]+"="+value)
		written[match[1]] = true
	}
	for _, key := range order {
		if !written[key] {
			lines = append(lines, key+"="+wanted[key])
		}
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// parseComposePs reads "docker compose ps --format json": a JSON array
// (Compose before 2.21) or one object per line.
func parseComposePs(output string) []ComposeService {
	type row struct {
		Service, Name, Image, State, Health, Status, Ports string
		Publishers                                          []struct {
			URL           string
			TargetPort    int
			PublishedPort int
			Protocol      string
		}
	}
	rows := []row{}
	trimmed := strings.TrimSpace(output)
	if strings.HasPrefix(trimmed, "[") {
		_ = json.Unmarshal([]byte(trimmed), &rows)
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			var item row
			if json.Unmarshal([]byte(strings.TrimSpace(line)), &item) == nil && item.Name != "" {
				rows = append(rows, item)
			}
		}
	}
	services := []ComposeService{}
	for _, item := range rows {
		ports := item.Ports
		if ports == "" {
			published := []string{}
			for _, publisher := range item.Publishers {
				if publisher.PublishedPort > 0 {
					published = append(published, publisher.URL+":"+strconv.Itoa(publisher.PublishedPort)+"->"+strconv.Itoa(publisher.TargetPort)+"/"+publisher.Protocol)
				}
			}
			ports = strings.Join(published, ", ")
		}
		services = append(services, ComposeService{Service: item.Service, Name: item.Name, Image: item.Image, State: item.State, Health: item.Health, Status: item.Status, Ports: ports})
	}
	return services
}

const composeCmd = `if docker compose version >/dev/null 2>&1; then DC="docker compose"; elif command -v docker-compose >/dev/null 2>&1; then DC=docker-compose; else echo "__UNSUPPORTED__ 这台主机没有 Docker Compose"; exit 0; fi
`

// GetCompose reads a project's compose file, .env and service states.
func (s *Service) GetCompose(ctx context.Context, user hosts.User, hostID, file string) (ComposeProject, error) {
	file, err := checkComposeFile(file)
	if err != nil {
		return ComposeProject{}, err
	}
	data, exists, err := s.Files.Read(ctx, user, hostID, file)
	if err != nil {
		return ComposeProject{}, err
	}
	if !exists {
		return ComposeProject{}, invalid("找不到 Compose 文件 %s", file)
	}
	project := ComposeProject{File: file, Content: string(data), Env: []EnvEntry{}, Services: []ComposeService{}}
	if env, envExists, envErr := s.Files.Read(ctx, user, hostID, path.Join(path.Dir(file), ".env")); envErr == nil && envExists {
		project.EnvExists, project.Env = true, parseEnv(string(env))
	}
	output, psErr := s.run(ctx, user, hostID, composeCmd+`cd `+shellQuote(path.Dir(file))+` && $DC -f `+shellQuote(file)+` ps -a --format json 2>&1`, 40*time.Second)
	if psErr != nil {
		project.PsError = clip(psErr.Error(), 300)
	} else {
		project.Services = parseComposePs(output)
	}
	return project, nil
}

// SaveCompose writes the compose file; when docker compose rejects it the
// previous content goes back. With up the project is brought up again.
func (s *Service) SaveCompose(ctx context.Context, user hosts.User, hostID, file, content string, up bool) (string, error) {
	file, err := checkComposeFile(file)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(content) == "" || len(content) > 512<<10 {
		return "", invalid("Compose 内容为空或超过 512 KiB")
	}
	old, exists, err := s.Files.Read(ctx, user, hostID, file)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", invalid("找不到 Compose 文件 %s", file)
	}
	if err := s.Files.Write(ctx, user, hostID, file, []byte(content)); err != nil {
		return "", err
	}
	return s.checkAndUp(ctx, user, hostID, file, up, func() { _ = s.Files.Write(context.WithoutCancel(ctx), user, hostID, file, old) })
}

// SaveEnv rewrites the project's .env, keeping a backup next to it.
func (s *Service) SaveEnv(ctx context.Context, user hosts.User, hostID, file string, entries []EnvEntry, up bool) (string, error) {
	file, err := checkComposeFile(file)
	if err != nil {
		return "", err
	}
	if len(entries) > 500 {
		return "", invalid("变量太多（最多 500 个）")
	}
	envPath := path.Join(path.Dir(file), ".env")
	old, exists, err := s.Files.Read(ctx, user, hostID, envPath)
	if err != nil {
		return "", err
	}
	content, err := mergeEnv(string(old), entries)
	if err != nil {
		return "", err
	}
	if exists {
		// Ten backups, readable by root only: they hold the secrets too.
		if _, err := s.run(ctx, user, hostID, `F=`+shellQuote(envPath)+`; B="$F.sp-bak-$(date +%Y%m%d%H%M%S)"; cp -p "$F" "$B" && chmod 600 "$B" || echo "__FAILED__ could not back .env up"
ls -1t "$F".sp-bak-* 2>/dev/null | tail -n +11 | xargs -r rm -f`, 30*time.Second); err != nil {
			return "", err
		}
	}
	if err := s.Files.Write(ctx, user, hostID, envPath, []byte(content)); err != nil {
		return "", err
	}
	if !exists {
		_, _ = s.run(ctx, user, hostID, `chmod 600 `+shellQuote(envPath), 20*time.Second)
	}
	return s.checkAndUp(ctx, user, hostID, file, up, func() {
		restore := context.WithoutCancel(ctx)
		if exists {
			_ = s.Files.Write(restore, user, hostID, envPath, old)
		} else {
			_, _ = s.run(restore, user, hostID, `rm -f `+shellQuote(envPath), 20*time.Second)
		}
	})
}

// checkAndUp validates the project, calls undo when it is rejected, and
// with up runs "up -d" and returns its output.
func (s *Service) checkAndUp(ctx context.Context, user hosts.User, hostID, file string, up bool, undo func()) (string, error) {
	dir := shellQuote(path.Dir(file))
	output, err := s.run(ctx, user, hostID, composeCmd+`cd `+dir+` && $DC -f `+shellQuote(file)+` config -q 2>&1 || echo "__FAILED__ docker compose 校验未通过，已恢复原内容"`, 60*time.Second)
	if err != nil {
		undo()
		if detail := strings.TrimSpace(strings.Split(output, "__FAILED__")[0]); detail != "" {
			return detail, invalid("docker compose 校验未通过，已恢复原内容：%s", clip(detail, 400))
		}
		return output, err
	}
	if !up {
		return "", nil
	}
	output, err = s.run(ctx, user, hostID, composeCmd+`cd `+dir+` && $DC -f `+shellQuote(file)+` up -d --remove-orphans 2>&1 || echo "__FAILED__ docker compose up 失败"`, 10*time.Minute)
	if err != nil {
		if detail := strings.TrimSpace(strings.Split(output, "__FAILED__")[0]); detail != "" {
			return output, invalid("已保存，但 docker compose up 失败：%s", clip(detail, 600))
		}
	}
	return output, err
}
