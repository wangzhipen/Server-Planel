import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  CheckCircle2,
  CircleDashed,
  Loader2,
  RotateCcw,
  ShieldCheck,
  Sparkles,
} from "lucide-react";
import {
  providerID,
  providerModel,
  selectAIProvider,
  v8Api,
  type V8AIDiagnosticRequest,
} from "@/api/v8";
import { coreApi } from "@/api/core";
import { useAsync } from "@/hooks/use-async";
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
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { statusLabel } from "@/i18n/status";
import {
  AIMessageContent,
  parseStructuredResult,
} from "@/components/ai-message";
import { useHostContextReset } from "@/stores/app-store";
import { formatTimestamp } from "@/lib/formatters";

export type DiagnosticStatus = "collecting" | "analyzing" | "completed";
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
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const { toast } = useToast();
  const hosts = useAsync(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) => requireSuccess(response, t("errors.diagnostic"))),
    [],
    {
      passSignal: true,
      dedupKey: "diagnostic-hosts",
    },
  );
  const hostCapabilities = useAsync(
    (signal) =>
      activeHostId
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("errors.diagnostic")),
            )
        : Promise.resolve(undefined),
    [activeHostId],
    {
      enabled: Boolean(
        activeHostId &&
          hosts.data?.hosts.some((host) => host.id === activeHostId),
      ),
      passSignal: true,
      dedupKey: activeHostId
        ? `diagnostic-capabilities:${activeHostId}`
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === activeHostId,
  );
  const connectionMode = String(
    selectedHost?.connectionMode || "agent",
  ).toLowerCase();
  const agent = hostCapabilities.data?.agent;
  const capabilityReady = Boolean(
    activeHostId &&
    hostCapabilities.data &&
    !hostCapabilities.error &&
    (connectionMode === "direct" || agent?.status === "online") &&
    (connectionMode === "direct" ||
      hasCapability(agent?.capabilities, "monitoring")),
  );
  const hostReady = requestedHostReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: agent?.status,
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
  const providers = useAsync(
    (signal) =>
      v8Api
        .listAIProviders({ signal })
        .then((response) => requireSuccess(response, t("errors.diagnostic"))),
    [],
    { passSignal: true, dedupKey: "diagnostic-providers" },
  );
  const history = useAsync(
    (signal) =>
      coreApi
        .listAudit({ signal })
        .then((response) => requireSuccess(response, t("errors.diagnostic"))),
    [t],
    { passSignal: true, dedupKey: "diagnostic-history" },
  );
  const provider = useMemo(
    () => selectAIProvider(providers.data),
    [providers.data],
  );
  const [question, setQuestion] = useState(t("diagnostic.defaultQuestion"));
  const [status, setStatus] = useState<DiagnosticStatus | null>(null);
  const [sections, setSections] = useState<DiagnosticSections | null>(null);
  const [rawReport, setRawReport] = useState("");
  const [selectedHistory, setSelectedHistory] =
    useState<Record<string, unknown> | null>(null);
  const diagnosticAbortRef = useRef<AbortController | null>(null);
  const structuredReport = useMemo(
    () => parseStructuredResult(rawReport),
    [rawReport],
  );
  const resetDiagnostic = useCallback(() => {
    diagnosticAbortRef.current?.abort();
    diagnosticAbortRef.current = null;
    setStatus(null);
    setSections(null);
    setRawReport("");
    setSelectedHistory(null);
    setQuestion(t("diagnostic.defaultQuestion"));
  }, [t]);
  useHostContextReset(resetDiagnostic);
  useEffect(() => () => diagnosticAbortRef.current?.abort(), []);

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

  async function runDiagnostic(
    overrides: {
      hostId?: string;
      providerId?: string;
      model?: string;
    } = {},
  ) {
    const targetHostId = overrides.hostId || activeHostId;
    const providerId = overrides.providerId || providerID(provider);
    const model = overrides.model || providerModel(provider);
    if (!targetHostId || !providerId || !hostReady) {
      if (!hostReady) {
        toast(
          t("errors.diagnostic"),
          hostReadyMessage || t("core.offlineHint"),
        );
        return;
      }
      toast(
        t("errors.diagnostic"),
        !targetHostId ? t("diagnostic.noHost") : t("diagnostic.noProvider"),
      );
      return;
    }
    const payload: V8AIDiagnosticRequest = {
      kind: "workflow",
      providerId,
      model,
      hostId: targetHostId,
      service: "",
      question,
      reasoning: false,
    };
    setSections(null);
    setRawReport("");
    setStatus("collecting");
    const controller = new AbortController();
    diagnosticAbortRef.current = controller;
    try {
      setStatus("analyzing");
      const result = await v8Api.diagnoseAI(payload, {
        signal: controller.signal,
      });
      if (result.success !== true) throw new Error(t("errors.diagnostic"));
      const report = result.report || t("diagnostic.noReport");
      setRawReport(report);
      setSections(splitDiagnosticReport(report, t));
      setStatus("completed");
      // Refresh the audit-backed history after a successful run so the
      // completed diagnostic is immediately available for review and retry.
      history.reload();
    } catch (error) {
      if (controller.signal.aborted) return;
      setStatus(null);
      toast(t("errors.diagnostic"), errorMessage(error, t));
    } finally {
      if (diagnosticAbortRef.current === controller)
        diagnosticAbortRef.current = null;
    }
  }

  const diagnosticEvents = useMemo(
    () =>
      (history.data?.events || [])
        .filter(
          (event) =>
            String(event.action || "").startsWith("ai.diagnostic.") &&
            (!activeHostId || String(event.hostId || "") === activeHostId),
        )
        .slice(0, 10),
    [activeHostId, history.data?.events],
  );

  function retryHistory(event: Record<string, unknown>) {
    const eventHostId = String(event.hostId || activeHostId || "");
    const eventProviderId = String(event.providerId || "");
    const eventModel = String(event.model || "");
    const availableProvider = (providers.data?.providers || [])
      .concat(providers.data?.managed || [])
      .find((item) => providerID(item) === eventProviderId);
    const targetProviderId =
      availableProvider && eventProviderId
        ? eventProviderId
        : providerID(provider);
    const targetModel =
      availableProvider && eventModel ? eventModel : providerModel(provider);
    setSelectedHistory(event);
    void runDiagnostic({
      hostId: eventHostId,
      providerId: targetProviderId,
      model: targetModel,
    });
  }

  return (
    <div className="space-y-6">
      <div>
        <p className="text-2xl font-semibold tracking-tight">
          {t("diagnostic.title")}
        </p>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("diagnostic.description")}
        </p>
      </div>
      {!hostReady && (
        <HostAvailabilityNotice
          state={availabilityState}
          message={hostReadyMessage || t("core.offlineHint")}
        />
      )}
      {!locked && (
        <label className="block text-sm">
          <span className="font-medium">{t("common.selectHost")}</span>
          <select
            aria-label={t("common.selectHost")}
            value={activeHostId}
            onChange={(event) => setSelectedHostId(event.target.value)}
            className="mt-2 h-10 w-full rounded-md border bg-background px-3"
          >
            <option value="">{t("common.selectHost")}</option>
            {hosts.data?.hosts.map((host) => (
              <option key={host.id} value={host.id}>
                {host.name || host.address}
              </option>
            ))}
          </select>
        </label>
      )}
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle className="flex items-center gap-2">
                <Sparkles className="h-4 w-4 text-primary" />
                {t("diagnostic.assistant")}
              </CardTitle>
              <CardDescription>
                {t("diagnostic.readOnlyDescription")}
              </CardDescription>
            </div>
            <Badge variant={status === "completed" ? "success" : "secondary"}>
              {status ? statusLabel(status, t) : t("status.pending")}
            </Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div className="grid gap-4 md:grid-cols-[1fr_auto] md:items-end">
            <div>
              <label
                htmlFor="diagnostic-question"
                className="text-sm font-medium"
              >
                {t("diagnostic.question")}
              </label>
              <Textarea
                id="diagnostic-question"
                value={question}
                onChange={(event) => setQuestion(event.target.value)}
                className="mt-2 min-h-24"
                disabled={status === "collecting" || status === "analyzing"}
              />
            </div>
            <Button
              onClick={() => void runDiagnostic()}
              disabled={
                !activeHostId ||
                !hostReady ||
                status === "collecting" ||
                status === "analyzing"
              }
            >
              {status === "collecting" || status === "analyzing" ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Sparkles className="h-4 w-4" />
              )}
              {t("diagnostic.start")}
            </Button>
          </div>
        </CardContent>
      </Card>
      <div className="grid gap-4 md:grid-cols-3">
        {(["collecting", "analyzing", "completed"] as DiagnosticStatus[]).map(
          (item) => (
            <StatusStep key={item} status={item} current={status} />
          ),
        )}
      </div>
      {sections && (
        <section className="grid gap-4 lg:grid-cols-3">
          <ReportCard
            title={t("diagnostic.problem")}
            value={sections.problem}
          />
          <ReportCard title={t("diagnostic.cause")} value={sections.cause} />
          <ReportCard
            title={t("diagnostic.recommendation")}
            value={sections.recommendation}
          />
        </section>
      )}
      {rawReport && (
        <Card>
          <CardHeader>
            <CardTitle>{t("diagnostic.originalReport")}</CardTitle>
            <CardDescription>
              {structuredReport
                ? t("ai.structuredResult")
                : t("diagnostic.reportDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <AIMessageContent content={rawReport} />
          </CardContent>
        </Card>
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("diagnostic.history")}</CardTitle>
          <CardDescription>
            {t("diagnostic.historyDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {history.loading ? (
            <Loader2
              aria-label={t("core.loading")}
              className="h-5 w-5 animate-spin"
            />
          ) : history.error ? (
            <p className="text-sm text-muted-foreground">
              {errorMessage(history.error, t)}
            </p>
          ) : (
            <div className="space-y-2">
              {diagnosticEvents.map((event, index) => (
                  <div
                    key={String(event.id || index)}
                    className="space-y-3 rounded-lg border p-3 text-sm"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-medium">
                        {String(event.hostId || activeHostId || "—")} ·{" "}
                        {String(event.action || "ai.diagnostic")}
                      </span>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-xs text-muted-foreground">
                          {formatTimestamp(event.createdAt || event.time)} ·{" "}
                          {String(event.outcome || event.status || "—")}
                        </span>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setSelectedHistory(event)}
                        >
                          {t("diagnostic.selectHistory")}
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={
                            !hostReady ||
                            status === "collecting" ||
                            status === "analyzing"
                          }
                          onClick={() => retryHistory(event)}
                        >
                          <RotateCcw className="h-4 w-4" />
                          {t("diagnostic.retry")}
                        </Button>
                      </div>
                    </div>
                    <div className="grid gap-2 text-xs text-muted-foreground sm:grid-cols-2 lg:grid-cols-4">
                      <span>
                        {t("diagnostic.provider")}:{" "}
                        {String(event.providerId || event.provider || "—")}
                      </span>
                      <span>
                        {t("diagnostic.model")}: {String(event.model || "—")}
                      </span>
                      <span>
                        {t("diagnostic.startedAt")}:{" "}
                        {formatTimestamp(
                          event.startedAt || event.createdAt || "—",
                        )}
                      </span>
                      <span>
                        {t("diagnostic.completedAt")}:{" "}
                        {formatTimestamp(
                          event.completedAt ||
                            event.finishedAt ||
                            event.createdAt ||
                            "—",
                        )}
                      </span>
                    </div>
                  </div>
                ))}
              {selectedHistory && (
                <div className="rounded-lg bg-muted/40 p-3 text-xs">
                  <p className="font-medium">{t("diagnostic.historyDetails")}</p>
                  <p className="mt-1 whitespace-pre-wrap text-muted-foreground">
                    {String(
                      selectedHistory.message || t("diagnostic.noDetails"),
                    )}
                  </p>
                </div>
              )}
              {!diagnosticEvents.length && (
                <p className="text-sm text-muted-foreground">
                  {t("diagnostic.noHistory")}
                </p>
              )}
            </div>
          )}
        </CardContent>
      </Card>
      <Card className="border-emerald-200 bg-emerald-50/70 dark:border-emerald-900 dark:bg-emerald-950/20">
        <CardContent className="flex gap-3 pt-5 text-sm text-emerald-800 dark:text-emerald-200">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{t("diagnostic.securityNote")}</span>
        </CardContent>
      </Card>
    </div>
  );
}

function StatusStep({
  status,
  current,
}: {
  status: DiagnosticStatus;
  current: DiagnosticStatus | null;
}) {
  const { t } = useI18n();
  const labels: Record<DiagnosticStatus, string> = {
    collecting: t("diagnostic.collecting"),
    analyzing: t("diagnostic.analyzing"),
    completed: t("diagnostic.completed"),
  };
  const done =
    current === "completed" ||
    (current === "analyzing" && status === "collecting");
  const active = current === status;
  const Icon = done ? CheckCircle2 : CircleDashed;
  return (
    <Card className={active ? "border-primary" : ""}>
      <CardContent className="flex items-center gap-3 pt-5">
        <Icon
          className={
            done
              ? "h-4 w-4 text-emerald-600"
              : active
                ? "h-4 w-4 animate-pulse text-primary"
                : "h-4 w-4 text-muted-foreground"
          }
        />
        <span className="text-sm font-medium">{labels[status]}</span>
      </CardContent>
    </Card>
  );
}

function ReportCard({ title, value }: { title: string; value: string }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-sm">{title}</CardTitle>
      </CardHeader>
      <CardContent>
        <p className="whitespace-pre-wrap text-sm leading-6 text-muted-foreground">
          {value || t("common.noData")}
        </p>
      </CardContent>
    </Card>
  );
}
