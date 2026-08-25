import { motion } from "framer-motion";
import { CheckCircle2, ShieldAlert } from "lucide-react";
import type { V8DashboardHealth } from "../../api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";

export function HealthScoreCard({ health, loading }: { health?: V8DashboardHealth; loading?: boolean }) {
  const score = health?.score ?? 0;
  const healthy = score >= 80;
  return (
    <Card>
      <CardHeader><div className="flex items-center justify-between"><div><CardTitle>主机健康评分</CardTitle><CardDescription>来自 V8 Dashboard Service 的只读聚合。</CardDescription></div><Badge variant={healthy ? "success" : "warning"}>{healthy ? "运行良好" : "需要关注"}</Badge></div></CardHeader>
      <CardContent className="space-y-6">
        <div className="flex items-end justify-between"><div><motion.p initial={{ opacity: 0 }} animate={{ opacity: 1 }} className="text-5xl font-semibold tracking-tight">{loading ? "…" : score || "—"}</motion.p><p className="mt-1 text-sm text-muted-foreground">当前健康评分 / 100</p></div><div className="text-right text-sm text-muted-foreground"><p>风险项</p><p className="mt-1 font-medium text-foreground">{health?.risks.length ?? "—"}</p></div></div>
        <Progress value={score} />
        <div className="grid gap-3 sm:grid-cols-3"><Metric label="数据来源" value={health ? "V8 API" : "等待连接"} /><Metric label="权限模型" value="复用 Host Access" /><Metric label="分析模式" value="只读" /></div>
      </CardContent>
    </Card>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return <div className="rounded-lg border bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{label}</p><p className="mt-1 text-sm font-medium">{value}</p></div>;
}

export function HealthStatusIcon({ healthy }: { healthy: boolean }) {
  return healthy ? <CheckCircle2 className="h-4 w-4 text-emerald-600" /> : <ShieldAlert className="h-4 w-4 text-amber-600" />;
}
