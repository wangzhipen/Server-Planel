import { ArrowUpRight, Sparkles } from "lucide-react";
import type { V8DashboardAISuggestion } from "../../api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

export function AIRecommendationCard({ suggestion, onNavigate }: { suggestion?: V8DashboardAISuggestion; onNavigate: (path: string) => void }) {
  return (
    <Card className="bg-gradient-to-br from-primary/10 via-accent to-background">
      <CardHeader><div className="flex items-center justify-between"><div className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" /><CardTitle>AI 建议</CardTitle></div><Badge variant={suggestion?.enabled ? "success" : "secondary"}>{suggestion?.enabled ? "可用" : "等待连接"}</Badge></div><CardDescription>只读分析入口，复用已有 AI Service、MCP 和 Agent Context。</CardDescription></CardHeader>
      <CardContent className="flex items-center justify-between gap-4"><p className="text-sm text-muted-foreground">{suggestion?.readOnly === false ? "请检查权限边界" : "不会自动执行危险操作。"}</p><Button size="sm" variant="secondary" onClick={() => onNavigate("/diagnostic")}><Sparkles className="h-4 w-4" />开始诊断<ArrowUpRight className="h-4 w-4" /></Button></CardContent>
    </Card>
  );
}
