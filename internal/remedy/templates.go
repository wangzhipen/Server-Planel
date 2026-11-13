package remedy

import (
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
)

// Built-in runbooks for the problems every Linux host runs into. They match
// alerts like the administrator's own runbooks do and can run without being
// copied first; their ids start with "builtin:". Each belongs to an action
// category, which the autonomy settings can let the panel run by itself.
//
// Every command is POSIX sh, works on Debian/Ubuntu and RHEL-likes, and does
// nothing where the tool it needs is missing.

// Template is a built-in runbook with what it is for.
type Template struct {
	ai.Runbook
	// Category is the autonomy setting that governs running it unasked.
	Category string
	// Triggers are words of an alert this runbook is the answer to; an
	// alert with one of them (and from one of Sources) is a strong match.
	Triggers []string
	Sources  []string
	// Risk is the runbook's level; only L2 runs by itself.
	Risk string
}

const builtinPrefix = "builtin:"

// Action categories (autonomy settings).
const (
	CategoryDisk     = "disk_cleanup"
	CategoryServices = "restart_failed_services"
	CategoryClock    = "clock_sync"
	CategoryNginx    = "nginx_reload"
	CategoryDocker   = "docker_unhealthy"
	CategoryMemory   = "memory_relief"
)

// Categories lists the categories in the order the settings show them.
var Categories = []string{CategoryDisk, CategoryServices, CategoryClock, CategoryNginx, CategoryDocker, CategoryMemory}

var templates = []Template{
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "disk-cleanup", Name: "磁盘空间清理 / Free disk space", Description: "清理系统日志、软件包缓存、Docker 构建缓存和悬空镜像；不删除任何业务数据和在用的镜像。", Steps: "1. 记录清理前用量 2. journal 保留 200MB 3. 清软件包缓存 4. 清 Docker 构建缓存和悬空镜像 5. 确认用量下降",
			Actions: []runbook.Step{
				{Title: "记录清理前的磁盘用量", Command: "df -h / /var 2>/dev/null; du -sh /var/log /var/cache 2>/dev/null; true"},
				{Title: "系统日志只保留最近 200MB", Command: "command -v journalctl >/dev/null 2>&1 && journalctl --vacuum-size=200M; true", Check: "df -h /"},
				{Title: "清理软件包缓存", Command: "if command -v apt-get >/dev/null 2>&1; then apt-get clean; elif command -v dnf >/dev/null 2>&1; then dnf clean packages; elif command -v yum >/dev/null 2>&1; then yum clean packages; fi; true"},
				{Title: "清理 Docker 构建缓存和悬空镜像", Command: "command -v docker >/dev/null 2>&1 && { docker builder prune -f; docker image prune -f; }; true"},
				{Title: "确认清理后的用量", Command: "df -h / /var 2>/dev/null; true"},
			}},
		Category: CategoryDisk, Triggers: []string{"磁盘", "disk", "写满", "full"}, Risk: "L2", Sources: []string{"monitor", "insight"},
	},
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "restart-failed-services", Name: "重启失败的服务 / Restart failed services", Description: "重启 systemd 里处于失败状态的服务（ipmi、kdump、mcelog 这类无害的除外），然后确认它们重新运行。", Steps: "1. 列出失败的服务 2. 逐个重启 3. 确认没有失败的服务",
			Actions: []runbook.Step{
				{Title: "列出失败的服务", Command: "systemctl --failed --no-legend --plain 2>/dev/null; true"},
				{Title: "重启失败的服务", Command: "for unit in $(systemctl --failed --no-legend --plain 2>/dev/null | awk '{print $1}' | grep -vE '^(ipmievd|kdump|mcelog)\\.service$'); do echo \"restart $unit\"; systemctl reset-failed \"$unit\"; systemctl restart \"$unit\" || echo \"failed: $unit\"; done; true", Check: "sleep 5; systemctl --failed --no-legend --plain 2>/dev/null | grep -vE '^(ipmievd|kdump|mcelog)\\.service' | grep -q . && { systemctl --failed --no-legend --plain; exit 1; }; true"},
			}},
		Category: CategoryServices, Triggers: []string{"失败的服务", "failed service", "服务失败"}, Risk: "L2", Sources: []string{"monitor"},
	},
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "clock-sync", Name: "校准系统时间 / Sync the clock", Description: "立即按时间服务器校准时间，并确认时间同步服务开启。", Steps: "1. 立即校准 2. 开启自动同步 3. 查看同步状态",
			Actions: []runbook.Step{
				{Title: "立即校准时间", Command: "if command -v chronyc >/dev/null 2>&1; then chronyc -a makestep; elif command -v timedatectl >/dev/null 2>&1; then timedatectl set-ntp false; timedatectl set-ntp true; fi; true"},
				{Title: "开启自动时间同步", Command: "command -v timedatectl >/dev/null 2>&1 && timedatectl set-ntp true; true", Check: "date -u; command -v chronyc >/dev/null 2>&1 && chronyc tracking | head -5; true"},
			}},
		Category: CategoryClock, Triggers: []string{"系统时间", "clock"}, Risk: "L2", Sources: []string{"clock"},
	},
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "nginx-reload", Name: "检查并重载 Nginx / Check and reload Nginx", Description: "先检查配置，配置正确才重载；Nginx 没在运行时启动它。", Steps: "1. nginx -t 2. 重载或启动 3. 确认运行",
			Actions: []runbook.Step{
				{Title: "检查 Nginx 配置", Command: "nginx -t"},
				{Title: "重载（未运行则启动）Nginx", Command: "systemctl is-active --quiet nginx && systemctl reload nginx || systemctl start nginx", Check: "systemctl is-active nginx"},
			}},
		Category: CategoryNginx, Triggers: []string{"nginx", "502", "504", "网站", "拨测", "probe"}, Risk: "L2", Sources: []string{"probe", "monitor"},
	},
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "docker-unhealthy", Name: "重启不健康的容器 / Restart unhealthy containers", Description: "重启健康检查失败的容器和意外退出的容器（带重启策略的）。", Steps: "1. 列出不健康的容器 2. 重启 3. 确认",
			Actions: []runbook.Step{
				{Title: "列出不健康和异常退出的容器", Command: "docker ps -a --filter health=unhealthy --format '{{.Names}} {{.Status}}'; docker ps -a --filter status=exited --format '{{.Names}} {{.Status}}' | grep -v 'Exited (0)'; true"},
				{Title: "重启不健康的容器", Command: "ids=$(docker ps -q --filter health=unhealthy); [ -z \"$ids\" ] || docker restart $ids", Check: "sleep 10; [ -z \"$(docker ps -q --filter health=unhealthy)\" ]"},
			}},
		Category: CategoryDocker, Triggers: []string{"容器", "container", "docker", "unhealthy"}, Risk: "L2", Sources: []string{"monitor", "k8s"},
	},
	{
		Runbook: ai.Runbook{ID: builtinPrefix + "memory-relief", Name: "缓解内存压力 / Relieve memory pressure", Description: "列出最占内存的进程，释放系统页缓存（不结束任何进程）。", Steps: "1. 查看内存和占用最多的进程 2. 释放页缓存 3. 再看内存",
			Actions: []runbook.Step{
				{Title: "查看内存和占用最多的进程", Command: "free -m; ps -eo pid,user,rss,comm --sort=-rss | head -15"},
				{Title: "释放页缓存", Command: "sync; echo 1 > /proc/sys/vm/drop_caches", Check: "free -m"},
			}},
		Category: CategoryMemory, Triggers: []string{"内存", "memory"}, Risk: "L2", Sources: []string{"monitor"},
	},
}

// Templates lists the built-in runbooks.
func Templates() []Template { return templates }

func template(id string) (Template, bool) {
	for _, item := range templates {
		if item.ID == id {
			return item, true
		}
	}
	return Template{}, false
}

// strongMatch is the built-in runbook that answers this alert, if one does:
// a trigger word in its title and a source it is for.
func strongMatch(source, title string) (Template, bool) {
	text := strings.ToLower(title)
	for _, item := range templates {
		if len(item.Sources) > 0 && !contains(item.Sources, source) {
			continue
		}
		for _, trigger := range item.Triggers {
			if strings.Contains(text, strings.ToLower(trigger)) {
				return item, true
			}
		}
	}
	return Template{}, false
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}
