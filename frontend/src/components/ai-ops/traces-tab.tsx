// Traces: what the assistant did, stage by stage.
import { LoadingState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { RefreshCw, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { LoadFailed } from "@/components/load-failed";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { field } from "@/components/ai-ops/shared";
import "@/i18n/pages/traces-tab";

type TraceStage = { stage: string; elapsedMs: number; detail?: string; requestBytes?: number; toolSchemaBytes?: number };

type Trace = { requestId: string; conversationId?: string; providerId?: string; model?: string; mode?: string; startedAt: string; outcome: string; detail?: string; totalMs: number; thinkingMs: number; toolMs: number; providerWaitMs: number; rounds: number; tools: number; retries: number; stages?: TraceStage[] };

export const stageNames: Record<string, [string, string]> = {
  provider_retry: ["模型出错，重试", "Model error; retried"], provider_images_refused: ["模型不接受图片，去掉图片后重发", "Model refused pictures; resent without them"], provider_paused: ["模型服务不可用，暂停后重试", "Model service down; paused before retrying"], provider_context_too_long: ["请求超出上下文长度，精简后重发", "Request too long; trimmed and resent"], provider_stream_dropped: ["回答中途断开，接着重试", "Answer broke off; asked again"], context_compacting: ["整理上下文（较早步骤写成工作摘要）", "Compacting context (earlier steps summarized)"], context_summary_failed: ["工作摘要失败，改为截短", "Work summary failed; trimmed instead"], provider_transport_failed: ["网络连接失败", "Network failed"], provider_unknown_tool: ["模型调用了不存在的工具，已纠正重试", "Unknown tool called; corrected and retried"],
  tools_listed: ["列出可用工具", "Tools listed"], platform_context: ["读取面板概况", "Panel context"], history_ready: ["对话历史就绪", "History ready"],
  tool_read_merged: ["已合并同批读取", "Duplicate read merged"], tool_repeat_warning: ["重复调用未获得新信息", "Repeated call gave no new information"], tool_repeat_stopped: ["已停止重复调用", "Repeated calls stopped"],
  accepted: ["已接收", "Accepted"], context_prepare: ["准备上下文", "Preparing context"], memory_loading: ["读取记忆", "Loading memory"], provider_resolving: ["选择模型", "Selecting model"], light_model: ["改用轻量模型", "Light model"], collecting_context: ["收集面板数据", "Collecting panel data"], context_ready: ["上下文就绪", "Context ready"], capability_check: ["检查能力", "Checking capabilities"], tools_running: ["准备工具", "Preparing tools"],
  provider_request: ["请求模型", "Model request"], provider_connect: ["等待模型响应", "Waiting for the model"], provider_pool_wait: ["获取连接", "Acquiring connection"], provider_connection_reused: ["复用连接", "Connection reused"], provider_connection_ready: ["连接就绪", "Connection ready"], provider_dns_done: ["解析完成", "DNS completed"], provider_tcp_start: ["TCP连接", "TCP connect"], provider_tcp_done: ["TCP就绪", "TCP ready"], provider_tcp_failed: ["TCP失败", "TCP failed"], provider_tls_done: ["TLS就绪", "TLS ready"], provider_tls_failed: ["TLS失败", "TLS failed"], provider_request_sent: ["请求已发送", "Request sent"], provider_write_failed: ["发送失败", "Write failed"], provider_transport_retry: ["连接重试", "Transport retry"], provider_payload: ["请求大小", "Request size"], provider_dns: ["解析域名", "DNS"], provider_tls: ["TLS 握手", "TLS"], provider_ttfb: ["模型首包", "First byte"], provider_first_byte: ["模型已响应", "Model responded"], reasoning: ["开始思考", "Thinking"], first_delta: ["开始输出", "Writing"], provider_first_token: ["首个字", "First token"],
  tool_preparing: ["准备调用工具", "Preparing tool call"], tool_running: ["调用工具", "Tool call"], tool_plan: ["规划工具", "Planning tool"], tool_execute: ["执行工具", "Running tool"], verify: ["校验结果", "Verifying"],
  provider_cut_off: ["输出被截断，重试", "Cut off; retried"], provider_bad_turn: ["回复损坏，重试", "Bad reply; retried"], provider_empty_turn: ["只有思考，重试", "Reasoning only; retried"], provider_fallback: ["切换备用模型", "Backup model"], rounds_exhausted: ["工具轮次用完", "Tool rounds used up"],
  partial_save_failed: ["未完成的回复保存失败", "Partial response could not be saved"],
  summary_degraded: ["摘要更新失败", "Summary update failed"], summary_failed: ["模型摘要失败", "Model summary failed"], memory_degraded: ["记忆不可用", "Memory unavailable"], completed: ["完成", "Completed"], done: ["结束", "Done"], error: ["出错", "Error"], failed: ["失败", "Failed"], canceled: ["已取消", "Canceled"],
};

const badStages = ["partial_save_failed", "error", "failed", "provider_cut_off", "provider_bad_turn", "provider_empty_turn", "provider_unknown_tool", "provider_transport_failed", "summary_degraded", "summary_failed"];

/** A trace step's name; "provider_http_429" reads as the model's HTTP status. */
export function stageLabel(stage: string): [string, string] | undefined {
  const known = stageNames[stage];
  if (known) return known;
  const status = /^provider_http_(\d{3})$/.exec(stage);
  const http: [string, string] = ["模型返回 HTTP {code}", "Model returned HTTP {code}"];
  return status ? [http[0].replace("{code}", status[1]), http[1].replace("{code}", status[1])] : undefined;
}

function seconds(ms: number) {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

/** Where an AI request's time went, and why it failed, by its request ID. */
export function TracesTab({ initialQuery = "" }: { initialQuery?: string }) {
  const { t, tx } = useI18n();
  const [query, setQuery] = useState(initialQuery);
  const [search, setSearch] = useState(initialQuery);
  const [selected, setSelected] = useState<string>("");
  const traces = useV8Query(`ai-traces:${search}`, () => v8Api.call<{ traces: Trace[] }>("GET", `/api/v8/ai/traces?limit=100${search ? `&q=${encodeURIComponent(search)}` : ""}`), [search], { retry: 0 });
  const rows = traces.data?.traces || [];
  useEffect(() => {
    if (!selected && rows[0]) setSelected(rows[0].requestId);
  }, [rows, selected]);
  const detail = useV8Query(`ai-trace:${selected}`, () => (selected ? v8Api.call<{ trace: Trace }>("GET", `/api/v8/ai/traces/${encodeURIComponent(selected)}`) : Promise.resolve(undefined)), [selected], { enabled: Boolean(selected), retry: 0 });
  const trace = detail.data?.trace;
  function run() {
    setSelected("");
    setSearch(query.trim());
    traces.reload();
  }
  const outcomeBadge = (outcome: string) => <Badge variant={outcome === "success" ? "success" : outcome === "failed" ? "danger" : "secondary"}>{outcome === "success" ? t("tracesTab.ok") : outcome === "failed" ? t("tracesTab.failed") : outcome === "canceled" ? t("tracesTab.canceled") : t("tracesTab.running")}</Badge>;
  const bar = (item: Trace) => {
    const total = Math.max(1, item.totalMs);
    const parts: Array<[number, string, string]> = [[item.thinkingMs, "bg-violet-500/70", t("tracesTab.thinking")], [item.toolMs, "bg-amber-500/70", t("tracesTab.tools")], [item.providerWaitMs, "bg-sky-500/70", t("tracesTab.waiting")]];
    return (
      <span className="mt-1 flex h-1.5 overflow-hidden rounded-full bg-muted" title={parts.map(([ms, , label]) => `${label} ${seconds(ms)}`).join(" · ")}>
        {parts.map(([ms, color, label]) => <span key={label} className={color} style={{ width: `${Math.min(100, (ms / total) * 100)}%` }} />)}
      </span>
    );
  };
  const figures: Array<[string, string]> = trace ? [[t("tracesTab.total"), seconds(trace.totalMs)], [t("tracesTab.thinking"), seconds(trace.thinkingMs)], [t("tracesTab.tools2"), seconds(trace.toolMs)], [t("tracesTab.waiting"), seconds(trace.providerWaitMs)], [t("tracesTab.modelRounds"), String(trace.rounds)], [t("tracesTab.toolCalls"), String(trace.tools)], [t("tracesTab.retries"), String(trace.retries)]] : [];
  return (
    <div className="grid min-h-[420px] gap-3 md:grid-cols-[300px_1fr]">
      <div className="flex min-h-0 flex-col gap-2">
        <div className="flex gap-1">
          <label className="relative flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input className={`w-auto ${cn(field, "w-full pl-8 font-mono text-xs")}`} placeholder={t("tracesTab.requestIdThe8")} value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") run(); }} />
          </label>
          <Button size="icon" variant="ghost" className="h-9 w-9" onClick={run} aria-label={t("tracesTab.search")}><RefreshCw className="h-3.5 w-3.5" /></Button>
        </div>
        <p className="text-micro text-muted-foreground"><span className="mr-1 inline-block h-2 w-2 rounded-full bg-violet-500/70" />{t("tracesTab.thinking")}<span className="mx-1 ml-3 inline-block h-2 w-2 rounded-full bg-amber-500/70" />{t("tracesTab.tools")}<span className="mx-1 ml-3 inline-block h-2 w-2 rounded-full bg-sky-500/70" />{t("tracesTab.waitingForTheModel")}</p>
        <div className="max-h-[480px] space-y-1 overflow-y-auto">
          {traces.loading && !rows.length ? <LoadingState className="py-4" /> : null}
          {traces.error && !rows.length ? <LoadFailed error={traces.error} onRetry={traces.reload} /> : null}
          {!traces.loading && !traces.error && !rows.length ? <p className="p-2 text-xs text-muted-foreground">{search ? t("tracesTab.notFoundTheLast") : t("tracesTab.noRequestsYet")}</p> : null}
          {rows.map((item) => (
            <PlainButton key={item.requestId} type="button" onClick={() => setSelected(item.requestId)} className={cn("w-full rounded-lg border px-2.5 py-2 text-left text-xs transition", selected === item.requestId ? "border-primary/50 bg-primary/5" : "border-transparent hover:bg-muted")}>
              <span className="flex items-center gap-1.5">{outcomeBadge(item.outcome)}<code className="font-mono">{item.requestId.slice(0, 8)}</code><span className="ml-auto tabular-nums text-muted-foreground">{seconds(item.totalMs)}</span></span>
              <span className="mt-1 block truncate text-muted-foreground">{formatTimestamp(item.startedAt)}{item.model ? ` · ${item.model}` : ""}{item.tools ? ` · ${t("tracesTab.tools3", { n: item.tools }).replace(/^1 tools$/, "1 tool")}` : ""}</span>
              {item.detail && <span className="mt-0.5 block truncate text-destructive">{item.detail}</span>}
              {bar(item)}
            </PlainButton>
          ))}
        </div>
      </div>
      <div className="min-w-0 rounded-xl border p-4">
        {!trace && detail.error ? <LoadFailed error={detail.error} onRetry={detail.reload} /> : !trace ? <p className="text-sm text-muted-foreground">{detail.loading ? t("tracesTab.loading") : t("tracesTab.pickARequest")}</p> : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              {outcomeBadge(trace.outcome)}
              <code className="font-mono text-xs">{trace.requestId}</code>
              <span className="text-xs text-muted-foreground">{formatTimestamp(trace.startedAt)}{trace.model ? ` · ${trace.model}` : ""}{trace.mode ? ` · ${trace.mode}` : ""}</span>
            </div>
            {trace.detail && <p className="rounded-lg bg-destructive/10 p-2 text-sm text-destructive">{t("tracesTab.reason")}{trace.detail}</p>}
            <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
              {figures.map(([label, value]) => (
                <div key={label} className="rounded-lg border px-2.5 py-1.5"><p className="text-muted-foreground">{label}</p><p className="font-medium tabular-nums">{value}</p></div>
              ))}
            </div>
            {trace.thinkingMs > trace.toolMs * 3 && trace.thinkingMs > 15000 && <p className="text-xs text-muted-foreground">{t("tracesTab.mostOfThisRequest")}</p>}
            <ol className="max-h-[360px] space-y-0.5 overflow-y-auto border-l pl-3 text-xs">
              {(trace.stages || []).map((stage, index) => {
                const name = stageLabel(stage.stage);
                const bad = badStages.includes(stage.stage);
                return (
                  <li key={index} className="relative flex gap-2">
                    <span className={cn("absolute -left-[17px] top-1.5 h-2 w-2 rounded-full", bad ? "bg-destructive" : "bg-primary/60")} />
                    <span className="w-14 shrink-0 tabular-nums text-muted-foreground">{seconds(stage.elapsedMs)}</span>
                    <span className={cn("min-w-0", bad && "text-destructive")}>{name ? tx(name[0], name[1]) : stage.stage}{stage.detail ? ` — ${stage.detail}` : ""}{stage.requestBytes ? ` · ${t("tracesTab.requestKb", { n: (stage.requestBytes / 1024).toFixed(1) })}` : ""}{stage.toolSchemaBytes ? ` · ${t("tracesTab.toolSchemasKb", { n: (stage.toolSchemaBytes / 1024).toFixed(1) })}` : ""}</span>
                  </li>
                );
              })}
            </ol>
          </div>
        )}
      </div>
    </div>
  );
}
