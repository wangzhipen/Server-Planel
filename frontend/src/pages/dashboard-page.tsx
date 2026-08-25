import { motion } from "framer-motion";
import { ArrowUpRight, CheckCircle2, Cpu, HardDrive, MemoryStick, RefreshCw, ShieldAlert, Sparkles } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { cn } from "@/lib/utils";

function valueFrom(record: Record<string, unknown> | undefined, keys: string[]) {
  for (const key of keys) {
    if (record && record[key] !== undefined && record[key] !== null) return String(record[key]);
  }
  return "—";
}

export function DashboardPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const result = useAsync(v8Api.getDashboardOperations, []);
  const health = result.data?.health;
  const score = health?.score ?? 0;
  const healthy = score >= 80;
  const risks = result.data?.risks || [];
  const dashboard = result.data?.dashboard as Record<string, unknown> | undefined;

  return (
    <div className="space-y-6">
      <section className="relative overflow-hidden rounded-2xl bg-slate-950 p-6 text-white shadow-2xl shadow-slate-950/10 md:p-8">
        <div className="absolute -right-16 -top-24 h-64 w-64 rounded-full bg-blue-500/30 blur-3xl" />
        <div className="absolute bottom-0 right-1/4 h-32 w-32 rounded-full bg-cyan-400/20 blur-3xl" />
        <div className="relative flex flex-col justify-between gap-8 md:flex-row md:items-end">
          <div className="max-w-2xl">
            <Badge className="border-white/20 bg-white/10 text-blue-100" variant="outline"><Sparkles className="mr-1 h-3.5 w-3.5" />AI 运维工作台</Badge>
            <h1 className="mt-5 text-3xl font-semibold tracking-tight md:text-4xl">让服务器状态，<span className="text-blue-300">一眼可见。</span></h1>
            <p className="mt-3 max-w-xl text-sm leading-6 text-slate-300">从主机健康、Docker 运行到 AI 助手，聚合在一个清爽的控制面板里。</p>
          </div>
          <Button variant="secondary" onClick={() => onNavigate("/ai")}><Sparkles className="h-4 w-4" />打开 AI 助手<ArrowUpRight className="h-4 w-4" /></Button>
        </div>
      </section>

      {result.error && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="flex items-center justify-between gap-4 pt-5 text-sm text-amber-800 dark:text-amber-200"><span>Dashboard 数据暂不可用：{result.error.message}</span><Button size="sm" variant="ghost" onClick={result.reload}><RefreshCw className="h-4 w-4" />重试</Button></CardContent></Card>}

      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {[
          { label: "主机健康评分", value: result.loading ? "…" : String(score || "—"), suffix: score ? "/ 100" : "", icon: ShieldAlert, tone: healthy ? "text-emerald-600" : "text-amber-600" },
          { label: "CPU 使用率", value: valueFrom(dashboard?.monitoring as Record<string, unknown>, ["cpuUsage", "cpu", "usage"]), suffix: "", icon: Cpu, tone: "text-blue-600" },
          { label: "内存使用率", value: valueFrom(dashboard?.monitoring as Record<string, unknown>, ["memoryUsage", "memory"]), suffix: "", icon: MemoryStick, tone: "text-violet-600" },
          { label: "磁盘使用率", value: valueFrom(dashboard?.monitoring as Record<string, unknown>, ["diskUsage", "disk"]), suffix: "", icon: HardDrive, tone: "text-orange-600" },
        ].map((item) => {
          const Icon = item.icon;
          return <Card key={item.label}><CardContent className="flex items-start justify-between pt-5"><div><p className="text-sm text-muted-foreground">{item.label}</p><p className="mt-3 text-2xl font-semibold tracking-tight">{item.value}<span className="ml-1 text-sm font-normal text-muted-foreground">{item.suffix}</span></p></div><div className={cn("rounded-lg bg-muted p-2.5", item.tone)}><Icon className="h-5 w-5" /></div></CardContent></Card>;
        })}
      </section>

      <section className="grid gap-6 xl:grid-cols-[1.3fr_.7fr]">
        <Card>
          <CardHeader><div className="flex items-center justify-between"><div><CardTitle>健康概览</CardTitle><CardDescription>来自 V8 Dashboard Service 的只读聚合。</CardDescription></div><Badge variant={healthy ? "success" : "warning"}>{healthy ? "运行良好" : "需要关注"}</Badge></div></CardHeader>
          <CardContent className="space-y-6">
            <div className="flex items-end justify-between"><div><p className="text-5xl font-semibold tracking-tight">{score || "—"}</p><p className="mt-1 text-sm text-muted-foreground">当前健康评分</p></div><div className="text-right text-sm text-muted-foreground"><p>风险项</p><p className="mt-1 font-medium text-foreground">{risks.length}</p></div></div>
            <Progress value={score} />
            <div className="grid gap-3 sm:grid-cols-3"><Metric label="数据来源" value={result.data ? "V8 API" : "等待连接"} /><Metric label="权限模型" value="复用 Host Access" /><Metric label="分析模式" value="只读" /></div>
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>风险提示</CardTitle><CardDescription>需要进一步关注的项目。</CardDescription></CardHeader>
          <CardContent className="space-y-3">
            {risks.length ? risks.slice(0, 4).map((risk) => <motion.div initial={{ opacity: 0, x: 8 }} animate={{ opacity: 1, x: 0 }} key={risk.code} className="flex gap-3 rounded-lg bg-muted/60 p-3"><ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600" /><div><p className="text-sm font-medium">{risk.message}</p><p className="mt-1 text-xs text-muted-foreground">{risk.code} · {risk.severity}</p></div></motion.div>) : <div className="flex items-center gap-3 rounded-lg bg-emerald-50 p-4 text-sm text-emerald-700 dark:bg-emerald-950/30 dark:text-emerald-300"><CheckCircle2 className="h-4 w-4" />暂无风险数据。</div>}
          </CardContent>
        </Card>
      </section>
    </div>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return <div className="rounded-lg border bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-1 text-sm font-medium">{value}</p></div>;
}
