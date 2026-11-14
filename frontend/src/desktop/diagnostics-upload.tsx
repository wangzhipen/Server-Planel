import { useState } from "react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import "@/i18n/pages/client-diagnostics";
import { quietRefusalSeconds } from "@/lib/desktop";

/**
 * Uploads the client's redacted diagnostics to the panel it is connected to
 * (plan C10). The client asks on this computer before handing them over.
 */
export function useDiagnosticsUpload() {
  const { t } = useI18n();
  const [state, setState] = useState<{ busy: boolean; note: string }>({ busy: false, note: "" });
  const upload = async () => {
    setState({ busy: true, note: t("clientDiagnostics.uploading") });
    try {
      const local = await fetch("/__local/diagnostics", { credentials: "same-origin", cache: "no-store" });
      if (local.status === 403) {
        const seconds = quietRefusalSeconds(local);
        setState({ busy: false, note: seconds ? t("clientDiagnostics.refusedRecently", { seconds }) : t("clientDiagnostics.refused") });
        return;
      }
      if (!local.ok) throw new Error(await local.text());
      const sent = await fetch("/api/v8/desktop-diagnostics", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/zip", "X-Client-Version": local.headers.get("X-Client-Version") || "" }, body: await local.blob() });
      const body = (await sent.json().catch(() => ({}))) as { message?: string };
      if (!sent.ok) throw new Error(body.message || String(sent.status));
      setState({ busy: false, note: t("clientDiagnostics.uploaded") });
    } catch (error) {
      setState({ busy: false, note: t("clientDiagnostics.failed", { error: error instanceof Error ? error.message : String(error) }) });
    }
  };
  return { ...state, upload, label: t("clientDiagnostics.upload") };
}

export function DiagnosticsUploadButton({ upload, busy, label }: { upload: () => void; busy: boolean; label: string }) {
  return <Button size="sm" variant="outline" disabled={busy} onClick={upload}>{label}</Button>;
}
