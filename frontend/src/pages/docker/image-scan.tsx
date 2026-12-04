// Image vulnerability scans on Docker hosts (plan P-24): the latest scan of
// each image, a badge for the image list and the findings in a dialog.
import "@/i18n/pages/docker-image-scan";
import { useCallback, useEffect, useState } from "react";
import { Loader2, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";

export interface ImageFinding { id: string; package: string; installed: string; fixed?: string; severity: string }
export interface ImageScan {
  image: string; status: "running" | "done" | "failed"; scanner?: string; startedAt: string; finishedAt?: string;
  critical: number; high: number; medium: number; low: number; unknown: number; fixable: number;
  findings: ImageFinding[]; truncated?: boolean; error?: string;
}

const path = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/docker/image-scans`;

/** The name a scan is kept under for one row of the image list. */
export function scanName(image: { repository: string; tag: string; imageId: string }) {
  return image.tag && image.tag !== "<none>" && image.repository !== "<none>" ? `${image.repository}:${image.tag}` : image.imageId;
}

/** The badge tone and the count it shows for a finished scan. */
export function scanSummary(scan: ImageScan): { tone: "danger" | "warning" | "secondary" | "success"; count: number } {
  if (scan.critical > 0) return { tone: "danger", count: scan.critical + scan.high };
  if (scan.high > 0) return { tone: "warning", count: scan.high };
  const rest = scan.medium + scan.low + scan.unknown;
  return rest > 0 ? { tone: "secondary", count: rest } : { tone: "success", count: 0 };
}

export function useImageScans(hostId: string, ready: boolean) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [found, setFound] = useState<{ hostId: string; scans: ImageScan[]; trivyImage: string } | null>(null);
  const load = useCallback(async () => {
    if (!hostId || !ready) return;
    try {
      const reply = await v8Api.call<{ scans: ImageScan[]; trivyImage: string }>("GET", path(hostId));
      setFound({ hostId, scans: reply.scans || [], trivyImage: reply.trivyImage });
    } catch {
      setFound({ hostId, scans: [], trivyImage: "" });
    }
  }, [hostId, ready]);
  useEffect(() => { void load(); }, [load]);
  const scans = found?.hostId === hostId ? found.scans : [];
  const running = scans.some((scan) => scan.status === "running");
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => void load(), 10_000);
    return () => window.clearInterval(timer);
  }, [running, load]);
  async function start(image: string) {
    try {
      await v8Api.call("POST", path(hostId), { image });
      toast(t("dockerImageScan.started", { image }), t("dockerImageScan.startedDetail"));
    } catch (error) {
      toast(t("dockerImageScan.startFailed"), errorMessage(error, t));
    }
    await load();
  }
  return { scans, trivyImage: found?.hostId === hostId ? found.trivyImage : "", byImage: (image: string) => scans.find((scan) => scan.image === image), start, reload: load };
}

export function ImageScanBadge({ scan, onOpen }: { scan?: ImageScan; onOpen: (scan: ImageScan) => void }) {
  const { t } = useI18n();
  if (!scan) return <span className="text-xs text-muted-foreground">{t("dockerImageScan.never")}</span>;
  if (scan.status === "running") return <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{t("dockerImageScan.scanning")}</span>;
  if (scan.status === "failed") return <Button variant="link" size="inline" className="text-xs text-destructive" title={scan.error} onClick={() => onOpen(scan)}>{t("dockerImageScan.failed")}</Button>;
  const { tone, count } = scanSummary(scan);
  return (
    <Button variant="link" size="inline" onClick={() => onOpen(scan)} aria-label={t("dockerImageScan.title", { image: scan.image })}>
      <Badge variant={tone}>{tone === "success" ? t("dockerImageScan.clean") : tone === "danger" ? `${t("dockerImageScan.critical")} ${scan.critical} · ${t("dockerImageScan.high")} ${scan.high}` : tone === "warning" ? `${t("dockerImageScan.high")} ${count}` : `${t("dockerImageScan.medium")}/${t("dockerImageScan.low")} ${count}`}</Badge>
    </Button>
  );
}

const severityTone: Record<string, "danger" | "warning" | "secondary"> = { CRITICAL: "danger", HIGH: "warning" };

export function ImageScanDialog({ scan, trivyImage, onClose, onRescan }: { scan: ImageScan; trivyImage: string; onClose: () => void; onRescan?: () => void }) {
  const { t } = useI18n();
  const severityLabel = (value: string) => t(`dockerImageScan.${value.toLowerCase()}` as "dockerImageScan.unknown");
  const scanner = scan.scanner === "trivy" ? t("dockerImageScan.scannerHost") : t("dockerImageScan.scannerContainer", { image: trivyImage });
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 break-all"><ShieldAlert className="h-4 w-4 shrink-0" />{t("dockerImageScan.title", { image: scan.image })}</DialogTitle>
          <DialogDescription>{scan.status === "failed" ? t("dockerImageScan.failed") : t("dockerImageScan.summary", { critical: scan.critical, high: scan.high, medium: scan.medium, low: scan.low, fixable: scan.fixable })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {scan.finishedAt && scan.scanner ? <p className="text-xs text-muted-foreground">{t("dockerImageScan.scannedAt", { time: formatTimestamp(scan.finishedAt), scanner })}</p> : null}
          {scan.status === "failed" ? <p className="whitespace-pre-wrap break-words text-destructive">{scan.error}</p> : null}
          {scan.status === "done" && scan.findings.length > 0 ? (
            <>
              {scan.fixable > 0 ? <p className="text-muted-foreground">{t("dockerImageScan.fixHint")}</p> : null}
              <div className="max-h-[50vh] overflow-auto rounded-md border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("dockerImageScan.severity")}</TableHead>
                      <TableHead>{t("dockerImageScan.cve")}</TableHead>
                      <TableHead>{t("dockerImageScan.package")}</TableHead>
                      <TableHead>{t("dockerImageScan.installed")}</TableHead>
                      <TableHead>{t("dockerImageScan.fixed")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {scan.findings.map((finding) => (
                      <TableRow key={`${finding.id}|${finding.package}|${finding.installed}`}>
                        <TableCell><Badge variant={severityTone[finding.severity] || "secondary"}>{severityLabel(finding.severity)}</Badge></TableCell>
                        <TableCell className="font-mono text-xs">{finding.id}</TableCell>
                        <TableCell className="break-all">{finding.package}</TableCell>
                        <TableCell className="break-all font-mono text-xs">{finding.installed}</TableCell>
                        <TableCell className="break-all font-mono text-xs">{finding.fixed || <span className="text-muted-foreground">{t("dockerImageScan.noFix")}</span>}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
              {scan.truncated ? <p className="text-xs text-muted-foreground">{t("dockerImageScan.truncated", { n: 60 })}</p> : null}
            </>
          ) : null}
          {scan.status === "done" && scan.findings.length === 0 ? <p>{t("dockerImageScan.clean")}</p> : null}
          <p className="text-xs text-muted-foreground">{t("dockerImageScan.howItWorks")}</p>
        </DialogBody>
        <DialogFooter>
          {onRescan ? <Button variant="outline" onClick={onRescan}>{t("dockerImageScan.rescan")}</Button> : null}
          <Button onClick={onClose}>{t("dockerImageScan.close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
