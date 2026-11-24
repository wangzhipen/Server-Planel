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
import { pickLanguage, useI18n, translate } from "@/i18n";
import "@/i18n/pages/k8s-ops-complete";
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
          <h3 className="font-medium">{translate("k8s-ops-complete.clusterLogRetentionVictorialogs")}</h3>
          {status && (
            <Badge variant={status.ready ? "success" : status.installed ? "warning" : "secondary"}>
              {status.ready
                ? translate("k8s-ops-complete.readyDGi", { d: status.retentionDays, g: status.diskLimitGiB })
                : status.installed
                  ? translate("k8s-ops-complete.starting", { s: status.storageReady })
                  : translate("k8s-ops-complete.notInstalled")}
            </Badge>
          )}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={statusQuery.reload} aria-label={translate("k8s-ops-complete.refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {statusQuery.error && !status && <ErrorNotice error={statusQuery.error} onRetry={statusQuery.reload} />}
        {status && (status.noteZh || status.noteEn) && (
          <p className="text-xs text-muted-foreground">{pickLanguage(status.noteZh || "", status.noteEn || "")}</p>
        )}

        {admin && (
          <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/20 p-2.5 text-xs">
            <span>{translate("k8s-ops-complete.retentionDays")}</span>
            <Input className="h-8 w-20" type="number" min={1} max={90} value={retentionDays} onChange={(e) => setRetentionDays(e.target.value)} />
            <span>{translate("k8s-ops-complete.diskCapGib")}</span>
            <Input className="h-8 w-20" type="number" min={2} max={500} value={diskLimitGiB} onChange={(e) => setDiskLimitGiB(e.target.value)} />
            <Button size="sm" className="ml-auto" onClick={() => setReviewing(true)}>
              <Plus className="h-3.5 w-3.5" />
              {status?.installed ? translate("k8s-ops-complete.updateStack") : translate("k8s-ops-complete.installLogStack")}
            </Button>
          </div>
        )}

        {status?.installed && (
          <div className="space-y-2">
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <Input className="h-8 text-xs" value={qNamespace} onChange={(e) => setQNamespace(e.target.value)} placeholder={translate("k8s-ops-complete.namespace")} />
              <Input className="h-8 text-xs" value={qPod} onChange={(e) => setQPod(e.target.value)} placeholder={translate("k8s-ops-complete.podInclDeleted")} />
              <Input className="h-8 text-xs" value={qKeyword} onChange={(e) => setQKeyword(e.target.value)} placeholder={translate("k8s-ops-complete.keyword")} />
              <Select className="h-8 text-xs" value={qSince} onChange={(e) => setQSince(e.target.value)}>
                <option value="60">{translate("k8s-ops-complete.last1h")}</option>
                <option value="1440">{translate("k8s-ops-complete.last24h")}</option>
                <option value="10080">{translate("k8s-ops-complete.last7d")}</option>
              </Select>
              <Button size="sm" variant="outline" disabled={searching} onClick={runQuery}>
                <Search className="h-3.5 w-3.5" />
                {searching ? translate("k8s-ops-complete.searching") : translate("k8s-ops-complete.queryHistory")}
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
            title={translate("k8s-ops-complete.installUpdateClusterLog")}
            description={translate("k8s-ops-complete.deploysVictorialogsAndFluent")}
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
              toast(translate("k8s-ops-complete.clusterLogRetentionStack"));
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
          <h3 className="font-medium">{translate("k8s-ops-complete.inClusterManagedDatabases")}</h3>
          <Badge variant="outline">{translate("k8s-ops-complete.instanceS", { n: databases.length })}</Badge>
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={translate("k8s-ops-complete.refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {!readOnly && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-6">
            <Input className="h-8 text-xs" value={namespace} onChange={(e) => setNamespace(e.target.value)} placeholder={translate("k8s-ops-complete.namespace")} />
            <Input className="h-8 text-xs" value={name} onChange={(e) => setName(e.target.value)} placeholder={translate("k8s-ops-complete.nameEGOrders")} />
            <Select className="h-8 text-xs" value={engine} onChange={(e) => setEngine(e.target.value as "postgres" | "mysql")}>
              <option value="postgres">PostgreSQL 16</option>
              <option value="mysql">MySQL 8.4</option>
            </Select>
            <Input className="h-8 text-xs" type="number" min={1} max={2000} value={storageGiB} onChange={(e) => setStorageGiB(e.target.value)} placeholder="GiB" />
            <Select className="h-8 text-xs" value={replicas} onChange={(e) => setReplicas(e.target.value)}>
              <option value="1">{translate("k8s-ops-complete.n1Replica")}</option>
              <option value="2">{translate("k8s-ops-complete.n2ReplicasPdb")}</option>
              <option value="3">{translate("k8s-ops-complete.n3ReplicasPdb")}</option>
            </Select>
            <Button size="sm" disabled={!name.trim()} onClick={() => setReviewing(true)}>
              <Plus className="h-3.5 w-3.5" />
              {translate("k8s-ops-complete.createDb")}
            </Button>
          </div>
        )}

        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} />}

        {databases.length === 0 ? (
          <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
            {translate("k8s-ops-complete.noPanelManagedIn")}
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
                {db.backupSchedule && <Badge variant="secondary">{translate("k8s-ops-complete.backup", { s: db.backupSchedule })}</Badge>}
              </li>
            ))}
          </ul>
        )}

        {reviewing && (
          <ChangeReview
            title={translate("k8s-ops-complete.provisionDatabase", { name })}
            description={translate("k8s-ops-complete.createsSecretHeadlessService")}
            preview={async () => (await v8Api.call<{ plan: Plan }>("POST", `${base}/plan`, payload())).plan}
            apply={async (options: ApplyOptions) =>
              (await v8Api.call<{ results: ApplyResult[] }>("POST", `${base}/apply`, { ...payload(), ...options })).results
            }
            onApplied={() => {
              toast(translate("k8s-ops-complete.provisionedClusterDatabase", { name }));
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
      toast(translate("k8s-ops-complete.requestedBlackboxSealOn", { h: response.hostId }));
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
            <h3 className="font-medium">{translate("k8s-ops-complete.externalDriftTrackingManagedfields")}</h3>
            {driftQuery.data && (
              <Badge variant={driftQuery.data.highCount > 0 ? "danger" : driftQuery.data.driftCount > 0 ? "warning" : "success"}>
                {translate("k8s-ops-complete.scannedExternalSensitive", {
                  s: driftQuery.data.scannedObjects,
                  d: driftQuery.data.driftCount,
                  h: driftQuery.data.highCount,
                })}
              </Badge>
            )}
            <Button size="sm" variant="ghost" className="ml-auto" onClick={driftQuery.reload} aria-label={translate("k8s-ops-complete.refresh")}>
              <RefreshCw className="h-4 w-4" />
            </Button>
          </div>
          {driftQuery.error && !driftQuery.data && <ErrorNotice error={driftQuery.error} onRetry={driftQuery.reload} />}
          {driftQuery.data && driftQuery.data.items.length === 0 && (
            <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
              {translate("k8s-ops-complete.noOutOfBand")}
            </p>
          )}
          {driftQuery.data && driftQuery.data.items.length > 0 && (
            <ul className="divide-y rounded-lg border text-xs">
              {driftQuery.data.items.slice(0, 30).map((item, idx) => (
                <li key={`${item.kind}-${item.namespace}-${item.name}-${idx}`} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <Badge variant={item.sensitive ? "danger" : "warning"}>{item.sensitive ? translate("k8s-ops-complete.sensitive") : translate("k8s-ops-complete.external")}</Badge>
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
            <h3 className="font-medium">{translate("k8s-ops-complete.nodeHealthBlackboxLinkage")}</h3>
            {nodesQuery.data && (
              <Badge variant={nodesQuery.data.notReadyCount > 0 ? "danger" : "success"}>
                {nodesQuery.data.notReadyCount > 0
                  ? translate("k8s-ops-complete.nodeSNotready", { n: nodesQuery.data.notReadyCount })
                  : translate("k8s-ops-complete.allNodesReady")}
              </Badge>
            )}
            <Button size="sm" variant="ghost" className="ml-auto" onClick={nodesQuery.reload} aria-label={translate("k8s-ops-complete.refresh")}>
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
                      {translate("k8s-ops-complete.sealBlackbox")}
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
            <h3 className="font-medium">{translate("k8s-ops-complete.clusterBackupRestoreVerification")}</h3>
            <div className="ml-auto flex items-center gap-2">
              {!readOnly && (
                <>
                  <Input className="h-8 w-32 text-xs" value={verifyNS} onChange={(e) => setVerifyNS(e.target.value)} placeholder="default" />
                  <Button size="sm" disabled={running} onClick={runDrill}>
                    {running ? translate("k8s-ops-complete.verifying") : translate("k8s-ops-complete.runRestoreDrill")}
                  </Button>
                </>
              )}
              <Button size="sm" variant="ghost" onClick={listQuery.reload} aria-label={translate("k8s-ops-complete.refresh")}>
                <RefreshCw className="h-4 w-4" />
              </Button>
            </div>
          </div>
          {listQuery.error && <ErrorNotice error={listQuery.error} onRetry={listQuery.reload} />}
          {(listQuery.data || []).length === 0 ? (
            <p className="rounded-lg border px-3 py-4 text-center text-xs text-muted-foreground">
              {translate("k8s-ops-complete.noBackupVerificationDrills")}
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
            <h3 className="font-medium">{translate("k8s-ops-complete.clusterHandoverEscapeGuide")}</h3>
            <div className="ml-auto flex gap-2">
              <Button size="sm" variant="outline" disabled={loadingHandover} onClick={loadHandover}>
                {loadingHandover ? translate("k8s-ops-complete.generating") : translate("k8s-ops-complete.generateHandover")}
              </Button>
              {handover && (
                <Button size="sm" onClick={downloadHandover}>
                  <Download className="h-3.5 w-3.5" />
                  {translate("k8s-ops-complete.downloadMd")}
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
