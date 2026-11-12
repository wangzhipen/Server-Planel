// ClamAV's signature databases on a host and how to keep them current
// without the internet: a private mirror, or files imported from a folder.
import "@/i18n/pages/clam-signatures";
import { useState } from "react";
import { Database } from "lucide-react";
import { v8Api } from "@/api/v8";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-message-lookup";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";

type ClamFile = { name: string; size: number; modified: string; version?: number; signatures?: number; built?: string };
type ClamState = { installed: boolean; version?: string; freshclam: boolean; directory?: string; mirrors: string[]; files: ClamFile[] };
type ClamOutcome = { ok: boolean; message: string; imported?: string[]; skipped?: string[]; output?: string };

export function ClamSignatures({ hostId }: { hostId: string }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<ClamState | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState("");
  const [mirror, setMirror] = useState("");
  const [dir, setDir] = useState("/root/clamav-offline");
  const [last, setLast] = useState<ClamOutcome | null>(null);
  const path = `/api/v8/security/hosts/${encodeURIComponent(hostId)}/clamav`;
  const say = (message: string) => (language === "en-US" ? englishServerMessage(message) || message : message);
  const load = async () => {
    setLoading(true);
    try {
      const next = (await v8Api.call<{ clamav: ClamState }>("GET", path)).clamav;
      setState(next);
      setMirror(next.mirrors[0] || "");
    } catch (failure) {
      toast(errorMessage(failure, t));
    } finally {
      setLoading(false);
    }
  };
  const act = async (action: string, body: Record<string, string>) => {
    setBusy(action);
    try {
      const outcome = (await v8Api.call<{ result: ClamOutcome }>("POST", path, { action, ...body })).result;
      setLast(outcome);
      toast(say(outcome.message));
      await load();
    } catch (failure) {
      toast(errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <details className="rounded-lg border px-3 py-2" onToggle={(event) => { if ((event.target as HTMLDetailsElement).open && !state && !loading) void load(); }}>
      <summary className="flex cursor-pointer items-center gap-2 text-sm font-medium"><Database className="h-4 w-4 text-muted-foreground" />{t("clamSignatures.title")}</summary>
      <div className="mt-3 space-y-4 text-sm">
        {loading && !state && <p className="text-muted-foreground">{t("clamSignatures.loading")}</p>}
        {state && (
          <>
            <div className="space-y-1">
              {state.directory && <p className="text-xs text-muted-foreground">{t("clamSignatures.directory", { dir: state.directory })}</p>}
              {state.files.length === 0 ? <p className="text-xs text-warning">{t("clamSignatures.noFiles")}</p> : (
                <ul className="space-y-0.5 font-mono text-xs">
                  {state.files.map((file) => <li key={file.name}>{t("clamSignatures.database", { name: file.name, version: file.version ?? "?", count: file.signatures ?? "?", built: file.built || formatBytes(file.size) })}</li>)}
                </ul>
              )}
              <p className="text-xs text-muted-foreground">{t("clamSignatures.source")}: {state.mirrors.length ? t("clamSignatures.mirror", { url: state.mirrors.join(", ") }) : t("clamSignatures.official")}</p>
              {state.freshclam && <Button size="sm" variant="outline" loading={busy === "update"} onClick={() => void act("update", {})}>{t("clamSignatures.updateNow")}</Button>}
            </div>
            {state.freshclam && (
              <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void act("mirror", { mirror: mirror.trim() }); }}>
                <Field label={t("clamSignatures.mirrorLabel")} hint={t("clamSignatures.mirrorHint")} className="w-full max-w-md">
                  <Input value={mirror} maxLength={200} placeholder="http://10.0.0.5:8000" onChange={(event) => setMirror(event.target.value)} />
                </Field>
                <Button type="submit" size="sm" variant="outline" loading={busy === "mirror"}>{t("clamSignatures.saveMirror")}</Button>
              </form>
            )}
            <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void act("import", { dir: dir.trim() }); }}>
              <Field label={t("clamSignatures.importLabel")} hint={t("clamSignatures.importHint")} className="w-full max-w-md">
                <Input value={dir} maxLength={300} placeholder={t("clamSignatures.importDir")} onChange={(event) => setDir(event.target.value)} />
              </Field>
              <Button type="submit" size="sm" variant="outline" loading={busy === "import"} disabled={!dir.trim().startsWith("/")}>{t("clamSignatures.import")}</Button>
              <a className="text-xs text-primary hover:underline" href={`/app/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(dir.trim() || "/root")}`}>{t("clamSignatures.openFiles")}</a>
            </form>
            {last?.imported?.length ? <p className="text-xs text-success">{t("clamSignatures.imported", { files: last.imported.join(", ") })}</p> : null}
            {last?.skipped?.length ? <p className="text-xs text-warning">{t("clamSignatures.skipped", { files: last.skipped.join(", ") })}</p> : null}
            {last?.output && <pre className="max-h-40 overflow-auto rounded bg-muted p-2 font-mono text-xs">{last.output}</pre>}
          </>
        )}
      </div>
    </details>
  );
}
