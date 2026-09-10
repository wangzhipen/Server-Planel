import { Activity, ArrowDownToLine, ArrowUpFromLine, Cable, RefreshCw, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";

export function PenetrationPage() {
  const { t } = useI18n();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "penetration-hosts" });
  const items = hosts.data?.hosts || [];
  return <div className="space-y-4">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div><h1 className="text-xl font-semibold">{t("penetration.title")}</h1><p className="text-sm text-muted-foreground">{t("penetration.description")}</p></div>
      <Button type="button" variant="outline" size="sm" onClick={() => hosts.reload()} disabled={hosts.loading}><RefreshCw className="mr-2 h-4 w-4" />{t("common.refresh")}</Button>
    </div>
    <div className="grid gap-3 md:grid-cols-3">
      <Card><CardContent className="flex items-center gap-3 p-4"><Cable className="h-5 w-5 text-primary" /><div><p className="text-xs text-muted-foreground">{t("penetration.devices")}</p><p className="text-2xl font-semibold">{items.length}</p></div></CardContent></Card>
      <Card><CardContent className="flex items-center gap-3 p-4"><Activity className="h-5 w-5 text-emerald-500" /><div><p className="text-xs text-muted-foreground">{t("penetration.online")}</p><p className="text-2xl font-semibold">{items.filter((host) => host.enabled).length}</p></div></CardContent></Card>
      <Card><CardContent className="flex items-center gap-3 p-4"><ShieldCheck className="h-5 w-5 text-sky-500" /><div><p className="text-xs text-muted-foreground">{t("penetration.sessions")}</p><p className="text-2xl font-semibold">—</p></div></CardContent></Card>
    </div>
    <Card><CardHeader><CardTitle>{t("penetration.deviceConnections")}</CardTitle><CardDescription>{t("penetration.deviceConnectionsDescription")}</CardDescription></CardHeader><CardContent>
      {hosts.loading ? <div className="py-8 text-center text-sm text-muted-foreground">{t("common.loading")}</div> : hosts.error ? <div className="py-8 text-center text-sm text-destructive">{t("errors.api")}</div> : items.length === 0 ? <div className="py-8 text-center text-sm text-muted-foreground">{t("penetration.noDevices")}</div> : <div className="divide-y rounded-lg border">{items.map((host) => <div key={host.id} className="flex flex-wrap items-center justify-between gap-3 p-3"><div className="min-w-0"><p className="truncate font-medium">{host.name || host.address}</p><p className="truncate text-xs text-muted-foreground">{host.address}</p></div><div className="flex items-center gap-2"><Badge variant={host.enabled ? "success" : "secondary"}>{host.enabled ? t("status.enabled") : t("status.disabled")}</Badge><span className="text-xs text-muted-foreground">{host.connectionMode || "agent"}</span></div></div>)}</div>}
    </CardContent></Card>
    <div className="grid gap-3 md:grid-cols-2"><Card><CardHeader><CardTitle className="flex items-center gap-2"><ArrowDownToLine className="h-4 w-4" />{t("penetration.tunnels")}</CardTitle><CardDescription>{t("penetration.tunnelsDescription")}</CardDescription></CardHeader><CardContent><p className="text-sm text-muted-foreground">{t("penetration.tunnelsEmpty")}</p></CardContent></Card><Card><CardHeader><CardTitle className="flex items-center gap-2"><ArrowUpFromLine className="h-4 w-4" />{t("penetration.diagnostics")}</CardTitle><CardDescription>{t("penetration.diagnosticsDescription")}</CardDescription></CardHeader><CardContent><p className="text-sm text-muted-foreground">{t("penetration.diagnosticsEmpty")}</p></CardContent></Card></div>
  </div>;
}
