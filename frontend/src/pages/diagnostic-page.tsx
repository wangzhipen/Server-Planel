import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  CheckCircle2,
  Database,
  Gauge,
  Globe2,
  Loader2,
  MessageSquareText,
  Network,
  RotateCcw,
  ScrollText,
  ShieldCheck,
  Sparkles,
  Square,
  Stethoscope,
  XCircle,
} from "lucide-react";
import {
  providerID,
  providerModel,
  selectAIProvider,
  v8Api,
  type V8AIDiagnosticRequest,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { createTranslator, useI18n, type Translator } from "@/i18n";
import { errorMessage } from "@/errors";
import { hasCapabilityMatrix } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { AIMessageContent } from "@/components/ai-message";
import { readSSEStream } from "@/lib/sse";
import { cn } from "@/lib/utils";
import { toolLabel } from "@/pages/ai-assistant-page";
import { useHostContextReset } from "@/stores/app-store";
import { formatTimestamp } from "@/lib/formatters";

export interface DiagnosticSections {
  problem: string;
  cause: string;
  recommendation: string;
}

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function splitDiagnosticReport(
  report: string,
  t: Translator = createTranslator(),
): DiagnosticSections {
  const sections: DiagnosticSections = {
    problem: "",
    cause: "",
    recommendation: "",
  };
  let current: keyof DiagnosticSections | "" = "";
  for (const rawLine of report.split(/\r?\n/)) {
    const line = rawLine.trim();
    const heading = line
      .replace(/^#+\s*/, "")
      .replace(/[：:]$/, "")
      .toLowerCase();
    if (["problem", "问题", "当前状态", "status"].includes(heading))
      current = "problem";
    else if (["cause", "原因", "可能原因", "排查方向"].includes(heading))
      current = "cause";
    else if (
      ["recommendation", "建议", "优化建议", "建议处理方案"].includes(heading)
    )
      current = "recommendation";
    else if (current && line)
      sections[current] += (sections[current] ? "\n" : "") + line;
  }
  if (!sections.problem && report.trim()) sections.problem = report.trim();
  if (!sections.cause) sections.cause = t("diagnostic.fallbackCause");
  if (!sections.recommendation)
    sections.recommendation = t("diagnostic.fallbackRecommendation");
  return sections;
}

type DiagnosticKind = "host" | "performance" | "network" | "security" | "website" | "database" | "logs" | "workflow";
type StepState = { name: string; status: string };

const kinds: Array<{ id: DiagnosticKind; icon: typeof Sparkles; zh: string; en: string; hintZh: string; hintEn: string; target?: "service" | "domain" | "optional" }> = [
  { id: "host", icon: Stethoscope, zh: "全面体检", en: "Full check-up", hintZh: "CPU、内存、磁盘、进程、服务、网络、错误日志", hintEn: "CPU, memory, disk, processes, services, network, errors" },
  { id: "performance", icon: Gauge, zh: "性能分析", en: "Performance", hintZh: "找出瓶颈、主要占用者与开始变慢的时间", hintEn: "Find the bottleneck, top consumers and when it started" },
  { id: "network", icon: Network, zh: "网络连通", en: "Network", hintZh: "端口、连接、DNS、丢包、外部可达性", hintEn: "Ports, connections, DNS, packet loss, reachability", target: "optional" },
  { id: "security", icon: ShieldCheck, zh: "安全检查", en: "Security", hintZh: "安全评分、未处理事件、登录与补丁", hintEn: "Score, open events, logins and patches" },
  { id: "website", icon: Globe2, zh: "网站可用性", en: "Website", hintZh: "从外部拨测并定位 DNS/证书/服务问题", hintEn: "Probe from outside; locate DNS, TLS or service faults", target: "domain" },
  { id: "database", icon: Database, zh: "数据库", en: "Database", hintZh: "数据库服务、慢查询、空间与备份", hintEn: "Database service, slow queries, space and backups", target: "optional" },
  { id: "logs", icon: ScrollText, zh: "服务日志", en: "Service logs", hintZh: "分析指定服务的错误与异常模式", hintEn: "Errors and patterns in one service's logs", target: "service" },
  { id: "workflow", icon: MessageSquareText, zh: "自由提问", en: "Ask anything", hintZh: "描述现象，由 AI 决定查什么", hintEn: "Describe the symptom; the AI decides what to check" },
];

export function DiagnosticPage({
  hostId: preferredHostId,
  locked = false,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: {
  hostId?: string;
  locked?: boolean;
  hostReady?: boolean;
  hostReadyMessage?: string;
} = {}) {
  const { t, tx } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const { toast } = useToast();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }).then((response) => requireSuccess(response, t("errors.diagnostic"))), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostCapabilities = useV8Query(
    (signal) => (activeHostId ? v8Api.getHostCapabilities(activeHostId, { signal }).then((response) => requireSuccess(response, t("errors.diagnostic"))) : Promise.resolve(undefined)),
    [activeHostId],
    { enabled: Boolean(activeHostId && hosts.data?.hosts.some((host) => host.id === activeHostId)), passSignal: true, dedupKey: activeHostId ? `host-capabilities:${activeHostId}` : undefined, cacheTtlMs: 5000 },
  );
  const selectedHost = hosts.data?.hosts.find((host) => host.id === activeHostId);
  const connectionMode = String(selectedHost?.connectionMode || "agent").toLowerCase();
  const capabilityReady = Boolean(activeHostId && hostCapabilities.data && !hostCapabilities.error && hasCapabilityMatrix(hostCapabilities.data.capabilityMatrix, "monitoring"));
  const hostReady = requestedHostReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: hostCapabilities.data?.agent.status,
    capabilityReady,
    capabilityKnown: Boolean(hostCapabilities.data && !hostCapabilities.error),
  });
  const hostReadyMessage =
    requestedHostReadyMessage ||
    (hostCapabilities.loading
      ? t("core.loading")
      : hostCapabilities.error
        ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "monitoring", connectionMode }) || errorMessage(hostCapabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "monitoring", connectionMode }));
  const providers = useV8Query((signal) => v8Api.listAIProviders({ signal }).then((response) => requireSuccess(response, t("errors.diagnostic"))), [], { passSignal: true, dedupKey: "diagnostic-providers" });
  const history = useV8Query((signal) => v8Api.listAudit({ signal }).then((response) => requireSuccess(response, t("errors.diagnostic"))), [t], { passSignal: true, dedupKey: "diagnostic-history" });
  const provider = useMemo(() => selectAIProvider(providers.data), [providers.data]);
  const [kind, setKind] = useState<DiagnosticKind>("host");
  const [target, setTarget] = useState("");
  const [question, setQuestion] = useState("");
  const [deep, setDeep] = useState(false);
  const [running, setRunning] = useState(false);
  const [report, setReport] = useState("");
  const [steps, setSteps] = useState<StepState[]>([]);
  const [stage, setStage] = useState("");
  const [startedAt, setStartedAt] = useState(0);
  const [finishedAt, setFinishedAt] = useState(0);
  const [failure, setFailure] = useState("");
  const abortRef = useRef<AbortController | null>(null);
  const meta = kinds.find((item) => item.id === kind) || kinds[0];
  const reset = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setRunning(false);
    setReport("");
    setSteps([]);
    setStage("");
    setFailure("");
  }, []);
  useHostContextReset(reset);
  useEffect(() => () => abortRef.current?.abort(), []);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

  const needsTarget = meta.target === "service" || meta.target === "domain";
  async function run(overrides: { providerId?: string; model?: string } = {}) {
    const providerId = overrides.providerId || providerID(provider);
    const model = overrides.model || providerModel(provider);
    if (!activeHostId || !hostReady) {
      toast(t("errors.diagnostic"), !activeHostId ? t("diagnostic.noHost") : hostReadyMessage || t("core.offlineHint"));
      return;
    }
    if (!providerId) {
      toast(t("errors.diagnostic"), t("diagnostic.noProvider"));
      return;
    }
    if (needsTarget && !target.trim()) {
      toast(t("errors.diagnostic"), meta.target === "domain" ? tx("请填写要检查的网址或域名", "Enter the site or domain to check") : tx("请填写服务名", "Enter a service name"));
      return;
    }
    if (kind === "workflow" && !question.trim()) {
      toast(t("errors.diagnostic"), tx("请描述你遇到的问题", "Describe the problem"));
      return;
    }
    const payload: V8AIDiagnosticRequest = { kind, providerId, model, hostId: activeHostId, service: target.trim(), question: question.trim(), reasoning: deep };
    reset();
    const controller = new AbortController();
    abortRef.current = controller;
    setRunning(true);
    setStartedAt(Date.now());
    setFinishedAt(0);
    setStage("accepted");
    let text = "";
    try {
      const response = await v8Api.diagnoseAIStream(payload, { signal: controller.signal });
      await readSSEStream(response, (message) => {
        if (!message.data.trim()) return;
        let event: Record<string, unknown>;
        try {
          event = JSON.parse(message.data) as Record<string, unknown>;
        } catch {
          return;
        }
        const type = String(event.type || "");
        if (type === "error") throw new Error(String(event.message || t("errors.diagnostic")));
        if (type === "delta" && typeof event.content === "string") {
          text += event.content;
          setReport(text);
          setStage("generating");
        } else if (type === "status" && typeof event.status === "string") {
          if (!["completed", "done"].includes(event.status)) setStage(event.status);
        } else if (type === "tool.started" && typeof event.toolName === "string") {
          const name = event.toolName;
          setSteps((current) => [...current, { name, status: "running" }]);
        } else if (type === "tool_result" && typeof event.toolName === "string") {
          const name = event.toolName;
          const status = String(event.status || "success");
          setSteps((current) => {
            const index = current.map((step) => step.name).lastIndexOf(name);
            if (index < 0) return [...current, { name, status }];
            const next = [...current];
            next[index] = { name, status };
            return next;
          });
        }
      });
      if (!text.trim()) throw new Error(t("diagnostic.noReport"));
      history.reload();
    } catch (error) {
      if (!controller.signal.aborted) {
        setFailure(errorMessage(error, t));
        toast(t("errors.diagnostic"), errorMessage(error, t));
      }
    } finally {
      setRunning(false);
      setFinishedAt(Date.now());
      setStage("");
      if (abortRef.current === controller) abortRef.current = null;
    }
  }

  const diagnosticEvents = useMemo(
    () => (history.data?.events || []).filter((event) => String(event.action || "").startsWith("ai.diagnostic.") && (!activeHostId || String(event.hostId || "") === activeHostId)).slice(0, 10),
    [activeHostId, history.data?.events],
  );
  const stageLabel: Record<string, string> = {
    accepted: tx("已提交", "Submitted"),
    collecting_context: tx("准备上下文", "Preparing context"),
    provider_request: tx("请求模型", "Asking the model"),
    provider_connect: tx("连接模型", "Connecting"),
    reasoning: tx("模型思考中", "Thinking"),
    tool_running: tx("调用工具收集证据", "Collecting evidence"),
    tool_execute: tx("调用工具收集证据", "Collecting evidence"),
    generating: tx("生成报告", "Writing the report"),
  };
  const elapsed = startedAt ? Math.round(((finishedAt || Date.now()) - startedAt) / 1000) : 0;

  return (
    <div className="space-y-6">
      <div>
        <p className="text-2xl font-semibold tracking-tight">{t("diagnostic.title")}</p>
        <p className="mt-1 text-sm text-muted-foreground">{tx("选择诊断类型，AI 会用只读工具收集真实数据并实时输出分析过程与报告。", "Pick a diagnosis; the AI gathers real data with read-only tools and streams its findings.")}</p>
      </div>
      {!hostReady && <HostAvailabilityNotice state={availabilityState} message={hostReadyMessage || t("core.offlineHint")} />}
      {!locked && (
        <label className="block text-sm">
          <span className="font-medium">{t("common.selectHost")}</span>
          <select aria-label={t("common.selectHost")} value={activeHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="mt-2 h-10 w-full rounded-md border bg-background px-3">
            <option value="">{t("common.selectHost")}</option>
            {hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
          </select>
        </label>
      )}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" />{t("diagnostic.assistant")}</CardTitle>
          <CardDescription>{t("diagnostic.readOnlyDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
            {kinds.map((item) => {
              const Icon = item.icon;
              return (
                <button key={item.id} type="button" disabled={running} onClick={() => { setKind(item.id); setTarget(""); }} className={cn("rounded-xl border p-3 text-left transition", kind === item.id ? "border-primary/60 bg-primary/5 ring-2 ring-primary/10" : "hover:border-primary/30 hover:bg-muted/40")}>
                  <span className="flex items-center gap-2 text-sm font-medium"><Icon className="h-4 w-4 text-primary" />{tx(item.zh, item.en)}</span>
                  <span className="mt-1 block text-xs text-muted-foreground">{tx(item.hintZh, item.hintEn)}</span>
                </button>
              );
            })}
          </div>
          {meta.target && (
            <input value={target} onChange={(event) => setTarget(event.target.value)} disabled={running} className="h-10 w-full rounded-md border bg-background px-3 text-sm"
              placeholder={meta.target === "domain" ? tx("网址或域名，例如 https://example.com", "Site or domain, e.g. https://example.com") : meta.target === "service" ? tx("服务名，例如 nginx、mysqld", "Service name, e.g. nginx, mysqld") : kind === "network" ? tx("可选：要验证的目标地址，例如 api.example.com:443", "Optional: a target to verify, e.g. api.example.com:443") : tx("可选：重点关注的数据库或现象", "Optional: database or symptom to focus on")} />
          )}
          <Textarea value={question} onChange={(event) => setQuestion(event.target.value)} disabled={running} className="min-h-20" placeholder={kind === "workflow" ? tx("描述现象，例如：今天上午 10 点后网站经常 502", "Describe the symptom, e.g. the site returns 502 since 10am") : tx("可选：补充说明或你最关心的问题", "Optional: extra context or what matters most")} />
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={deep} onChange={(event) => setDeep(event.target.checked)} disabled={running} />{tx("深度分析（更慢，推理更充分）", "Deep analysis (slower, more thorough)")}</label>
            <div className="ml-auto flex gap-2">
              {running && <Button variant="outline" onClick={() => abortRef.current?.abort()}><Square className="h-3.5 w-3.5 fill-current" />{tx("停止", "Stop")}</Button>}
              <Button onClick={() => void run()} disabled={!activeHostId || !hostReady || running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Sparkles className="h-4 w-4" />}{t("diagnostic.start")}</Button>
            </div>
          </div>
        </CardContent>
      </Card>
      {(running || report || steps.length > 0 || failure) && (
        <Card>
          <CardHeader className="pb-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <CardTitle className="flex items-center gap-2 text-base">{running ? <Loader2 className="h-4 w-4 animate-spin text-primary" /> : failure ? <XCircle className="h-4 w-4 text-destructive" /> : <CheckCircle2 className="h-4 w-4 text-emerald-600" />}{tx(meta.zh, meta.en)} · {selectedHost?.name || activeHostId}</CardTitle>
              <span className="text-xs text-muted-foreground">{running ? stageLabel[stage] || tx("进行中", "Working") : failure ? tx("未完成", "Not finished") : tx("已完成", "Done")} · {elapsed}s</span>
            </div>
            {steps.length > 0 && (
              <div className="flex flex-wrap gap-1.5 pt-2">
                {steps.map((step, index) => (
                  <Badge key={index} variant={step.status === "running" ? "secondary" : step.status === "failed" ? "danger" : "success"} className="gap-1">
                    {step.status === "running" ? <Loader2 className="h-3 w-3 animate-spin" /> : step.status === "failed" ? <XCircle className="h-3 w-3" /> : <CheckCircle2 className="h-3 w-3" />}
                    {toolLabel(step.name, tx)}
                  </Badge>
                ))}
              </div>
            )}
          </CardHeader>
          <CardContent>
            {failure && <p className="mb-3 rounded-lg bg-destructive/10 p-2 text-sm text-destructive">{failure}</p>}
            {report ? <AIMessageContent content={report} /> : running ? <p className="text-sm text-muted-foreground">{tx("正在收集证据，报告会在这里实时出现…", "Collecting evidence; the report will appear here as it is written…")}</p> : null}
          </CardContent>
        </Card>
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("diagnostic.history")}</CardTitle>
          <CardDescription>{t("diagnostic.historyDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          {history.loading ? <Loader2 aria-label={t("core.loading")} className="h-5 w-5 animate-spin" /> : history.error ? <p className="text-sm text-muted-foreground">{errorMessage(history.error, t)}</p> : (
            <div className="space-y-2">
              {diagnosticEvents.map((event, index) => {
                const eventKind = String(event.action || "").replace("ai.diagnostic.", "") as DiagnosticKind;
                const known = kinds.find((item) => item.id === eventKind);
                return (
                  <div key={String(event.id || index)} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm">
                    <span className="font-medium">{known ? tx(known.zh, known.en) : String(event.action || "")}<span className="ml-2 text-xs font-normal text-muted-foreground">{String(event.model || "")}</span></span>
                    <span className="flex items-center gap-2 text-xs text-muted-foreground">
                      {formatTimestamp(event.createdAt || event.time)} · <Badge variant={String(event.outcome) === "success" ? "success" : "danger"}>{String(event.outcome || "—")}</Badge>
                      {known && <Button size="sm" variant="outline" disabled={!hostReady || running} onClick={() => { setKind(known.id); window.scrollTo({ top: 0, behavior: "smooth" }); }}><RotateCcw className="h-3.5 w-3.5" />{tx("再诊断", "Run again")}</Button>}
                    </span>
                  </div>
                );
              })}
              {!diagnosticEvents.length && <p className="text-sm text-muted-foreground">{t("diagnostic.noHistory")}</p>}
            </div>
          )}
        </CardContent>
      </Card>
      <Card className="border-emerald-200 bg-emerald-50/70 dark:border-emerald-900 dark:bg-emerald-950/20">
        <CardContent className="flex gap-3 pt-5 text-sm text-emerald-800 dark:text-emerald-200">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{tx("诊断只使用只读工具：不会重启服务、修改配置或执行会改变主机的命令；消耗的 token 计入 AI 月度用量。", "Diagnostics use read-only tools only: nothing is restarted, changed or run that alters the host. Tokens count toward the monthly AI usage.")}</span>
        </CardContent>
      </Card>
    </div>
  );
}
