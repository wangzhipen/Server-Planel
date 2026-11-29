// Settings → System: the outside heartbeat (internal/web/panel_beat.go).
import { useEffect, useState } from "react";
import { Loader2, Siren } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/batch465";

type Heartbeat = { enabled: boolean; url: string; lastAt: string; lastOkAt: string; error: string };
const path = "/api/v8/settings/heartbeat";

export function HeartbeatCard() {
  const { t } = useI18n();
  const [value, setValue] = useState<Heartbeat | null>(null);
  const [draft, setDraft] = useState({ enabled: false, url: "" });
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const show = (next: Heartbeat) => { setValue(next); setDraft({ enabled: next.enabled, url: next.url }); };
  useEffect(() => {
    const controller = new AbortController();
    v8Api.call<Heartbeat>("GET", path, undefined, { signal: controller.signal }).then(show).catch((error) => {
      if (!controller.signal.aborted) setProblem(errorMessage(error, t));
    });
    return () => controller.abort();
  }, []);

  async function save() {
    setBusy(true);
    setProblem("");
    try {
      show(await v8Api.call<Heartbeat>("PUT", path, draft));
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          <Siren className="h-4 w-4" />{t("heartbeat.title")}
          {value && (!value.enabled ? <Badge variant="secondary">{t("heartbeat.off")}</Badge>
            : value.error ? <Badge variant="danger">{t("heartbeat.failed", { error: value.error })}</Badge>
              : value.lastOkAt ? <Badge variant="success">{t("heartbeat.ok", { time: formatTimestamp(value.lastOkAt) })}</Badge> : null)}
        </CardTitle>
        <CardDescription>{t("heartbeat.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!value && !problem && <Loader2 className="h-4 w-4 animate-spin" />}
        {value && (
          <>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={draft.enabled} onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })} />{t("heartbeat.enabled")}
            </label>
            <Field label={t("heartbeat.url")} hint={t("heartbeat.hint")}>
              <Input type="url" maxLength={500} autoComplete="off" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} placeholder="https://hc-ping.com/…" />
            </Field>
            <Button disabled={busy || (draft.enabled && !draft.url.trim())} onClick={() => void save()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("heartbeat.save")}</Button>
          </>
        )}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
      </CardContent>
    </Card>
  );
}
