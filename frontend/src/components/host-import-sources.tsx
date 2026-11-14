import { useRef, useState, type ChangeEvent } from "react";
import { FileUp, HardDriveDownload, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import "@/i18n/pages/host-import-sources";
import { quietRefusalSeconds } from "@/lib/desktop";
import { importedHostsToCsv, type ImportedHost } from "@/lib/host-import";

type Source = "ssh" | "putty" | "xshell" | "xts";

/**
 * Desktop client only: reads hosts from this computer's SSH config, PuTTY or
 * Xshell (or an Xshell export file) through the client's local gateway, which
 * asks on this computer first, and hands them to the import dialog as CSV.
 */
export function HostImportSources({ onHosts }: { onHosts: (csv: string) => void }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState<Source | null>(null);
  const [note, setNote] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);

  async function load(source: Source, init?: RequestInit, name = "") {
    setBusy(source);
    setNote("");
    const label = t(`hostImportSources.${source}`);
    try {
      const query = new URLSearchParams({ source, ...(name ? { name } : {}) });
      const response = await fetch(`/__local/import?${query}`, { credentials: "same-origin", ...init });
      if (response.status === 403) {
        const seconds = quietRefusalSeconds(response);
        setNote(seconds ? t("hostImportSources.refusedRecently", { seconds }) : t("hostImportSources.refused"));
        return;
      }
      const body = (await response.json().catch(() => ({}))) as { hosts?: ImportedHost[]; error?: string };
      if (!response.ok) throw new Error(body.error || String(response.status));
      const hosts = body.hosts || [];
      if (!hosts.length) {
        setNote(t("hostImportSources.none", { source: label }));
        return;
      }
      onHosts(importedHostsToCsv(hosts));
      setNote(t("hostImportSources.found", { source: label, count: hosts.length }));
    } catch (error) {
      setNote(t("hostImportSources.failed", { error: error instanceof Error ? error.message : String(error) }));
    } finally {
      setBusy(null);
    }
  }

  function readExport(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) void load("xts", { method: "POST", body: file }, file.name);
  }

  return (
    <div className="space-y-1.5 rounded-md border border-dashed px-3 py-2">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><HardDriveDownload className="h-3.5 w-3.5" />{t("hostImportSources.label")}</span>
        {(["ssh", "putty", "xshell"] as const).map((source) => (
          <Button key={source} type="button" size="sm" variant="outline" disabled={busy !== null} onClick={() => void load(source)}>
            {busy === source && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t(`hostImportSources.${source}`)}
          </Button>
        ))}
        <Button type="button" size="sm" variant="outline" disabled={busy !== null} onClick={() => fileInput.current?.click()}>
          {busy === "xts" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <FileUp className="h-3.5 w-3.5" />}{t("hostImportSources.xts")}
        </Button>
        <Input ref={fileInput} type="file" accept=".xts,.xsh" className="hidden" onChange={readExport} />
      </div>
      <p className="text-xs text-muted-foreground" role="status">{note || t("hostImportSources.privacy")}</p>
    </div>
  );
}
