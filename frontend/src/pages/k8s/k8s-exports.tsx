// A cluster's hourly namespace exports (log audit LA8): turn them on or
// off, and take one out into the recycle bin to restore it.
import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/k8s-exports";
import "@/i18n/pages/recycle-bin";
import { useState } from "react";
import { RotateCcw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { RestoreDialog, type RecoveryPoint } from "@/components/recycle-bin-dialog";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import type { K8sCluster } from "./k8s-format";

type Export = { id: string; clusterId: string; namespace: string; at: string; objects: number; size: number };
type ExportsResponse = { enabled: boolean; exports: Export[] };

export function ClusterExports({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [state, setState] = useState<ExportsResponse | null>(null);
  const [restoring, setRestoring] = useState<RecoveryPoint | null>(null);
  const path = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/exports`;
  const query = useV8Query((signal) => v8Api.call<ExportsResponse>("GET", path, undefined, { signal }), [path, open], { passSignal: true, enabled: open });
  const data = state || query.data;

  const toggle = async (enabled: boolean) => {
    setBusy("toggle");
    setError("");
    try {
      setState(await v8Api.call<ExportsResponse>("POST", path, { enabled }));
      toast(t("k8sExports.saved"));
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy("");
    }
  };
  const takeOut = async (item: Export) => {
    setBusy(item.id);
    setError("");
    try {
      const response = await v8Api.call<{ point: RecoveryPoint }>("POST", `/api/v8/k8s/exports/${encodeURIComponent(item.id)}/keep`, {});
      toast(t("k8sExports.kept"));
      setRestoring(response.point);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy("");
    }
  };

  const list = data?.exports || [];
  return (
    <section className="space-y-2">
      <p className="font-medium">{t("k8sExports.title")}</p>
      <p className="text-xs text-muted-foreground">{t("k8sExports.intro")}</p>
      {!open ? (
        <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{t("k8sExports.check")}</Button>
      ) : query.error && !state ? (
        <ErrorNotice error={query.error} onRetry={query.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{t("k8sExports.loading")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <label className="flex items-center justify-between gap-3 text-sm">
            <span>{t("k8sExports.enabled")}</span>
            <Switch checked={data.enabled} disabled={Boolean(busy)} aria-label={t("k8sExports.enabled")} onCheckedChange={(value) => void toggle(value)} />
          </label>
          {error && <p role="alert" className="text-destructive">{error}</p>}
          {list.length === 0 ? <p className="text-muted-foreground">{t("k8sExports.none")}</p> : (
            <ul className="divide-y rounded-md border">
              {list.slice(0, 15).map((item) => (
                <li key={item.id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <span className="min-w-0 flex-1 truncate font-mono">{item.namespace}</span>
                  <span className="text-muted-foreground">{formatTimestamp(item.at)} · {t("k8sExports.objects", { n: item.objects })} · {formatBytes(item.size)}</span>
                  <Button size="sm" variant="outline" loading={busy === item.id} disabled={Boolean(busy)} onClick={() => void takeOut(item)}><RotateCcw className="h-3.5 w-3.5" />{t("k8sExports.restore")}</Button>
                </li>
              ))}
            </ul>
          )}
          {list.length > 15 && <p className="text-muted-foreground">{t("k8sExports.more", { n: list.length - 15 })}</p>}
        </div>
      )}
      <RestoreDialog point={restoring} kindLabel={(kind) => t(`recycleBin.kind_${kind}`)} onClose={() => setRestoring(null)} onRestored={() => setRestoring(null)} />
    </section>
  );
}
