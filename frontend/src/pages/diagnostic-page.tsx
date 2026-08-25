import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, CircleDashed, Loader2, ShieldCheck, Sparkles } from "lucide-react";
import { v8Api, type V8AIDiagnosticRequest } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";

export type DiagnosticStatus = "collecting" | "analyzing" | "completed";
export interface DiagnosticSections { problem: string; cause: string; recommendation: string }

export function splitDiagnosticReport(report: string): DiagnosticSections {
  const sections: DiagnosticSections = { problem: "", cause: "", recommendation: "" };
  let current: keyof DiagnosticSections | "" = "";
  for (const rawLine of report.split(/\r?\n/)) {
    const line = rawLine.trim();
    const heading = line.replace(/^#+\s*/, "").replace(/[：:]$/, "").toLowerCase();
    if (["problem", "问题", "当前状态", "status"].includes(heading)) current = "problem";
    else if (["cause", "原因", "可能原因", "排查方向"].includes(heading)) current = "cause";
    else if (["recommendation", "建议", "优化建议", "建议处理方案"].includes(heading)) current = "recommendation";
    else if (current && line) sections[current] += (sections[current] ? "\n" : "") + line;
  }
  if (!sections.problem && report.trim()) sections.problem = report.trim();
  if (!sections.cause) sections.cause = "AI 报告未单独返回原因段落，请结合原始报告继续排查。";
  if (!sections.recommendation) sections.recommendation = "保持只读观察，按报告中的排查方向逐项确认。";
  return sections;
}

export function DiagnosticPage() {
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const { toast } = useToast();
  const hosts = useAsync(v8Api.listHosts, []);
  const providers = useAsync(v8Api.listAIProviders, []);
  const provider = useMemo(() => providers.data?.providers?.[0] as Record<string, unknown> | undefined, [providers.data]);
  const [question, setQuestion] = useState("服务器 CPU 高，请检查当前主机状态并给出只读诊断。");
  const [status, setStatus] = useState<DiagnosticStatus | null>(null);
  const [sections, setSections] = useState<DiagnosticSections | null>(null);
  const [rawReport, setRawReport] = useState("");

  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id);
  }, [hosts.data, selectedHostId, setSelectedHostId]);

  async function runDiagnostic() {
    const providerId = String(provider?.id || provider?.ID || "");
    if (!selectedHostId || !providerId) {
      toast("无法开始诊断", !selectedHostId ? "请先在主机页面选择 Host。" : "请先配置 AI Provider。");
      return;
    }
    const payload: V8AIDiagnosticRequest = { kind: "workflow", providerId, model: String(provider?.model || ""), hostId: selectedHostId, service: "", question, reasoning: false };
    setSections(null);
    setRawReport("");
    setStatus("collecting");
    try {
      await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      setStatus("analyzing");
      const result = await v8Api.diagnoseAI(payload);
      const report = result.report || "AI 未返回诊断报告。";
      setRawReport(report);
      setSections(splitDiagnosticReport(report));
      setStatus("completed");
    } catch (error) {
      setStatus(null);
      toast("诊断失败", error instanceof Error ? error.message : "AI 诊断请求失败");
    }
  }

  return (
    <div className="space-y-6">
      <div><p className="text-2xl font-semibold tracking-tight">Diagnostic Task</p><p className="mt-1 text-sm text-muted-foreground">通过现有 AI Service → MCP 只读工具 → Agent Context 获取真实诊断。</p></div>
      <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" />运维诊断助手</CardTitle><CardDescription>默认只读，不会自动执行危险命令。</CardDescription></div><Badge variant={status === "completed" ? "success" : "secondary"}>{status || "待开始"}</Badge></div></CardHeader><CardContent><div className="grid gap-4 md:grid-cols-[1fr_auto] md:items-end"><div><label htmlFor="diagnostic-question" className="text-sm font-medium">问题</label><Textarea id="diagnostic-question" value={question} onChange={(event) => setQuestion(event.target.value)} className="mt-2 min-h-24" disabled={status === "collecting" || status === "analyzing"} /></div><Button onClick={runDiagnostic} disabled={!selectedHostId || status === "collecting" || status === "analyzing"}>{status === "collecting" || status === "analyzing" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Sparkles className="h-4 w-4" />}开始诊断</Button></div></CardContent></Card>
      <div className="grid gap-4 md:grid-cols-3">{(["collecting", "analyzing", "completed"] as DiagnosticStatus[]).map((item) => <StatusStep key={item} status={item} current={status} />)}</div>
      {sections && <section className="grid gap-4 lg:grid-cols-3"><ReportCard title="问题 / 当前状态" value={sections.problem} /><ReportCard title="可能原因 / 排查方向" value={sections.cause} /><ReportCard title="建议处理方案" value={sections.recommendation} /></section>}
      {rawReport && <Card><CardHeader><CardTitle>原始报告</CardTitle><CardDescription>来自 V8 AI Runtime 的只读结果。</CardDescription></CardHeader><CardContent><pre className="whitespace-pre-wrap text-sm leading-6 text-muted-foreground">{rawReport}</pre></CardContent></Card>}
      <Card className="border-emerald-200 bg-emerald-50/70 dark:border-emerald-900 dark:bg-emerald-950/20"><CardContent className="flex gap-3 pt-5 text-sm text-emerald-800 dark:text-emerald-200"><ShieldCheck className="mt-0.5 h-4 w-4 shrink-0" /><span>权限校验、MCP Tool Audit 和 Host Access 继续由后端 V8 Runtime 负责。</span></CardContent></Card>
    </div>
  );
}

function StatusStep({ status, current }: { status: DiagnosticStatus; current: DiagnosticStatus | null }) {
  const labels: Record<DiagnosticStatus, string> = { collecting: "collecting · 收集数据", analyzing: "analyzing · AI 分析", completed: "completed · 诊断完成" };
  const done = current === "completed" || current === "analyzing" && status === "collecting";
  const active = current === status;
  const Icon = done ? CheckCircle2 : CircleDashed;
  return <Card className={active ? "border-primary" : ""}><CardContent className="flex items-center gap-3 pt-5"><Icon className={done ? "h-4 w-4 text-emerald-600" : active ? "h-4 w-4 animate-pulse text-primary" : "h-4 w-4 text-muted-foreground"} /><span className="text-sm font-medium">{labels[status]}</span></CardContent></Card>;
}

function ReportCard({ title, value }: { title: string; value: string }) {
  return <Card><CardHeader><CardTitle className="text-sm">{title}</CardTitle></CardHeader><CardContent><p className="whitespace-pre-wrap text-sm leading-6 text-muted-foreground">{value || "暂无"}</p></CardContent></Card>;
}
