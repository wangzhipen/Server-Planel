// What the AI operations tabs share: settings, small controls and labels.
import { Checkbox } from "@/components/ui/checkbox";

export type Settings = {
  alertAnalysis: boolean;
  alertMinLevel: string;
  alertSources: string[];
  cooldownMinutes: number;
  inspection: boolean;
  schedule: string;
  hour: number;
  weekday: number;
  providerId: string;
  model: string;
  channels: string[];
  notifyAnalysis: boolean;
  notifyInspection: boolean;
  learnKnowledge: boolean;
  language?: string;
  runAs?: string;
  runAsName?: string;
  lastInspectionAt?: string;
};

export type Report = { id: string; kind: string; title: string; hostId?: string; source?: string; status: string; summary?: string; content: string; error?: string; tokens?: number; tools?: string[]; createdAt: string; elapsedMs?: number; feedback?: "useful" | "wrong"; feedbackNote?: string; feedbackBy?: string; findings?: { title: string; severity: string; hostId?: string; evidence?: string; fix?: string; link?: string }[] };

export type Knowledge = { id: string; problem: string; solution: string; analysis: string; confirmed?: boolean; createdAt: string; score?: number };

export type Channel = { id: string; name: string; type: string; enabled: boolean };

export const sourceLabels: Record<string, [string, string]> = { monitor: ["监控告警", "Monitoring alerts"], probe: ["拨测告警", "Probe alerts"], security: ["安全事件", "Security events"], k8s: ["Kubernetes 告警", "Kubernetes alerts"], cron: ["定时任务失败", "Cron failures"], insight: ["趋势与异常", "Trends & anomalies"] };

export function formatTokens(value: number) {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`;
  if (value >= 1000) return `${(value / 1000).toFixed(1)}K`;
  return String(value);
}

export function Toggle({ checked, onChange, label, hint }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint?: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-sm">
      <Checkbox className="mt-0.5 h-4 w-4 accent-[hsl(var(--primary))]" checked={checked} onChange={(event) => onChange(event.target.checked)} />
      <span>
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-muted-foreground">{hint}</span>}
      </span>
    </label>
  );
}

export const field = "h-9 rounded-lg border bg-background px-2.5 text-sm";
