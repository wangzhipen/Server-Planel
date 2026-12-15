// The panel's licence (internal/license, internal/api/license_handler.go):
// what it is licensed as, and installing or removing the licence file.
import "@/i18n/pages/license";
import { useRef, useState } from "react";
import { BadgeCheck, Loader2, Upload } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { formatTimestamp } from "@/lib/formatters";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

export type LicenseStatus = { edition: string; licensed: boolean; installed: boolean; expired?: boolean; id?: string; licensee?: string; issuedAt?: string; expiresAt?: string; daysLeft?: number; maxHosts: number; maxUsers: number; note?: string; problem?: string };

const endpoint = "/api/v8/settings/license";

function Info({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return <div className="rounded-lg border bg-muted/20 p-3"><p className="text-xs text-muted-foreground">{label}</p><p className={`mt-1 break-all text-sm ${mono ? "font-mono" : ""}`}>{value || "—"}</p></div>;
}

export function LicenseCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const status = useV8Query((signal) => v8Api.call<{ license: LicenseStatus }>("GET", endpoint, undefined, { signal }).then((result) => result.license), [], { passSignal: true });
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const data = status.data;
  const editionName = (edition: string) => (["free", "personal", "professional", "enterprise"].includes(edition) ? t(`license.${edition}`) : edition);

  async function install() {
    setBusy(true);
    try {
      await v8Api.call<{ license: LicenseStatus }>("PUT", endpoint, { text: text.trim() });
      toast(t("license.installed"));
      setEditing(false);
      setText("");
      status.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!await confirm(t("license.removeConfirm"), { destructive: true, confirmLabel: t("license.remove") })) return;
    setBusy(true);
    try {
      await v8Api.call("DELETE", endpoint);
      toast(t("license.removed"));
      status.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  function pick(file: File | undefined) {
    if (!file) return;
    if (file.size > 8192) {
      toast(t("license.tooLarge"));
      return;
    }
    void file.text().then(setText);
  }

  const limits = data && (data.maxHosts > 0 || data.maxUsers > 0)
    ? t("license.limitText", { hosts: data.maxHosts > 0 ? String(data.maxHosts) : t("license.noLimits"), users: data.maxUsers > 0 ? String(data.maxUsers) : t("license.noLimits") })
    : t("license.noLimits");
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2"><BadgeCheck className="h-4 w-4" />{t("license.title")}{data && <Badge variant={data.licensed ? "success" : "secondary"}>{editionName(data.edition)}</Badge>}</CardTitle>
            <CardDescription>{t("license.description")}</CardDescription>
          </div>
          {data && !editing && <div className="flex gap-2">
            <Button size="sm" variant="outline" disabled={busy} onClick={() => setEditing(true)}><Upload className="h-4 w-4" />{data.installed ? t("license.replace") : t("license.install")}</Button>
            {data.installed && <Button size="sm" variant="ghost" className="text-destructive" disabled={busy} onClick={() => void remove()}>{t("license.remove")}</Button>}
          </div>}
        </div>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {status.error && <p className="text-destructive">{errorMessage(status.error, t)}</p>}
        {data?.problem && <Alert tone="warning">{t("license.problem", { error: data.problem })}</Alert>}
        {data?.expired && data.expiresAt && <Alert tone="warning">{t("license.expired", { date: formatTimestamp(data.expiresAt) })}</Alert>}
        {data?.licensed && data.daysLeft !== undefined && data.daysLeft <= 30 && <Alert tone="warning">{t("license.expiringSoon", { n: data.daysLeft })}</Alert>}
        {data?.installed && !data.problem && <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Info label={t("license.licensee")} value={data.licensee || ""} />
          <Info label={t("license.edition")} value={editionName(data.edition)} />
          <Info label={t("license.expires")} value={data.expiresAt ? `${formatTimestamp(data.expiresAt)}${data.licensed && data.daysLeft !== undefined ? ` · ${t("license.daysLeft", { n: data.daysLeft })}` : ""}` : t("license.forever")} />
          <Info label={t("license.id")} value={data.id || ""} mono />
          <Info label={t("license.issued")} value={data.issuedAt ? formatTimestamp(data.issuedAt) : ""} />
          <Info label={t("license.limits")} value={limits} />
        </div>}
        {data?.note && <p className="text-xs text-muted-foreground">{data.note}</p>}
        {editing && <div className="space-y-2 rounded-lg border p-3">
          <Textarea className="min-h-24 font-mono text-xs" value={text} placeholder={t("license.paste")} onChange={(event) => setText(event.target.value)} />
          <Input ref={fileRef} type="file" accept=".lic,.txt,text/plain" className="hidden" onChange={(event) => { pick(event.target.files?.[0]); event.target.value = ""; }} />
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" disabled={busy} onClick={() => fileRef.current?.click()}>{t("license.pick")}</Button>
            <span className="flex-1" />
            <Button size="sm" variant="outline" disabled={busy} onClick={() => { setEditing(false); setText(""); }}>{t("license.cancel")}</Button>
            <Button size="sm" disabled={busy || !text.trim()} onClick={() => void install()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("license.save")}</Button>
          </div>
        </div>}
      </CardContent>
    </Card>
  );
}
