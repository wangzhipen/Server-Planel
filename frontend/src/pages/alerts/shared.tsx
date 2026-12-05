// What the alert center's tabs share: sources, levels, metrics and badges.
import type { V8AlertCenterEvent } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { translate } from "@/i18n";
import "@/i18n/pages/alert-hosts";

export type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

export type HostOption = { id: string; name?: string; address?: string };

/** A host's name for alert views. Alerts outlive the hosts they were about,
 * so once the host list has loaded an id that is not in it is called a
 * deleted host (with a short id to tell several apart) instead of showing
 * the raw id; while the list is still loading the id is shown as is. */
export function alertHostName(id: string | undefined, hosts: HostOption[] | undefined, deletedLabel: (shortId: string) => string) {
  if (!id) return "";
  if (!hosts) return id;
  const host = hosts.find((item) => item.id === id);
  if (host) return host.name || host.address || id;
  return deletedLabel(id.replace(/^host-/, "").slice(0, 8));
}

export const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

export const pageSize = 50;

export const sources = ["monitor", "insight", "probe", "security", "k8s", "cron", "backup", "site", "expiry", "deploy", "audit", "clock", "webhook", "panel"] as const;

export function sourceLabel(source: string, tx: Tx) {
  return ({
    monitor: tx("主机监控", "Host monitoring"),
    insight: tx("趋势与异常", "Trends & anomalies"),
    probe: tx("拨测", "Probes"),
    security: tx("安全", "Security"),
    k8s: "Kubernetes",
    cron: tx("定时任务", "Cron"),
    backup: tx("备份", "Backups"),
    site: tx("网站证书", "Certificates"),
    expiry: tx("到期提醒", "Expiry"),
    deploy: translate("alertHosts.sourceDeploy"),
    audit: translate("alertHosts.sourceAudit"),
    clock: translate("alertHosts.sourceClock"),
    webhook: tx("外部接入", "External webhook"),
    panel: tx("面板自身", "The panel"),
    incident: tx("关联事件", "Incident"),
  } as Record<string, string>)[source] || source;
}

export function levelBadge(level: string, tx: Tx) {
  if (level === "critical") return <Badge variant="danger">{tx("严重", "Critical")}</Badge>;
  if (level === "warning") return <Badge variant="warning">{tx("警告", "Warning")}</Badge>;
  return <Badge variant="secondary">{tx("通知", "Notice")}</Badge>;
}

export function stateBadge(event: V8AlertCenterEvent, tx: Tx) {
  if (event.state === "resolved") return <Badge variant="success">{tx("已恢复", "Resolved")}</Badge>;
  if (event.silenced) return <Badge variant="secondary">{tx("已静默", "Silenced")}</Badge>;
  if (event.suppressed === "host_offline") return <Badge variant="secondary">{tx("主机离线，已抑制", "Held: host offline")}</Badge>;
  if (event.suppressed === "undelivered") return <Badge variant="danger">{tx("告警中，通知未送达", "Firing, notification not delivered")}</Badge>;
  if (event.ackAt) return <Badge variant="secondary">{tx("已确认", "Acknowledged")}</Badge>;
  if (event.state === "info") return <Badge variant="secondary">{tx("通知", "Notice")}</Badge>;
  return <Badge variant="danger">{tx("告警中", "Firing")}</Badge>;
}

type MetricLabel = { zh: string; en: string; unit: string; meaning: [string, string]; advice: [string, string] };

// What each metric means and what threshold suits most hosts (delivery plan
// 2.3), shown next to the rule so nobody has to guess a number.
export const metricLabels: Record<string, MetricLabel> = {
  cpu_percent: { unit: "%", zh: "CPU 使用率", en: "CPU usage", meaning: ["所有核心的平均繁忙程度。短时冲高很常见，持续打满才会拖慢网站和任务。", "How busy all cores are on average. Short spikes are normal; staying pegged is what slows sites and jobs."], advice: [">= 90%，持续 10 分钟；业务忽高忽低的主机用「偏离常态 3σ」。", ">= 90% for 10 minutes; on hosts whose load follows the business, use unusual by 3σ."] },
  memory_percent: { unit: "%", zh: "内存使用率", en: "Memory usage", meaning: ["已用内存（不含可回收的缓存）。长期接近 100% 会触发 OOM，进程被系统杀掉。", "Memory in use, not counting reclaimable cache. Near 100% the kernel starts killing processes (OOM)."], advice: [">= 95%，持续 10 分钟。", ">= 95% for 10 minutes."] },
  disk_percent: { unit: "%", zh: "磁盘使用率", en: "Disk usage", meaning: ["最满的那个分区的使用率。写满后数据库、日志和备份都会失败。", "Usage of the fullest partition. Once full, databases, logs and backups fail."], advice: [">= 85% 警告（持续 5 分钟），>= 95% 严重（持续 2 分钟）。", ">= 85% warning for 5 minutes, >= 95% critical for 2 minutes."] },
  swap_percent: { unit: "%", zh: "交换分区使用率", en: "Swap usage", meaning: ["已用交换空间占总量的比例。持续升高说明内存不够，系统在用磁盘顶替，会明显变慢。没有交换分区的主机不检查。", "Share of swap in use. A steady rise means memory runs short and the disk stands in, which is slow. Hosts without swap are skipped."], advice: [">= 50%，持续 15 分钟。", ">= 50% for 15 minutes."] },
  inode_percent: { unit: "%", zh: "inode 使用率", en: "Inode usage", meaning: ["每个分区已用文件数（inode）的比例。用完后即使还有空间也写不了新文件，常见于大量小文件的缓存和会话目录。", "Share of file slots (inodes) in use on each partition. Once used up, no new file can be written even with space left; common with caches and session folders full of small files."], advice: [">= 90%，持续 10 分钟。", ">= 90% for 10 minutes."] },
  load_1: { unit: "", zh: "1 分钟负载", en: "1-minute load", meaning: ["等待 CPU 和磁盘的任务数。合适的数值和核心数有关，没有统一的固定线。", "Tasks waiting for CPU or disk. A sensible value depends on the core count, so no fixed line suits every host."], advice: ["「偏离常态 3σ」，持续 15 分钟；要固定线就用核心数 × 2。", "Unusual by 3σ for 15 minutes; for a fixed line use cores × 2."] },
  failed_services: { unit: "", zh: "失败的服务数", en: "Failed services", meaning: ["systemd 中处于 failed 状态的服务个数。", "Services systemd reports as failed."], advice: [">= 1，持续 10 分钟（避开重启中的短暂失败）。", ">= 1 for 10 minutes (rides out a restart)."] },
  disk_health_problems: { unit: "", zh: "有问题的磁盘和 RAID 数", en: "Disks and arrays with problems", meaning: ["磁盘自己报告的故障前兆：自检未通过、坏扇区、待重映射扇区、NVMe 介质错误或寿命用尽；以及软件 RAID 掉盘、ZFS 存储池降级。磁盘自检需要主机装有 smartmontools，虚拟云盘一般没有 SMART；RAID 和 ZFS 不需要。", "Signs a disk reports before it fails: a failed self-assessment, bad or pending sectors, NVMe media errors or worn-out flash; also software RAID arrays that lost a disk and degraded ZFS pools. SMART needs smartmontools on the host and virtual cloud disks usually have none; RAID and ZFS need nothing."], advice: [">= 1，立即告警，级别「严重」：这些问题不会自己好转。", ">= 1 at once, critical: these do not go away by waiting."] },
  collection_failed: { unit: "", zh: "指标采集失败", en: "Metrics collection failed", meaning: ["Agent 在线但读不到指标，常见于权限或磁盘问题。", "The Agent is online but cannot read metrics, usually permissions or a disk problem."], advice: ["持续 5 分钟。", "For 5 minutes."] },
  agent_offline: { unit: "", zh: "Agent 离线", en: "Agent offline", meaning: ["面板收不到主机心跳：主机宕机、断网或 Agent 停止。离线期间该主机的其他告警会被抑制。", "The panel gets no heartbeat: the host is down, cut off or the Agent stopped. Its other alerts are held while it is offline."], advice: ["持续 3 分钟，级别「严重」。", "For 3 minutes, critical."] },
  tunnel_disconnected: { unit: "", zh: "隧道断开", en: "Tunnel disconnected", meaning: ["反向隧道断开，面板暂时无法操作这台主机。", "The reverse tunnel dropped; the panel cannot operate the host for now."], advice: ["持续 5 分钟。", "For 5 minutes."] },
};

export const binaryMetrics = new Set(["collection_failed", "agent_offline", "tunnel_disconnected"]);

// Metrics a rule can watch against the host's own usual range.
export const usualMetrics = new Set(["cpu_percent", "memory_percent", "load_1", "disk_percent"]);

export const UNUSUAL = "unusual";
