import { useState } from "react";
import { Network, RefreshCw, ShieldAlert } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/select";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, translate } from "@/i18n";
import "@/i18n/pages/ai-agent-insights";

type WorldNode = { id: string; kind: string; name: string; status?: string };
type WorldGraph = { nodes: WorldNode[]; edges: Array<{ from: string; to: string; relation: string }> };
type ImpactReport = { focusId: string; impactedNodes: WorldNode[]; hasBackupCoverage: boolean; riskNoteZh: string; riskNoteEn: string };
type IncidentItem = {
  id: string;
  signal: { source: string; severity: string; title: string };
  status: string;
  riskLevel: string;
  hypothesisZh: string;
  hypothesisEn: string;
  createdAt: string;
};

/**
 * Compact Agent World Model & Incident Loop panel rendered on-demand inside the
 * AI floating window: inspect live asset topology, blast-radius impact, and
 * recent autonomous incident investigations.
 */
export function AIAgentInsights() {
  const [focusId, setFocusId] = useState("");
  const worldQuery = useV8Query(
    `ai-world-model:${focusId}`,
    async (signal) =>
      v8Api.call<{ graph: WorldGraph; impact?: ImpactReport }>("GET", "/api/v8/ai/world-model", undefined, {
        signal,
        query: focusId ? { focus: focusId } : undefined,
      }),
    [focusId],
  );
  const incQuery = useV8Query(
    "ai-incidents",
    async (signal) =>
      (await v8Api.call<{ incidents: IncidentItem[] }>("GET", "/api/v8/ai/incidents", undefined, { signal })).incidents || [],
    [],
  );

  const graph = worldQuery.data?.graph;
  const impact = worldQuery.data?.impact;
  const incidents = incQuery.data || [];

  return (
    <div className="shrink-0 space-y-2 border-b border-border/70 bg-muted/30 px-3 py-2 text-xs">
      <div className="flex items-center gap-1.5">
        <Network className="h-3.5 w-3.5 text-primary" />
        <span className="font-medium">{translate("ai-agent-insights.worldModelIncidentLoop")}</span>
        {graph && (
          <Badge variant="outline" className="text-micro">
            {translate("ai-agent-insights.assetsEdges", { n: graph.nodes.length, e: graph.edges.length })}
          </Badge>
        )}
        <Button
          size="sm"
          variant="ghost"
          className="ml-auto h-6 w-6 p-0"
          onClick={() => {
            worldQuery.reload();
            incQuery.reload();
          }}
          aria-label={translate("ai-agent-insights.refresh")}
        >
          <RefreshCw className="h-3 w-3" />
        </Button>
      </div>

      {graph && graph.nodes.length > 0 && (
        <div className="space-y-1">
          <Select className="h-7 text-xs" value={focusId} onChange={(e) => setFocusId(e.target.value)} aria-label={translate("ai-agent-insights.blastRadiusFocus")}>
            <option value="">{translate("ai-agent-insights.selectAssetForBlast")}</option>
            {graph.nodes.map((node) => (
              <option key={node.id} value={node.id}>
                [{node.kind}] {node.name}
              </option>
            ))}
          </Select>
          {impact && (
            <p className="rounded bg-background/80 px-2 py-1 text-micro text-muted-foreground">
              {pickLanguage(impact.riskNoteZh, impact.riskNoteEn)}
            </p>
          )}
        </div>
      )}

      {incidents.length > 0 && (
        <div className="space-y-1">
          <div className="flex items-center gap-1 text-micro text-muted-foreground">
            <ShieldAlert className="h-3 w-3 text-warning" />
            <span>{translate("ai-agent-insights.recentInvestigations", { n: incidents.length })}</span>
          </div>
          <ul className="max-h-24 space-y-1 overflow-y-auto">
            {incidents.slice(0, 4).map((inc) => (
              <li key={inc.id} className="flex items-center gap-1.5 rounded bg-background/70 px-2 py-1 text-micro">
                <Badge variant={inc.riskLevel === "L3" ? "danger" : "warning"}>{inc.riskLevel}</Badge>
                <span className="min-w-0 flex-1 truncate font-medium" title={pickLanguage(inc.hypothesisZh, inc.hypothesisEn)}>
                  {inc.signal.title}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
