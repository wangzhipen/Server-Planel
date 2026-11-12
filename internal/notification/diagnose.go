package notification

import (
	"regexp"
	"strings"
)

// Diagnosis explains an alert for a reader who was not watching: what kind of
// fault it is, the likely cause and what to do. Every alert source sends
// plain title and text, so the explanation is matched from them (and the
// source, when the alert hub names it); an alert nothing matches still gets
// its source's general advice.
type Diagnosis struct {
	Type  string   // 错误类型 / kind of fault
	Cause string   // 故障原因 / likely cause
	Fixes []string // 修复建议 / what to try, in order
}

type diagnosisRule struct {
	sources []string // empty: any
	match   *regexp.Regexp
	diag    Diagnosis
}

var diagnosisRules = []diagnosisRule{
	{match: regexp.MustCompile(`(?i)agent_offline|agent 离线|agent offline|tunnel_disconnected|隧道断开`), diag: Diagnosis{
		Type:  "主机失联 · Agent 离线 / Host unreachable",
		Cause: "面板超过 3 分钟没有收到这台主机 Agent 的心跳：主机可能宕机或重启中，网络或安全组断开了到面板的连接，或者 Agent 进程停止了。",
		Fixes: []string{"先在云厂商控制台确认主机是否在运行、有无欠费或被暂停", "能登录主机时运行 systemctl status server-panel-agent 查看 Agent 状态，必要时 systemctl restart server-panel-agent", "检查主机到面板地址的出站网络与防火墙、安全组规则", "如果主机是有意关机，可以在 监控 → 告警规则 中暂停这台主机的告警"}}},
	{match: regexp.MustCompile(`(?i)collection_failed|采集失败`), diag: Diagnosis{
		Type:  "监控采集失败 / Metrics collection failed",
		Cause: "主机在线，但面板拿不到它的监控数据，通常是 Agent 版本过旧、采集命令超时，或 Prometheus 抓取失败。",
		Fixes: []string{"在 主机 → Agent 升级 中把 Agent 升到最新版本", "在主机详情的 诊断 里运行一次自检，查看是哪一项采集出错", "主机负载极高时采集也会超时，先确认 CPU 和内存是否已经耗尽"}}},
	{match: regexp.MustCompile(`(?i)cpu_percent|\bcpu\b|处理器`), diag: Diagnosis{
		Type:  "资源告警 · CPU 使用率过高 / High CPU",
		Cause: "CPU 使用率持续超过阈值。常见原因是某个进程跑满（死循环、批量任务、被挖矿）、访问量突增，或实例规格偏小。",
		Fixes: []string{"在主机的 进程 页按 CPU 排序，找出占用最高的进程", "确认是否是计划任务、备份或构建在运行；是的话可以错开时间", "出现陌生进程（如 xmrig、kdevtmpfs）时按入侵处理：结束进程、检查 crontab 与 ~/.ssh/authorized_keys，并修改密码", "长期偏高说明规格不够，考虑升级配置或把服务拆到其他主机"}}},
	{match: regexp.MustCompile(`(?i)memory_percent|内存|\bmemory\b|oom`), diag: Diagnosis{
		Type:  "资源告警 · 内存不足 / Low memory",
		Cause: "内存使用率持续超过阈值。可能是某个服务内存泄漏、缓存配置过大、容器没有设置内存上限，严重时系统会触发 OOM 杀进程。",
		Fixes: []string{"在主机的 进程 页按内存排序，找出占用最多的进程", "运行 dmesg -T | grep -i oom 查看是否已有进程被 OOM 杀掉", "为数据库、Java 等服务设置合理的内存上限，给容器加上 memory limit", "小内存主机可以添加 swap 作为缓冲，长期不足需要升级内存"}}},
	// Before the disk-space entry: "磁盘健康" would match that one too.
	{match: regexp.MustCompile(`(?i)disk_health|smart`), diag: Diagnosis{
		Type:  "磁盘健康 · SMART 预警 / Disk health (SMART)",
		Cause: "磁盘自己报告了故障前兆：自检未通过、出现坏扇区或待重映射扇区、NVMe 介质错误或寿命用尽。这些通常不会自己好转，磁盘可能在几天到几周内失效。",
		Fixes: []string{"先确认最近的备份可用，必要时立即做一次整机或数据备份", "在主机的 存储 页查看是哪块盘、哪项指标异常", "运行 smartctl -a /dev/<盘> 查看完整报告，可用 smartctl -t short 做一次短自检", "安排更换磁盘；RAID 中的盘尽快替换并等待重建完成"}}},
	{match: regexp.MustCompile(`(?i)disk_percent|inode|磁盘|\bdisk\b|no space left`), diag: Diagnosis{
		Type:  "资源告警 · 磁盘空间不足 / Low disk space",
		Cause: "磁盘（或 inode）使用率超过阈值。最常见的是日志不断增长、Docker 镜像和容器日志堆积、备份文件留在本机，写满后服务会无法写入并报错。",
		Fixes: []string{"在主机的 文件 页或运行 du -xh / --max-depth=2 | sort -h | tail 找出大目录", "清理旧日志：journalctl --vacuum-size=200M，检查 /var/log 下的大文件", "Docker 主机运行 docker system prune 清理无用镜像和停止的容器", "把备份改存到 S3 / SFTP 异地存储，并为日志配置 logrotate", "空间长期不够时扩容云盘"}}},
	{match: regexp.MustCompile(`(?i)failed_services|服务失败|failed service`), diag: Diagnosis{
		Type:  "系统服务失败 / A system service failed",
		Cause: "systemd 中有服务进入 failed 状态，通常是配置写错、依赖的端口或文件不存在，或进程启动后立即崩溃。",
		Fixes: []string{"运行 systemctl --failed 查看是哪些服务", "用 journalctl -u <服务名> -n 50 查看失败原因", "修好配置后 systemctl restart <服务名>；不再需要的服务用 systemctl disable 停用"}}},
	{match: regexp.MustCompile(`(?i)ssl|证书|certificate|tls`), diag: Diagnosis{
		Type:  "证书告警 / Certificate",
		Cause: "网站证书即将过期或校验失败。自动续期可能因为 DNS 解析变更、80 端口被占用或验证文件不可访问而失败。",
		Fixes: []string{"在 网站 → SSL 中查看证书到期时间和最近一次续期日志", "确认域名仍解析到这台主机，且 80/443 端口对外开放", "手动点一次「续期」，失败时按日志提示处理；使用 DNS 验证的检查 DNS 服务商密钥是否有效"}}},
	{sources: []string{"probe"}, match: regexp.MustCompile(`(?i)timeout|超时|timed out`), diag: Diagnosis{
		Type:  "拨测失败 · 响应超时 / Probe timed out",
		Cause: "探测节点在限定时间内没有收到响应：服务过载响应慢、端口被防火墙丢弃，或链路丢包严重。",
		Fixes: []string{"从其他网络手动访问一次，判断是全局故障还是部分线路问题", "检查服务进程是否存活、负载是否过高", "检查防火墙和安全组是否放行了探测的端口"}}},
	{sources: []string{"probe"}, match: regexp.MustCompile(`(?i)\b5\d\d\b|bad gateway|service unavailable`), diag: Diagnosis{
		Type:  "拨测失败 · 服务端错误 (5xx) / Server error",
		Cause: "网站返回了 5xx 状态码：后端应用崩溃或未启动（502）、过载或维护中（503）、反向代理等待后端超时（504）。",
		Fixes: []string{"查看后端应用进程或容器是否在运行，必要时重启", "查看 Nginx / OpenResty 错误日志与应用日志中的最新报错", "确认反向代理指向的端口与应用实际监听的端口一致"}}},
	{sources: []string{"probe"}, match: regexp.MustCompile(`(?i)dns|resolve|解析`), diag: Diagnosis{
		Type:  "拨测失败 · DNS 解析失败 / DNS",
		Cause: "域名无法解析，可能是解析记录被删除或修改、域名过期，或 DNS 服务商故障。",
		Fixes: []string{"用 nslookup 或 dig 检查域名的解析结果", "登录 DNS 服务商确认记录存在且指向正确", "确认域名没有过期、没有被注册商暂停"}}},
	{sources: []string{"probe"}, match: regexp.MustCompile(`(?i)refused|拒绝|connect`), diag: Diagnosis{
		Type:  "拨测失败 · 连接被拒绝 / Connection refused",
		Cause: "目标端口没有程序在监听，或防火墙主动拒绝了连接，通常意味着服务已经停止。",
		Fixes: []string{"在主机上运行 ss -ltnp 确认端口是否在监听", "启动或重启对应服务", "检查防火墙规则是否误拦截"}}},
	{sources: []string{"k8s"}, match: regexp.MustCompile(`(?i)crashloop|back-off restarting|backoff`), diag: Diagnosis{
		Type:  "Kubernetes · 容器反复崩溃 (CrashLoopBackOff)",
		Cause: "Pod 中的容器启动后立即退出，被不断重启：常见于启动命令出错、缺少配置或环境变量、依赖服务不可达。",
		Fixes: []string{"在 K8s → 工作负载 中打开这个 Pod 查看日志（包括上一次崩溃的日志）", "检查 ConfigMap、Secret 和环境变量是否齐全", "确认依赖的数据库或服务地址可达"}}},
	{sources: []string{"k8s"}, match: regexp.MustCompile(`(?i)oomkill`), diag: Diagnosis{
		Type:  "Kubernetes · 内存超限被杀 (OOMKilled)",
		Cause: "容器使用的内存超过了 limits，被内核强制结束。",
		Fixes: []string{"适当提高容器的 memory limits", "检查应用是否有内存泄漏", "配置自动扩缩，把压力分到更多副本"}}},
	{sources: []string{"k8s"}, match: regexp.MustCompile(`(?i)imagepull|errimage|pull`), diag: Diagnosis{
		Type:  "Kubernetes · 镜像拉取失败 (ImagePullBackOff)",
		Cause: "节点拉不到镜像：镜像名或标签写错、私有仓库没有配置凭据，或节点访问不了镜像仓库。",
		Fixes: []string{"核对镜像名称和标签", "私有仓库需要配置 imagePullSecrets", "在节点上手动拉取一次镜像，确认网络和镜像加速配置"}}},
	{sources: []string{"k8s"}, match: regexp.MustCompile(`(?i)failedscheduling|insufficient|unschedulable`), diag: Diagnosis{
		Type:  "Kubernetes · 无法调度 (FailedScheduling)",
		Cause: "没有节点能满足 Pod 的资源请求或调度约束（CPU/内存不足、污点、亲和性规则）。",
		Fixes: []string{"查看事件里提示的具体原因", "降低 requests 或给集群增加节点", "检查节点污点与 Pod 的容忍、亲和性配置"}}},
	{sources: []string{"security"}, match: regexp.MustCompile(`(?i)暴力|brute|fail2ban|登录失败|failed login|封禁`), diag: Diagnosis{
		Type:  "安全告警 · SSH 暴力破解 / Brute-force sign-ins",
		Cause: "有来源在短时间内多次尝试登录失败，属于常见的自动化扫描与密码爆破。",
		Fixes: []string{"在 安全中心 开启 SSH 防护（fail2ban），自动封禁这些来源", "改用密钥登录并关闭密码登录（PasswordAuthentication no）", "把 SSH 改到非 22 端口，或在安全组里只允许固定 IP 访问", "确认被封禁的不是你自己的地址；是的话解封并加入白名单"}}},
}

// sourceAdvice is the fallback for each alert source.
var sourceAdvice = map[string]Diagnosis{
	"monitor":  {Type: "主机监控告警 / Host monitoring", Cause: "主机的某项监控指标超过了告警规则的阈值。", Fixes: []string{"打开告警中心查看该指标的趋势图，判断是突增还是持续偏高", "在主机详情里查看进程、日志定位原因", "阈值不合适时在 监控 → 告警规则 中调整"}},
	"probe":    {Type: "拨测失败 / Probe failed", Cause: "从探测节点访问目标失败，网站或服务可能对外不可用。", Fixes: []string{"手动访问一次确认是否全局故障", "检查服务进程、反向代理和防火墙", "查看拨测详情里各线路的结果，判断是否只是部分线路异常"}},
	"k8s":      {Type: "Kubernetes 事件 / Kubernetes event", Cause: "集群中出现了 Warning 级别事件。", Fixes: []string{"在 K8s 页面查看相关对象的事件和日志", "按事件原因检查资源配额、镜像、配置"}},
	"security": {Type: "安全告警 / Security", Cause: "安全中心检测到可疑行为或配置风险。", Fixes: []string{"在安全中心查看事件详情与来源", "确认是否为本人操作；不是的话修改密码并检查登录记录"}},
	"backup":   {Type: "备份失败 / Backup failed", Cause: "备份任务没有按计划完成，可能是空间不足、异地存储凭据失效或网络中断。", Fixes: []string{"在 备份 页查看任务日志中的错误", "检查本机磁盘空间和异地存储（S3 / SFTP）的凭据与连通性", "手动执行一次备份确认已恢复"}},
	"cron":     {Type: "计划任务失败 / Scheduled job failed", Cause: "计划任务以非零状态退出或没有按时运行。", Fixes: []string{"在 计划任务 中查看这次运行的输出", "在主机上手动执行命令复现错误", "检查脚本依赖的文件、权限和环境变量"}},
	"deploy":   {Type: "部署失败 / Deployment failed", Cause: "自动部署在构建或启动阶段出错。", Fixes: []string{"在部署记录中查看构建日志", "确认这次提交能在本地正常构建", "必要时回滚到上一个成功的版本"}},
	"site":     {Type: "网站告警 / Website", Cause: "网站的可用性或证书出现问题。", Fixes: []string{"在 网站 页查看站点状态与日志", "检查证书、反向代理和后端服务"}},
	"expiry":   {Type: "到期提醒 / Expiry", Cause: "主机或服务即将到期。", Fixes: []string{"按时续费，避免实例被释放导致数据丢失", "不再使用的主机可在面板中移除"}},
	"panel":    {Type: "面板自检 / Panel self-check", Cause: "面板自身的备份或自检没有通过。", Fixes: []string{"在 设置 → 面板备份 查看最近一次运行的错误", "确认面板主机的磁盘空间与异地存储配置"}},
}

var kindAdvice = map[string]Diagnosis{
	EventTaskFailed: {Type: "任务失败 / Task failed", Cause: "面板任务执行失败或被取消。", Fixes: []string{"在 任务中心 打开这次任务查看完整日志", "按日志中的错误修正后重试"}},
	EventSecurity:   sourceAdvice["security"],
	EventProbe:      sourceAdvice["probe"],
}

// Diagnose explains a message; ok is false for messages that are not faults
// (recoveries, completed tasks, tests).
func Diagnose(message Message) (Diagnosis, bool) {
	switch message.Level {
	case "resolved", "success", "info":
		return Diagnosis{}, false
	}
	if message.Kind == EventAI {
		return Diagnosis{}, false
	}
	text := message.Title + "\n" + message.Text
	for _, rule := range diagnosisRules {
		if len(rule.sources) > 0 && !containsString(rule.sources, message.Source) {
			continue
		}
		if rule.match.MatchString(text) {
			return rule.diag, true
		}
	}
	if advice, ok := sourceAdvice[message.Source]; ok {
		return advice, true
	}
	if advice, ok := kindAdvice[message.Kind]; ok {
		return advice, true
	}
	if strings.HasPrefix(message.Kind, "alert.") {
		return sourceAdvice["monitor"], true
	}
	return Diagnosis{}, false
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
