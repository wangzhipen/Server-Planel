// The AI operations center and its tabs.
import { useEffect, useState } from "react";
import { Activity, BookOpen, Bot, CalendarClock, FileText, ListChecks, ShieldCheck } from "lucide-react";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
import { AutomationTab } from "@/components/ai-ops/automation-tab";
import { ReportsTab } from "@/components/ai-ops/reports-tab";
import { TracesTab } from "@/components/ai-ops/traces-tab";
import { KnowledgeTab } from "@/components/ai-ops/knowledge-tab";
import { HostAccessTab } from "@/components/ai-ops/host-access-tab";
import { TasksTab } from "@/components/ai-ops/tasks-tab";
import { RunbooksTab } from "@/components/ai-ops/runbooks-tab";

/** Administrator view of AI automation, reports, token usage and the knowledge base. */
export function AIOpsCenter({ open, onOpenChange, providers, initialTab, traceQuery }: { open: boolean; onOpenChange: (open: boolean) => void; providers: Array<Record<string, unknown>>; initialTab?: string; traceQuery?: string }) {
  const { tx } = useI18n();
  const [tab, setTab] = useState(initialTab || "automation");
  useEffect(() => {
    if (open && initialTab) setTab(initialTab);
  }, [open, initialTab]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-5xl overflow-y-auto md:h-[min(52rem,calc(var(--panel-viewport-height,100dvh)-3rem))]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Bot className="h-4 w-4 text-primary" />{tx("AI 运维中心", "AI operations")}</DialogTitle>
          <DialogDescription>{tx("告警分析、定时巡检与定时任务、处理报告、知识库、主机权限与预案（用量与预算在左侧边栏）。自动运行的任务只使用只读工具。", "Alert analysis, inspections and scheduled tasks, reports, knowledge, host access and runbooks (usage is in the sidebar). Automated runs use read-only tools only.")}</DialogDescription>
        </DialogHeader>
        {open && (
          <Tabs value={tab} onValueChange={setTab}>
            <TabsList className="h-auto flex-wrap justify-start gap-y-1">
              <TabsTrigger value="automation"><Bot className="h-3.5 w-3.5" />{tx("自动化", "Automation")}</TabsTrigger>
              <TabsTrigger value="reports"><FileText className="h-3.5 w-3.5" />{tx("报告", "Reports")}</TabsTrigger>
              <TabsTrigger value="traces"><Activity className="h-3.5 w-3.5" />{tx("请求追踪", "Request traces")}</TabsTrigger>
              <TabsTrigger value="knowledge"><BookOpen className="h-3.5 w-3.5" />{tx("知识库", "Knowledge")}</TabsTrigger>
              <TabsTrigger value="hosts"><ShieldCheck className="h-3.5 w-3.5" />{tx("主机权限", "Host access")}</TabsTrigger>
              <TabsTrigger value="tasks"><CalendarClock className="h-3.5 w-3.5" />{tx("定时任务", "Scheduled")}</TabsTrigger>
              <TabsTrigger value="runbooks"><ListChecks className="h-3.5 w-3.5" />{tx("预案", "Runbooks")}</TabsTrigger>
            </TabsList>
            <TabsContent value="automation"><AutomationTab providers={providers} onAsk={() => onOpenChange(false)} /></TabsContent>
            <TabsContent value="reports"><ReportsTab initialKind={initialTab === "reports" ? "case" : ""} /></TabsContent>
            <TabsContent value="traces"><TracesTab key={traceQuery || ""} initialQuery={traceQuery} /></TabsContent>
            <TabsContent value="knowledge"><KnowledgeTab /></TabsContent>
            <TabsContent value="hosts"><HostAccessTab /></TabsContent>
            <TabsContent value="tasks"><TasksTab /></TabsContent>
            <TabsContent value="runbooks"><RunbooksTab onRun={() => onOpenChange(false)} /></TabsContent>
          </Tabs>
        )}
      </DialogContent>
    </Dialog>
  );
}
