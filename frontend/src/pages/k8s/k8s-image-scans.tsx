import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/k8s-image-scans";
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
      toast(translate("k8s-image-scans.startedImageScanFor", { img: target }));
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
      toast(translate("k8s-image-scans.updatedVulnerabilityWarningSettings"));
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
          <h3 className="font-medium">{translate("k8s-image-scans.imageVulnerabilityScanningTrivy")}</h3>
          {overview && (
            <div className="flex flex-wrap gap-1.5 text-xs">
              <Badge variant="outline">
                {translate("k8s-image-scans.scanned", { s: overview.scannedImages, t: overview.totalImages })}
              </Badge>
              <Badge variant={overview.criticalTotal > 0 ? "danger" : "success"}>
                {translate("k8s-image-scans.criticalCount", { n: overview.criticalTotal })}
              </Badge>
              <Badge variant={overview.highTotal > 0 ? "warning" : "secondary"}>
                {translate("k8s-image-scans.highCount", { n: overview.highTotal })}
              </Badge>
            </div>
          )}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={query.reload} aria-label={translate("k8s-image-scans.refresh")}>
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
                {translate("k8s-image-scans.warnDuringDeployPlan",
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
              placeholder={translate("k8s-image-scans.scanAnyImageRef")}
            />
            <Button size="sm" disabled={!customImage.trim() || Boolean(busyImage)} onClick={() => triggerScan(customImage)}>
              <ScanSearch className="h-4 w-4" />
              {translate("k8s-image-scans.scanImage")}
            </Button>
          </div>
        )}

        {query.error && !overview && <ErrorNotice error={query.error} onRetry={query.reload} />}
        {!overview && !query.error && (
          <p className="py-4 text-center text-sm text-muted-foreground">
            {translate("k8s-image-scans.loadingClusterImageScan")}
          </p>
        )}

        {overview && overview.images.length === 0 && (
          <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">
            {translate("k8s-image-scans.noRunningContainerImages")}
          </p>
        )}

        {overview && overview.images.length > 0 && (
          <div className="overflow-x-auto">
            <Table dense>
              <TableHeader>
                <TableRow>
                  <TableHead>{translate("k8s-image-scans.image")}</TableHead>
                  <TableHead>{translate("k8s-image-scans.status")}</TableHead>
                  <TableHead>{translate("k8s-image-scans.cves")}</TableHead>
                  <TableHead>{translate("k8s-image-scans.workloads")}</TableHead>
                  <TableHead className="text-right">{translate("k8s-image-scans.action")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {overview.images.map((item) => (
                  <TableRow key={item.image}>
                    <TableCell className="max-w-xs break-all font-mono">{item.image}</TableCell>
                    <TableCell>
                      {item.status === "done" ? (
                        <Badge variant="success">{translate("k8s-image-scans.done")}</Badge>
                      ) : item.status === "running" ? (
                        <Badge variant="warning">{translate("k8s-image-scans.scanning")}</Badge>
                      ) : item.status === "failed" ? (
                        <Badge variant="danger">{translate("k8s-image-scans.failed")}</Badge>
                      ) : (
                        <Badge variant="secondary">{translate("k8s-image-scans.unscanned")}</Badge>
                      )}
                    </TableCell>
                    <TableCell className="num">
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
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {(item.workloads || []).slice(0, 3).join(", ") || "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      {!readOnly && (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busyImage === item.image || item.status === "running"}
                          onClick={() => triggerScan(item.image)}
                        >
                          <ScanSearch className="h-3.5 w-3.5" />
                          {translate("k8s-image-scans.scan")}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
