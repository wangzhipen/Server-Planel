import { useState } from "react";
import {
  Activity,
  CheckCircle2,
  Database,
  Download,
  FileText,
  GitPullRequestDraft,
  History,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
} from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { VirtualList } from "@/components/ui/virtual-list";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, pickLanguage, useI18n } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import type { K8sCluster } from "./k8s-format";

type LogRetentionStatus = {
  clusterId: string;
  namespace: string;
  installed: boolean;
  ready: boolean;
  retentionDays: number;
  diskLimitGiB: number;
  storageReady: string;
  collectorReady: string;
  noteZh?: string;
  noteEn?: string;
};

type LogRetentionLine = {
  time: string;
  namespace?: string;
  pod?: string;
  container?: string;
  message: string;
};

type ExternalDriftItem = {
  kind: string;
  namespace?: string;
  name: string;
  severity: "high" | "medium";
  managers: string[];
  lastChange?: string;
  sensitive: boolean;
  detailZh: string;
  detailEn: string;
};

type ExternalDriftReport = {
  clusterId: string;
  scannedObjects: number;
  driftCount: number;
  highCount: number;
  items: ExternalDriftItem[];
};

type NodeHealthLink = {
  nodeName: string;
  ready: boolean;
  reason?: string;
  message?: string;
  internalIp?: string;
  hostId?: string;
  blackboxAvailable: boolean;
};

type NodeHealthLinksReport = {
  clusterId: string;
  notReadyCount: number;
  nodes: NodeHealthLink[];
};

type ClusterDBSummary = {
  namespace: string;
  name: string;
  engine: string;
  image: string;
  replicas: number;
  readyReplicas: number;
  storage: string;
  backupSchedule?: string;
  serviceHost: string;
  port: number;
};

type BackupVerificationReport = {
  id: string;
  namespace: string;
  sandboxNamespace: string;
  status: "passed" | "failed";
  checkedObjects: number;
  failedObjects: number;
  durationMs: number;
  cleanedUp: boolean;
  summaryZh: string;
  summaryEn: string;
  verifiedAt: string;
};

type HandoverDocument = {
  clusterId: string;
  clusterName: string;
  generatedAt: string;
  nodeCount: number;
  namespaceCount: number;
  workloadCount: number;
  domainCount: number;
  volumeCount: number;
  markdown: string;
};

export function K8sLogRetentionCard({ cluster, admin }: { cluster: K8sCluster; admin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/log-retention`;
  const statusQuery = useV8Query(
    `k8s-log-retention:${cluster.id}`,
    async (signal) => (await v8Api.call<{ status: LogRetentionStatus }>("GET", base, undefined, { signal })).status,
    [cluster.id],
  );
  const status = statusQuery.data;

  const [retentionDays, setRetentionDays] = useState("7");
  const [diskLimitGiB, setDiskLimitGiB] = useState("10");
  const [reviewing, setReviewing] = useState(false);

  const [qNamespace, setQNamespace] = useState("");
  const [qPod, setQPod] = useState("");
  const [qKeyword, setQKeyword] = useState("");
  const [qSince, setQSince] = useState("1440");
  const [searching, setSearching] = useState(false);
  const [lines, setLines] = useState<LogRetentionLine[]>([]);

  const runQuery = async () => {
    setSearching(true);
    try {
      const response = await v8Api.call<{ result: { lines: LogRetentionLine[] } }>("POST", `${base}/query`, {
        namespace: qNamespace.trim() || undefined,
        pod: qPod.trim() || undefined,
        keyword: qKeyword.trim() || undefined,
        sinceMinutes: Number(qSince) || 1440,
        limit: 500,
      });
      setLines(response.result.lines || []);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setSearching(false);
    }
  };

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <History className="h-4 w-4 text-primary" />
          <h3 className="font-medium">{localize("集群历史日志留存栈（VictoriaLogs + Fluent Bit）", "Cluster log retention (VictoriaLogs + Fluent Bit)")}</h3>
          {status && (
            <Badge variant={status.ready ? "success" : status.installed ? "warning" : "secondary"}>
              {status.ready
                ? localize("运行中（保留 {d} 天 / {g}Gi）", "Ready ({d}d / {g}Gi)", { d: status.retentionDays, g: status.diskLimitGiB })
                : status.installed
                  ? localize("部署中 {s}", "Starting {s}", { s: status.storageReady })
                  : localize("未安装", "Not installed")}
            </Badge>
          )}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={statusQuery.reload} aria-label={localize("刷新", "Refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {statusQuery.error && !status && <ErrorNotice error={statusQuery.error} onRetry={statusQuery.reload} />}
        {status && (status.noteZh || status.noteEn) && (
          <p className="text-xs text-muted-foreground">{pickLanguage(status.noteZh || "", status.noteEn || "")}</p>
        )}

        {admin && (
          <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/20 p-2.5 text-xs">
            <span>{localize("保留天数", "Retention (days)")}</span>
            <Input className="h-8 w-20" type="number" min={1} max={90} value={retentionDays} onChange={(e) => setRetentionDays(e.target.value)} />
            <span>{localize("磁盘上限 (GiB)", "Disk cap (GiB)")}</span>
            <Input className="h-8 w-20" type="number" min={2} max={500} value={diskLimitGiB} onChange={(e) => setDiskLimitGiB(e.target.value)} />
            <Button size="sm" className="ml-auto" onClick={() => setReviewing(true)}>
              <Plus className="h-3.5 w-3.5" />
              {status?.installed ? localize("更新配置", "Update stack") : localize("一键安装日志栈", "Install log stack")}
            </Button>
          </div>
        )}

        {status?.installed && (
          <div className="space-y-2">
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <Input className="h-8 text-xs" value={qNamespace} onChange={(e) => setQNamespace(e.target.value)} placeholder={localize("命名空间", "Namespace")} />
              <Input className="h-8 text-xs" value={qPod} onChange={(e) => setQPod(e.target.value)} placeholder={localize("Pod 名（含已删除）", "Pod (incl. deleted)")} />
              <Input className="h-8 text-xs" value={qKeyword} onChange={(e) => setQKeyword(e.target.value)} placeholder={localize("关键词", "Keyword")} />
              <Select className="h-8 text-xs" value={qSince} onChange={(e) => setQSince(e.target.value)}>
                <option value="60">{localize("最近 1 小时", "Last 1h")}</option>
                <option value="1440">{localize("最近 24 小时", "Last 24h")}</option>
                <option value="10080">{localize("最近 7 天", "Last 7d")}</option>
              </Select>
              <Button size="sm" variant="outline" disabled={searching} onClick={runQuery}>
                <Search className="h-3.5 w-3.5" />
                {searching ? localize("检索中…", "Searching…") : localize("检索历史日志", "Query history")}
              </Button>
            </div>
            {lines.length > 0 && (
              <VirtualList
                items={lines}
                itemHeight={22}
                className="h-64 overflow-auto rounded-lg bg-code p-2.5 font-mono text-micro leading-5 text-code-foreground"
                renderItem={(line, idx) => (
                  <div key={idx} className="whitespace-pre-wrap break-all">
                    <span className="mr-2 text-code-muted">{line.time}</span>
                    {line.pod && <span className="mr-2 text-primary">{line.namespace}/{line.pod}</span>}
                    {line.message}
                  </div>
                )}
              />
            )}
          </div>
        )}

        {reviewing && (
          <ChangeReview
            title={localize("安装/更新集群历史日志栈", "Install / update cluster log retention")}
            description={localize("将在 server-panel-logs 命名空间部署 VictoriaLogs 与 Fluent Bit。", "Deploys VictoriaLogs and Fluent Bit in server-panel-logs.")}
            preview={async () =>
              (
                await v8Api.call<{ plan: Plan }>("POST", `${base}/plan`, {
                  retentionDays: Number(retentionDays) || 7,
                  diskLimitGiB: Number(diskLimitGiB) || 10,
                })
              ).plan
            }
            apply={async (options: ApplyOptions) =>
              (
                await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, {
                  retentionDays: Number(retentionDays) || 7,
                  diskLimitGiB: Number(diskLimitGiB) || 10,
                  ...options,
                })
              ).results
            }
            onApplied={() => {
              toast(localize("集群历史日志栈已应用", "Cluster log retention stack applied"));
              setReviewing(false);
              statusQuery.reload();
            }}
            onClose={() => setReviewing(false)}
          />
        )}
      </CardContent>
    </Card>
  );
}

export function K8sClusterDatabasesCard({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { toast } = useToast();
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/databases`;
  const query = useV8Query(
    `k8s-cluster-dbs:${cluster.id}`,
    async (signal) => (await v8Api.call<{ databases: ClusterDBSummary[] }>("GET", base, undefined, { signal })).databases || [],
    [cluster.id],
  );
  const databases = query.data || [];

  const [namespace, setNamespace] = useState("default");
  const [name, setName] = useState("");
  const [engine, setEngine] = useState<"postgres" | "mysql">("postgres");
  const [storageGiB, setStorageGiB] = useState("10");
  const [replicas, setReplicas] = useState("1");
  const [reviewing, setReviewing] = useState(false);

  const payload = () => ({
    namespace: namespace.trim() || "default",
    name: name.trim().toLowerCase(),
    engine,
    storageGiB: Number(storageGiB) || 10,
    replicas: Number(replicas) || 1,
    backupSchedule: "0 3 * * *",
  });

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Database className="h-4 w-4 text-primary" />
          <h3 className="font-medium">{localize("集群托管数据库（PostgreSQL / MySQL）", "In-cluster managed databases")}</h3>
          <Badge variant="outline">{localize("{n} 个实例", "{n} instance(s)", { n: databases.length })}</Badge>
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={localize("刷新", "Refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {!readOnly && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-6">
            <Input className="h-8 text-xs" value={namespace} onChange={(e) => setNamespace(e.target.value)} placeholder={localize("命名空间", "Namespace")} />
            <Input className="h-8 text-xs" value={name} onChange={(e) => setName(e.target.value)} placeholder={localize("实例名如 orders-db", "Name e.g. orders-db")} />
            <Select className="h-8 text-xs" value={engine} onChange={(e) => setEngine(e.target.value as "postgres" | "mysql")}>
              <option value="postgres">PostgreSQL 16</option>
              <option value="mysql">MySQL 8.4</option>
            </Select>
            <Input className="h-8 text-xs" type="number" min={1} max={2000} value={storageGiB} onChange={(e) => setStorageGiB(e.target.value)} placeholder="GiB" />
            <Select className="h-8 text-xs" value={replicas} onChange={(e) => setReplicas(e.target.value)}>
              <option value="1">{localize("1 副本", "1 replica")}</option>
              <option value="2">{localize("2 副本 (+PDB)", "2 replicas (+PDB)")}</option>
              <option value="3">{localize("3 副本 (+PDB)", "3 replicas (+PDB)")}</option>
            </Select>
            <Button size="sm" disabled={!name.trim()} onClick={() => setReviewing(true)}>
              <Plus className="h-3.5 w-3.5" />
              {localize("创建数据库", "Create DB")}
            </Button>
          </div>
        )}

        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} />}

        {databases.length === 0 ? (
          <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
            {localize("暂无面板托管的集群数据库，创建时自动附带 Secret 凭据、持久卷与每日逻辑备份 CronJob。", "No panel-managed in-cluster databases yet. Provisions credentials Secret, PVC, and daily backup CronJob.")}
          </p>
        ) : (
          <ul className="divide-y rounded-lg border text-xs">
            {databases.map((db) => (
              <li key={`${db.namespace}/${db.name}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                <span className="font-medium">{db.namespace}/{db.name}</span>
                <Badge variant="outline">{db.engine.toUpperCase()}</Badge>
                <Badge variant={db.readyReplicas >= db.replicas && db.replicas > 0 ? "success" : "warning"}>
                  {db.readyReplicas}/{db.replicas}
                </Badge>
                <span className="font-mono text-muted-foreground">{db.serviceHost}:{db.port}</span>
                {db.storage && <span className="text-muted-foreground">{db.storage}</span>}
                {db.backupSchedule && <Badge variant="secondary">{localize("备份 {s}", "Backup {s}", { s: db.backupSchedule })}</Badge>}
              </li>
            ))}
          </ul>
        )}

        {reviewing && (
          <ChangeReview
            title={localize("创建托管数据库：{name}", "Provision database: {name}", { name })}
            description={localize("将通过预演创建 Secret、无头 Service、StatefulSet 与每日备份 CronJob。", "Creates Secret, headless Service, StatefulSet, and daily backup CronJob.")}
            preview={async () => (await v8Api.call<{ plan: Plan }>("POST", `${base}/plan`, payload())).plan}
            apply={async (options: ApplyOptions) =>
              (await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, { ...payload(), ...options })).results
            }
            onApplied={() => {
              toast(localize("已部署托管数据库 {name}", "Provisioned cluster database {name}", { name }));
              setReviewing(false);
              setName("");
              query.reload();
            }}
            onClose={() => setReviewing(false)}
          />
        )}
      </CardContent>
    </Card>
  );
}

export function K8sDriftAndBlackboxCard({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const driftQuery = useV8Query(
    `k8s-drift:${cluster.id}`,
    async (signal) =>
      (await v8Api.call<{ report: ExternalDriftReport }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/external-changes`, undefined, { signal })).report,
    [cluster.id],
  );
  const nodesQuery = useV8Query(
    `k8s-node-health:${cluster.id}`,
    async (signal) =>
      (await v8Api.call<{ report: NodeHealthLinksReport }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/node-health-links`, undefined, { signal })).report,
    [cluster.id],
  );
  const [sealingNode, setSealingNode] = useState("");

  const sealNode = async (nodeName: string) => {
    setSealingNode(nodeName);
    try {
      const response = await v8Api.call<{ hostId: string }>(
        "POST",
        `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/nodes/${encodeURIComponent(nodeName)}/seal-blackbox`,
      );
      toast(localize("已向节点主机 {h} 下发黑匣子封存请求", "Requested blackbox seal on host {h}", { h: response.hostId }));
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setSealingNode("");
    }
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <GitPullRequestDraft className="h-4 w-4 text-primary" />
            <h3 className="font-medium">{localize("面板外改动追踪（managedFields）", "External drift tracking (managedFields)")}</h3>
            {driftQuery.data && (
              <Badge variant={driftQuery.data.highCount > 0 ? "danger" : driftQuery.data.driftCount > 0 ? "warning" : "success"}>
                {localize("扫描 {s} 对象 · 发现 {d} 处外改（敏感 {h}）", "Scanned {s} · {d} external ({h} sensitive)", {
                  s: driftQuery.data.scannedObjects,
                  d: driftQuery.data.driftCount,
                  h: driftQuery.data.highCount,
                })}
              </Badge>
            )}
            <Button size="sm" variant="ghost" className="ml-auto" onClick={driftQuery.reload} aria-label={localize("刷新", "Refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
          {driftQuery.error && !driftQuery.data && <ErrorNotice error={driftQuery.error} onRetry={driftQuery.reload} />}
          {driftQuery.data && driftQuery.data.items.length === 0 && (
            <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
              {localize("未检测到绕过面板的 kubectl 或第三方控制器改动。", "No out-of-band external modifications detected.")}
            </p>
          )}
          {driftQuery.data && driftQuery.data.items.length > 0 && (
            <ul className="divide-y rounded-lg border text-xs">
              {driftQuery.data.items.slice(0, 30).map((item, idx) => (
                <li key={`${item.kind}-${item.namespace}-${item.name}-${idx}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <Badge variant={item.sensitive ? "danger" : "warning"}>{item.sensitive ? localize("敏感资源", "Sensitive") : localize("外部改动", "External")}</Badge>
                  <span className="font-medium">{item.kind} {item.namespace ? `${item.namespace}/` : ""}{item.name}</span>
                  <span className="text-muted-foreground">{pickLanguage(item.detailZh, item.detailEn)}</span>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <Activity className="h-4 w-4 text-primary" />
            <h3 className="font-medium">{localize("节点健康与黑匣子联动", "Node health & blackbox linkage")}</h3>
            {nodesQuery.data && (
              <Badge variant={nodesQuery.data.notReadyCount > 0 ? "danger" : "success"}>
                {nodesQuery.data.notReadyCount > 0
                  ? localize("{n} 个节点未就绪", "{n} node(s) NotReady", { n: nodesQuery.data.notReadyCount })
                  : localize("全部节点就绪", "All nodes Ready")}
              </Badge>
            )}
            <Button size="sm" variant="ghost" className="ml-auto" onClick={nodesQuery.reload} aria-label={localize("刷新", "Refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
          {nodesQuery.error && !nodesQuery.data && <ErrorNotice error={nodesQuery.error} onRetry={nodesQuery.reload} />}
          {nodesQuery.data && (
            <ul className="divide-y rounded-lg border text-xs">
              {nodesQuery.data.nodes.map((node) => (
                <li key={node.nodeName} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <Badge variant={node.ready ? "success" : "danger"}>{node.ready ? "Ready" : "NotReady"}</Badge>
                  <span className="font-medium">{node.nodeName}</span>
                  {node.internalIp && <span className="num text-muted-foreground">{node.internalIp}</span>}
                  {!node.ready && node.reason && <span className="text-destructive">{node.reason}</span>}
                  {!readOnly && node.blackboxAvailable && (
                    <Button
                      size="sm"
                      variant="outline"
                      className="ml-auto"
                      disabled={sealingNode === node.nodeName}
                      onClick={() => sealNode(node.nodeName)}
                    >
                      <ShieldAlert className="h-3.5 w-3.5" />
                      {localize("封存黑匣子", "Seal blackbox")}
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

export function K8sBackupVerifyAndHandoverCard({ cluster, readOnly = false }: { cluster: K8sCluster; readOnly?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const verifyBase = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/backup-verifications`;
  const listQuery = useV8Query(
    `k8s-backup-verify:${cluster.id}`,
    async (signal) => (await v8Api.call<{ verifications: BackupVerificationReport[] }>("GET", verifyBase, undefined, { signal })).verifications || [],
    [cluster.id],
  );
  const [verifyNS, setVerifyNS] = useState("default");
  const [running, setRunning] = useState(false);
  const [handover, setHandover] = useState<HandoverDocument | null>(null);
  const [loadingHandover, setLoadingHandover] = useState(false);

  const runDrill = async () => {
    setRunning(true);
    try {
      const response = await v8Api.call<{ report: BackupVerificationReport }>("POST", verifyBase, {
        namespace: verifyNS.trim() || "default",
      });
      toast(pickLanguage(response.report.summaryZh, response.report.summaryEn));
      listQuery.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setRunning(false);
    }
  };

  const loadHandover = async () => {
    setLoadingHandover(true);
    try {
      const response = await v8Api.call<{ document: HandoverDocument }>(
        "GET",
        `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/handover`,
      );
      setHandover(response.document);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setLoadingHandover(false);
    }
  };

  const downloadHandover = () => {
    if (!handover) return;
    const blob = new Blob([handover.markdown], { type: "text/markdown;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `k8s-handover-${handover.clusterName || handover.clusterId}.md`;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <CheckCircle2 className="h-4 w-4 text-primary" />
            <h3 className="font-medium">{localize("集群备份还原验证演练", "Cluster backup restore verification")}</h3>
            <div className="ml-auto flex items-center gap-2">
              {!readOnly && (
                <>
                  <Input className="h-8 w-32 text-xs" value={verifyNS} onChange={(e) => setVerifyNS(e.target.value)} placeholder="default" />
                  <Button size="sm" disabled={running} onClick={runDrill}>
                    {running ? localize("演练中…", "Verifying…") : localize("立即演练验证", "Run restore drill")}
                  </Button>
                </>
              )}
              <Button size="sm" variant="ghost" onClick={listQuery.reload} aria-label={localize("刷新", "Refresh")}>
                <RefreshCw className="h-4 w-4" />
              </Button>
            </div>
          </div>
          {listQuery.error && <ErrorNotice error={listQuery.error} onRetry={listQuery.reload} />}
          {(listQuery.data || []).length === 0 ? (
            <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
              {localize("尚无备份还原演练记录。", "No backup verification drills recorded yet.")}
            </p>
          ) : (
            <ul className="divide-y rounded-lg border text-xs">
              {(listQuery.data || []).map((rep) => (
                <li key={rep.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <Badge variant={rep.status === "passed" ? "success" : "danger"}>{rep.status.toUpperCase()}</Badge>
                  <span className="font-medium">{rep.namespace}</span>
                  <span className="text-muted-foreground">{pickLanguage(rep.summaryZh, rep.summaryEn)}</span>
                  <span className="num ml-auto text-muted-foreground">{rep.durationMs}ms</span>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <FileText className="h-4 w-4 text-primary" />
            <h3 className="font-medium">{localize("集群交接与应急逃生手册", "Cluster handover & escape guide")}</h3>
            <div className="ml-auto flex gap-2">
              <Button size="sm" variant="outline" disabled={loadingHandover} onClick={loadHandover}>
                {loadingHandover ? localize("生成中…", "Generating…") : localize("生成交接手册", "Generate handover")}
              </Button>
              {handover && (
                <Button size="sm" onClick={downloadHandover}>
                  <Download className="h-3.5 w-3.5" />
                  {localize("下载 Markdown", "Download .md")}
                </Button>
              )}
            </div>
          </div>
          {handover && (
            <pre className="max-h-80 overflow-auto rounded-lg bg-muted/50 p-3 font-mono text-xs whitespace-pre-wrap">
              {handover.markdown}
            </pre>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
