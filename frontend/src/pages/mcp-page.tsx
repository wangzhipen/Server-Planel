import { useAsync } from "@/hooks/use-async";
import { v8Api, type V8MCPConnectorList, type V8MCPContract, type V8MCPToolList } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { RefreshCw, ShieldCheck, Workflow } from "lucide-react";

function value(record: Record<string, unknown>, keys: string[]) {
  for (const key of keys) if (record[key] !== undefined && record[key] !== null) return String(record[key]);
  return "";
}

function friendlyName(name: string, t: ReturnType<typeof useI18n>["t"]) {
  const names: Record<string, string> = {
    "linux.host.info": t("mcp.systemInfo"),
    "linux.process.list": t("mcp.processList"),
    "linux.disk.usage": t("mcp.diskUsage"),
    "linux.service.list": t("mcp.serviceList"),
    "docker.container.status": t("mcp.dockerStatus"),
  };
  return names[name] || t("mcp.genericTool");
}

export function MCPPage() {
  const { t } = useI18n();
  const tools = useAsync<V8MCPToolList>(v8Api.listMCPTools, []);
  const connectors = useAsync<V8MCPConnectorList>(v8Api.listMCPConnectors, []);
  const contract = useAsync<V8MCPContract>(v8Api.getMCPContract, []);
  const error = tools.error || connectors.error || contract.error;

  return <div className="space-y-6">
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">{t("mcp.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("mcp.description")}</p></div><Button variant="outline" onClick={() => { tools.reload(); connectors.reload(); contract.reload(); }}><RefreshCw className="h-4 w-4" />{t("mcp.refresh")}</Button></div>
    {error && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{t("mcp.unavailable", { message: errorMessage(error, t) })}</CardContent></Card>}
    <section className="grid gap-6 xl:grid-cols-[1.2fr_.8fr]">
      <Card><CardHeader><CardTitle className="flex items-center gap-2"><Workflow className="h-4 w-4 text-primary" />{t("mcp.toolsTitle")}</CardTitle><CardDescription>{t("mcp.toolsDescription")}</CardDescription></CardHeader><CardContent><Table><TableHeader><TableRow><TableHead>{t("mcp.capabilityName")}</TableHead><TableHead>{t("mcp.permissionScope")}</TableHead><TableHead>{t("common.status")}</TableHead></TableRow></TableHeader><TableBody>{tools.loading ? <TableRow><TableCell>{t("common.loading")}</TableCell><TableCell /><TableCell /></TableRow> : tools.data?.tools.length ? tools.data.tools.map((tool, index) => { const item = tool as Record<string, unknown>; const name = value(item, ["name", "tool", "id"]); const permissions = value(item, ["permission", "permissions", "scope"]) || t("common.readOnly"); return <TableRow key={name + "-" + index}><TableCell className="font-medium">{friendlyName(name, t)}</TableCell><TableCell className="text-sm text-muted-foreground">{permissions}</TableCell><TableCell><Badge variant="success">{t("status.available")}</Badge></TableCell></TableRow>; }) : <TableRow><TableCell>{t("mcp.noTools")}</TableCell><TableCell /><TableCell /></TableRow>}</TableBody></Table></CardContent></Card>
      <div className="space-y-6">
        <Card><CardHeader><CardTitle>{t("mcp.contractTitle")}</CardTitle><CardDescription>{t("mcp.contractDescription")}</CardDescription></CardHeader><CardContent className="space-y-4"><div className="flex items-center gap-3"><ShieldCheck className="h-5 w-5 text-emerald-600" /><Badge variant="success">{t("status.available")}</Badge></div><div className="rounded-lg bg-muted/40 p-3"><p className="text-xs text-muted-foreground">{t("mcp.contractHash")}</p><p className="mt-1 break-all font-mono text-xs">{contract.data?.contractHash || tools.data?.contractHash || "—"}</p></div></CardContent></Card>
        <Card><CardHeader><CardTitle>{t("mcp.connectorsTitle")}</CardTitle><CardDescription>{t("mcp.connectorsDescription")}</CardDescription></CardHeader><CardContent>{connectors.loading ? <p className="text-sm text-muted-foreground">{t("common.loading")}</p> : connectors.data?.connectors.length ? <div className="space-y-3">{connectors.data.connectors.map((connector, index) => { const item = connector as Record<string, unknown>; const name = value(item, ["name", "id"]) || t("mcp.genericTool"); const enabled = Boolean(item.enabled); return <div key={name + "-" + index} className="flex items-center justify-between rounded-lg border p-3"><div><p className="text-sm font-medium">{name}</p><p className="mt-1 text-xs text-muted-foreground">{value(item, ["version"]) || "—"}</p></div><Badge variant={enabled ? "success" : "secondary"}>{enabled ? t("mcp.enabled") : t("mcp.disabled")}</Badge></div>; })}</div> : <p className="text-sm text-muted-foreground">{t("mcp.noConnectors")}</p>}</CardContent></Card>
      </div>
    </section>
  </div>;
}
