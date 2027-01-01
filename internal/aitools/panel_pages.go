package aitools

import "strings"

// A visible page often spans several contracts. Resolve its operations
// within the already authorized catalogue. Never add routes after filtering.
var pageOperationPrefixes = map[string][]string{
	"network":   {"portmap", "probe", "network", "wireguard"},
	"processes": {"processes", "hosts.operations"}, "services": {"services", "hosts.service", "hosts.services"},
	"ports": {"network", "portmap", "hosts.operations"}, "monitor": {"monitoring", "hosts.monitor", "aiops"},
	"penetration": {"portmap"}, "diagnostic": {"hosts.agent.diagnose", "network.diagnose", "settings.panel.selfcheck"},
	"alerts": {"alerts", "monitoring.alerts"}, "inbox": {"alerts", "notifications", "tasks"},
	"总览": {"dashboard", "trials"}, "主机": {"hosts", "hostgroups", "hostmeta", "hosttags"},
	"主机管理": {"hosts", "hostgroups", "hostmeta", "hosttags"}, "应用中心": {"apps", "hostapps"},
	"内网穿透": {"portmap"}, "诊断": {"hosts.agent.diagnose", "network.diagnose", "settings.panel.selfcheck"},
	"待处理": {"alerts", "notifications", "tasks"}, "文件管理": {"files", "guard", "filedist"},
	"主机网络": {"network", "wireguard", "portmap"}, "网络": {"network", "wireguard", "portmap"},
	"系统软件": {"software", "market"}, "虚拟机实验室": {"vmlab"}, "审计日志": {"audit", "auditcase", "auditreport", "auditkeep", "logaudit", "logsearch"},
	"用户管理": {"users", "hostgroups", "hosttags", "hostmeta"}, "通知与告警": {"notifications", "alerts"},
	"进程": {"processes", "hosts.operations"}, "进程管理": {"processes", "hosts.operations"},
	"服务": {"services", "hosts.service", "hosts.services"}, "服务管理": {"services", "hosts.service", "hosts.services"},
	"传输": {"transfers", "filedist"}, "传输任务": {"transfers", "filedist"}, "transfers": {"transfers", "filedist"},
	"通知": {"notifications"}, "通知设置": {"notifications"}, "通知渠道": {"notifications.channels"}, "notifications": {"notifications"},
	"主机分组": {"hostgroups", "hostmeta"}, "主机标签": {"hosttags", "hostmeta"},
	"主机账户": {"hostaccounts"}, "主机账号": {"hostaccounts"},
	"容器编排": {"compose"}, "compose": {"compose"}, "容器": {"docker"},
	"应用部署": {"deployments", "gitdeploy"}, "部署": {"deployments", "gitdeploy", "secretstores"},
	"计划任务": {"cron", "hosts.operations"}, "定时任务": {"cron", "hosts.operations"},
	"端口": {"network", "portmap", "hosts.operations"}, "端口映射": {"portmap"},
	"监控": {"monitoring", "hosts.monitor", "aiops"}, "告警中心": {"alerts", "monitoring.alerts"},
	"登录页": {"settings.system.login"}, "模块开关": {"settings.modules"}, "安全策略": {"settings.security"},
	"心跳": {"settings.heartbeat"}, "探针": {"probe"}, "插件": {"plugins"},
	"插件管理": {"plugins"}, "远程桌面": {"desktop"}, "磁盘": {"storage"}, "存储": {"storage"},
}

func filterPageOperations(c apiCatalog, prefixes []string) apiCatalog {
	out := apiCatalog{modules: map[string][]apiOperation{}, operations: map[string]apiOperation{}}
	for m, ops := range c.modules {
		for _, op := range ops {
			n := strings.ToLower(op.Name)
			for _, prefix := range prefixes {
				if n == prefix || strings.HasPrefix(n, prefix+".") {
					out.modules[m] = append(out.modules[m], op)
					out.operations[op.Name] = op
					break
				}
			}
		}
	}
	return out
}
