import { useState } from "react";
import { RefreshCw, ScanSearch, ShieldAlert, ShieldCheck } from "lucide-react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import type { K8sCluster } from "./k8s-format";

type ImageScanSettings = {
  warnOnCritical: boolean;
  dailyScan: boolean;
  trivyImage?: string;
  dbRepository?: string;
  offlineDb?: boolean;
};

type ImageScanRecord = {
  id: string;
  clusterId: string;
  image: string;
  status: "running" | "done" | "failed" | "";
  critical: number;
  high: number;
  medium: number;
  low: number;
  summary?: string;
  error?: string;
  workloads?: string[];
  scannedAt?: string;
};

type ImageScanOverview = {
  clusterId: string;
  settings: ImageScanSettings;
  images: ImageScanRecord[];
  totalImages: number;
  scannedImages: number;
  criticalTotal: number;
  highTotal: number;
};

export function K8sImageScans({ cluster, admin, readOnly = false }: { cluster: K8sCluster; admin: boolean; readOnly?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [customImage, setCustomImage] = useState("");
  const [busyImage, setBusyImage] = useState("");
  const [savingSettings, setSavingSettings] = useState(false);
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/image-scans`;
  const query = useV8Query(
    `k8s-image-scans:${cluster.id}`,
    async (signal) => (await v8Api.call<{ overview: ImageScanOverview }>("GET", base, undefined, { signal })).overview,
    [cluster.id],
  );
  const overview = query.data;

  const triggerScan = async (image: string) => {
    const target = image.trim();
    if (!target) return;
    setBusyImage(target);
    try {
      await v8Api.call("POST", base, { image: target });
      toast(localize("已启动镜像扫描：{img}", "Started image scan for {img}", { img: target }));
      setCustomImage("");
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusyImage("");
    }
  };

  const toggleWarnOnCritical = async (checked: boolean) => {
    if (!overview) return;
    setSavingSettings(true);
    try {
      await v8Api.call("PUT", `${base}/settings`, {
        ...overview.settings,
        warnOnCritical: checked,
      });
      toast(localize("已更新漏洞告警设置", "Updated vulnerability warning settings"));
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setSavingSettings(false);
    }
  };

  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          {overview && overview.criticalTotal > 0 ? (
            <ShieldAlert className="h-4 w-4 text-destructive" />
          ) : (
            <ShieldCheck className="h-4 w-4 text-primary" />
          )}
          <h3 className="font-medium">{localize("镜像漏洞扫描（Trivy）", "Image vulnerability scanning (Trivy)")}</h3>
          {overview && (
            <div className="flex flex-wrap gap-1.5 text-xs">
              <Badge variant="outline">
                {localize("已扫描 {s}/{t}", "Scanned {s}/{t}", { s: overview.scannedImages, t: overview.totalImages })}
              </Badge>
              <Badge variant={overview.criticalTotal > 0 ? "danger" : "success"}>Critical {overview.criticalTotal}</Badge>
              <Badge variant={overview.highTotal > 0 ? "warning" : "secondary"}>High {overview.highTotal}</Badge>
            </div>
          )}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={localize("刷新", "Refresh")}>
            <RefreshCw className="h-4 w-4" />
          </Button>
        </div>

        {admin && overview && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-muted/40 px-3 py-2 text-xs">
            <label className="flex cursor-pointer items-center gap-2">
              <Checkbox
                checked={overview.settings.warnOnCritical}
                disabled={savingSettings}
                onChange={(event) => toggleWarnOnCritical(event.target.checked)}
              />
              <span>
                {localize(
                  "部署预演时对含 Critical 漏洞的镜像发出告警（不阻断紧急发布）",
                  "Warn during deploy Plan when an image has Critical CVEs (non-blocking)",
                )}
              </span>
            </label>
          </div>
        )}

        {!readOnly && (
          <div className="flex flex-wrap gap-2">
            <Input
              className="h-8 flex-1 basis-60"
              value={customImage}
              onChange={(event) => setCustomImage(event.target.value)}
              placeholder={localize("输入任意镜像地址立即扫描，如 nginx:1.27-alpine", "Scan any image ref, e.g. nginx:1.27-alpine")}
            />
            <Button size="sm" disabled={!customImage.trim() || Boolean(busyImage)} onClick={() => triggerScan(customImage)}>
              <ScanSearch className="h-4 w-4" />
              {localize("立即扫描", "Scan image")}
            </Button>
          </div>
        )}

        {query.error && !overview && <ErrorNotice error={query.error} onRetry={query.reload} />}
        {!overview && !query.error && (
          <p className="py-4 text-center text-sm text-muted-foreground">
            {localize("正在加载集群镜像扫描记录…", "Loading cluster image scan records…")}
          </p>
        )}

        {overview && overview.images.length === 0 && (
          <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">
            {localize("集群中暂无正在运行的容器镜像。", "No running container images detected in this cluster.")}
          </p>
        )}

        {overview && overview.images.length > 0 && (
          <div className="overflow-x-auto rounded-lg border">
            <table className="w-full text-left text-xs">
              <thead className="border-b bg-muted/40 text-muted-foreground">
                <tr>
                  <th className="px-3 py-2">{localize("镜像", "Image")}</th>
                  <th className="px-3 py-2">{localize("状态", "Status")}</th>
                  <th className="px-3 py-2">{localize("漏洞分布", "CVEs")}</th>
                  <th className="px-3 py-2">{localize("关联工作负载", "Workloads")}</th>
                  <th className="px-3 py-2 text-right">{localize("操作", "Action")}</th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {overview.images.map((item) => (
                  <tr key={item.image}>
                    <td className="max-w-xs break-all px-3 py-2 font-mono">{item.image}</td>
                    <td className="px-3 py-2">
                      {item.status === "done" ? (
                        <Badge variant="success">{localize("已完成", "Done")}</Badge>
                      ) : item.status === "running" ? (
                        <Badge variant="warning">{localize("扫描中", "Scanning")}</Badge>
                      ) : item.status === "failed" ? (
                        <Badge variant="danger">{localize("失败", "Failed")}</Badge>
                      ) : (
                        <Badge variant="secondary">{localize("未扫描", "Unscanned")}</Badge>
                      )}
                    </td>
                    <td className="num px-3 py-2">
                      {item.status === "done" ? (
                        <div className="flex flex-wrap gap-1">
                          <Badge variant={item.critical > 0 ? "danger" : "outline"}>C:{item.critical}</Badge>
                          <Badge variant={item.high > 0 ? "warning" : "outline"}>H:{item.high}</Badge>
                          <Badge variant="outline">M:{item.medium}</Badge>
                          <Badge variant="outline">L:{item.low}</Badge>
                        </div>
                      ) : (
                        <span className="text-muted-foreground">{item.error || "—"}</span>
                      )}
                    </td>
                    <td className="px-3 py-2 text-muted-foreground">
                      {(item.workloads || []).slice(0, 3).join(", ") || "—"}
                    </td>
                    <td className="px-3 py-2 text-right">
                      {!readOnly && (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busyImage === item.image || item.status === "running"}
                          onClick={() => triggerScan(item.image)}
                        >
                          <ScanSearch className="h-3.5 w-3.5" />
                          {localize("扫描", "Scan")}
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
