import { useState } from "react";
import { Activity, Camera, RefreshCw, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/blackbox-ui";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";

type BlackboxMeta = {
  id: string;
  hostId: string;
  reason: string;
  detail?: string;
  from: string;
  to: string;
  points: number;
  size: number;
  createdAt: string;
};

type BlackboxPoint = {
  t: number;
  cpu?: number;
  mem?: number;
  load?: number;
  swap?: number;
  disk?: number;
};

type BlackboxProc = {
  pid: number;
  name: string;
  cpu?: number;
  memBytes?: number;
};

type BlackboxDetail = {
  meta: BlackboxMeta;
  segment: {
    points?: BlackboxPoint[];
    top?: Array<{ t: number; procs?: BlackboxProc[] }>;
  };
  summary?: {
    peakCpu?: number;
    peakMem?: number;
    peakLoad?: number;
    headline?: string;
  };
};

export function BlackboxCard({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [sealing, setSealing] = useState(false);
  const [selectedId, setSelectedId] = useState("");
  const [detail, setDetail] = useState<BlackboxDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);

  const listQuery = useV8Query(
    (signal) =>
      v8Api.call<{ success: boolean; segments?: BlackboxMeta[] }>(
        "GET",
        `/api/v8/hosts/${encodeURIComponent(hostId)}/blackbox`,
        undefined,
        { signal },
      ),
    [hostId],
    { enabled: Boolean(hostId), passSignal: true, dedupKey: `blackbox:${hostId}` },
  );

  const segments = listQuery.data?.segments || [];

  async function openSegment(id: string) {
    if (selectedId === id && detail) {
      setSelectedId("");
      setDetail(null);
      return;
    }
    setSelectedId(id);
    setLoadingDetail(true);
    try {
      const res = await v8Api.call<{ success: boolean } & BlackboxDetail>(
        "GET",
        `/api/v8/hosts/${encodeURIComponent(hostId)}/blackbox/${encodeURIComponent(id)}`,
      );
      if (res.success) setDetail(res);
    } finally {
      setLoadingDetail(false);
    }
  }

  async function handleSeal() {
    setSealing(true);
    try {
      const res = await v8Api.call<{ success: boolean; message?: string }>(
        "POST",
        `/api/v8/hosts/${encodeURIComponent(hostId)}/blackbox/seal`,
        { detail: "manual capture" },
      );
      if (!res.success) throw new Error(res.message || "failed");
      toast(t("blackboxUI.sealing"));
      window.setTimeout(() => listQuery.reload(), 3000);
    } catch (err) {
      toast(err instanceof Error ? err.message : String(err));
    } finally {
      setSealing(false);
    }
  }

  const reasonLabel = (reason: string) => {
    switch (reason) {
      case "alert": return t("blackboxUI.reasonAlert");
      case "oom": return t("blackboxUI.reasonOom");
      case "reboot": return t("blackboxUI.reasonReboot");
      default: return t("blackboxUI.reasonManual");
    }
  };

  const points = detail?.segment?.points || [];
  const step = Math.max(1, Math.floor(points.length / 24));
  const sampled = points.filter((_, idx) => idx % step === 0).slice(-24);
  const peakCpu = detail?.summary?.peakCpu ?? points.reduce((m, p) => Math.max(m, p.cpu || 0), 0);
  const peakMem = detail?.summary?.peakMem ?? points.reduce((m, p) => Math.max(m, p.mem || 0), 0);
  const peakLoad = detail?.summary?.peakLoad ?? points.reduce((m, p) => Math.max(m, p.load || 0), 0);
  const latestTop = detail?.segment?.top?.at(-1)?.procs || [];

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-3">
        <div>
          <CardTitle className="flex items-center gap-2 text-base">
            <Activity className="h-4 w-4 text-primary" />
            {t("blackboxUI.title")}
          </CardTitle>
          <CardDescription>{t("blackboxUI.subtitle")}</CardDescription>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="outline" loading={sealing} onClick={() => void handleSeal()}>
            <Camera className="h-3.5 w-3.5" />
            {t("blackboxUI.sealNow")}
          </Button>
          <Button size="sm" variant="ghost" onClick={listQuery.reload} aria-label={t("blackboxUI.refresh")}>
            <RefreshCw className="h-3.5 w-3.5" />
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {segments.length === 0 ? (
          <p className="rounded-lg border px-3 py-4 text-xs text-muted-foreground">{t("blackboxUI.empty")}</p>
        ) : (
          <ul className="divide-y rounded-lg border text-xs">
            {segments.map((seg) => (
              <li
                key={seg.id}
                className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 hover:bg-muted/40"
              >
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={seg.reason === "oom" || seg.reason === "reboot" ? "danger" : seg.reason === "alert" ? "warning" : "secondary"}>
                    {reasonLabel(seg.reason)}
                  </Badge>
                  <span className="font-mono text-muted-foreground">
                    {formatTimestamp(seg.from)} ~ {formatTimestamp(seg.to)}
                  </span>
                  {seg.detail && <span className="text-foreground">{seg.detail}</span>}
                </div>
                <div className="flex items-center gap-2">
                  <span className="text-muted-foreground">{t("blackboxUI.points", { n: seg.points })}</span>
                  <span className="text-muted-foreground">{formatBytes(seg.size)}</span>
                  <Button size="sm" variant={selectedId === seg.id ? "default" : "outline"} onClick={() => void openSegment(seg.id)}>
                    {selectedId === seg.id ? t("blackboxUI.close") : t("blackboxUI.view")}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}

        {selectedId && detail && !loadingDetail && (
          <div className="space-y-3 rounded-lg border bg-muted/20 p-3 text-xs">
            <div className="flex items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-3">
                <span>{t("blackboxUI.peakCpu")}: <strong className="num">{peakCpu.toFixed(1)}%</strong></span>
                <span>{t("blackboxUI.peakMem")}: <strong className="num">{peakMem.toFixed(1)}%</strong></span>
                <span>{t("blackboxUI.peakLoad")}: <strong className="num">{peakLoad.toFixed(2)}</strong></span>
              </div>
              <Button size="sm" variant="ghost" onClick={() => { setSelectedId(""); setDetail(null); }}>
                <X className="h-3.5 w-3.5" />
              </Button>
            </div>
            {latestTop.length > 0 && (
              <div className="space-y-1">
                <p className="font-medium text-muted-foreground">{t("blackboxUI.topProcs")}</p>
                <div className="flex flex-wrap gap-1.5">
                  {latestTop.slice(0, 8).map((p) => (
                    <Badge key={`${p.pid}-${p.name}`} variant="outline" className="font-mono">
                      {p.name} ({p.pid}) · {(p.cpu || 0).toFixed(1)}% / {formatBytes(p.memBytes || 0)}
                    </Badge>
                  ))}
                </div>
              </div>
            )}
            {sampled.length > 0 && (
              <div className="space-y-1">
                <p className="font-medium text-muted-foreground">{t("blackboxUI.timeline")}</p>
                <div className="max-h-48 overflow-auto rounded border bg-background">
                  <table className="w-full text-left font-mono text-micro">
                    <thead className="border-b bg-muted/40 text-muted-foreground">
                      <tr>
                        <th className="px-2 py-1">Time</th>
                        <th className="px-2 py-1">CPU</th>
                        <th className="px-2 py-1">Mem</th>
                        <th className="px-2 py-1">Load</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y">
                      {sampled.map((pt, i) => (
                        <tr key={i}>
                          <td className="px-2 py-1">{new Date(pt.t * 1000).toLocaleTimeString()}</td>
                          <td className="px-2 py-1">{(pt.cpu || 0).toFixed(1)}%</td>
                          <td className="px-2 py-1">{(pt.mem || 0).toFixed(1)}%</td>
                          <td className="px-2 py-1">{(pt.load || 0).toFixed(2)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
