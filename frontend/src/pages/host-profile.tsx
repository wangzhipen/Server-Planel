import { useEffect, useMemo, useState } from "react";
import { CalendarClock, ExternalLink, Loader2, Pencil, Save, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { invalidateAsyncCache } from "@/hooks/use-async";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/host-profile";

export type HostProfile = { hostId: string; expiresOn?: string; provider?: string; renewUrl?: string; owner?: string; note?: string; updatedAt?: string };

const PROFILES_KEY = "host-profiles";

/** Every visible host's profile, keyed by host. */
export function useHostProfiles() {
  const result = useV8Query<{ profiles?: HostProfile[] }>((signal) => v8Api.call("GET", "/api/v8/host-profiles", undefined, { signal }), [], { passSignal: true, staleWhileRevalidate: true, dedupKey: PROFILES_KEY });
  const byHost = useMemo(() => new Map((result.data?.profiles || []).map((profile) => [profile.hostId, profile])), [result.data]);
  return { byHost, loading: result.loading, error: result.error, reload: result.reload };
}

/** Whole days from today to the expiry day: 0 is today, negative is past. */
export function daysUntil(day: string | undefined, now = new Date()) {
  if (!day || !/^\d{4}-\d{2}-\d{2}$/.test(day)) return undefined;
  const [year, month, date] = day.split("-").map(Number);
  const target = new Date(year, month - 1, date).getTime();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  return Math.round((target - today) / 86_400_000);
}

/** A small chip in the host list once expiry is within a month. */
export function ExpiryChip({ profile }: { profile?: HostProfile }) {
  const { t } = useI18n();
  const days = daysUntil(profile?.expiresOn);
  if (days === undefined || days > 30) return null;
  const urgent = days <= 7;
  const text = days < 0 ? t("hostProfile.expiredDAgo", { n: -days }) : days === 0 ? t("hostProfile.expiresToday") : t("hostProfile.expiresInD", { n: days });
  return (
    <span title={t("hostProfile.expiresOn", { day: profile?.expiresOn || "" })} className={cn("inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-micro", urgent ? "bg-destructive/10 text-destructive" : "bg-warning/15 text-warning")}>
      <CalendarClock className="h-3 w-3" />{text}
    </span>
  );
}

const field = "h-9 w-full rounded-md border border-input bg-card px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring";

/** What the operator records about a host: expiry, provider, renewal link, owner, note. */
export function HostProfileCard({ hostId, isAdmin }: { hostId: string; isAdmin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const profiles = useHostProfiles();
  const saved = profiles.byHost.get(hostId);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState<HostProfile>({ hostId });
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!editing) setDraft(saved || { hostId });
  }, [saved, editing, hostId]);

  async function save() {
    const renewUrl = (draft.renewUrl || "").trim();
    if (renewUrl && !/^https?:\/\//i.test(renewUrl)) {
      toast(t("inspectionFixes.renewUrlInvalid"), t("inspectionFixes.renewUrlInvalidHint"));
      return;
    }
    setBusy(true);
    try {
      await v8Api.call("PUT", `/api/v8/hosts/${encodeURIComponent(hostId)}/profile`, { expiresOn: draft.expiresOn || "", provider: draft.provider || "", renewUrl, owner: draft.owner || "", note: draft.note || "" });
      invalidateAsyncCache((key) => key.includes(PROFILES_KEY));
      profiles.reload();
      setEditing(false);
      toast(t("hostProfile.saved"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const days = daysUntil(saved?.expiresOn);
  const set = (patch: Partial<HostProfile>) => setDraft((current) => ({ ...current, ...patch }));
  const empty = !saved || !(saved.expiresOn || saved.provider || saved.renewUrl || saved.owner || saved.note);

  return (
    <section className="rounded-xl border p-4">
      <div className="mb-3 flex items-center gap-2">
        <h3 className="text-sm font-semibold">{t("hostProfile.hostProfile")}</h3>
        <span className="text-xs text-muted-foreground">{t("hostProfile.reminds30DaysAhead")}</span>
        {isAdmin && !editing && <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setEditing(true)}><Pencil className="h-3.5 w-3.5" />{t("hostProfile.edit")}</Button>}
      </div>
      {editing ? (
        <form className="grid gap-3 sm:grid-cols-2" onSubmit={(event) => { event.preventDefault(); void save(); }}>
          <label className="space-y-1 text-sm"><span className="text-xs text-muted-foreground">{t("hostProfile.expiresOn2")}</span><Input type="date" className={field} value={draft.expiresOn || ""} onChange={(event) => set({ expiresOn: event.target.value })} /></label>
          <label className="space-y-1 text-sm"><span className="text-xs text-muted-foreground">{t("hostProfile.provider")}</span><Input className={field} maxLength={80} placeholder={t("hostProfile.eGAwsHetzner")} value={draft.provider || ""} onChange={(event) => set({ provider: event.target.value })} /></label>
          <label className="space-y-1 text-sm"><span className="text-xs text-muted-foreground">{t("hostProfile.renewalLink")}</span><Input type="url" className={field} maxLength={1000} placeholder="https://" value={draft.renewUrl || ""} onChange={(event) => set({ renewUrl: event.target.value })} /></label>
          <label className="space-y-1 text-sm"><span className="text-xs text-muted-foreground">{t("hostProfile.owner")}</span><Input className={field} maxLength={80} value={draft.owner || ""} onChange={(event) => set({ owner: event.target.value })} /></label>
          <label className="space-y-1 text-sm sm:col-span-2"><span className="text-xs text-muted-foreground">{t("hostProfile.note")}</span><Textarea rows={3} maxLength={2000} value={draft.note || ""} onChange={(event) => set({ note: event.target.value })} /></label>
          <div className="flex justify-end gap-2 sm:col-span-2">
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setEditing(false)}><X className="h-4 w-4" />{t("common.cancel")}</Button>
            <Button type="submit" size="sm" disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("hostProfile.save")}</Button>
          </div>
        </form>
      ) : empty ? (
        <p className="text-sm text-muted-foreground">{isAdmin ? t("hostProfile.nothingRecordedYetWith") : t("hostProfile.nothingRecordedYet")}</p>
      ) : (
        <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
          <div><dt className="text-xs text-muted-foreground">{t("hostProfile.expiresOn2")}</dt><dd className="flex flex-wrap items-center gap-2">{saved?.expiresOn || "—"}{days !== undefined && <span className={cn("text-xs", days <= 7 ? "text-destructive" : days <= 30 ? "text-warning" : "text-muted-foreground")}>{days < 0 ? t("hostProfile.daysAgo", { n: -days }) : days === 0 ? t("hostProfile.today") : t("hostProfile.daysLeft", { n: days })}</span>}</dd></div>
          <div><dt className="text-xs text-muted-foreground">{t("hostProfile.provider")}</dt><dd>{saved?.provider || "—"}</dd></div>
          <div><dt className="text-xs text-muted-foreground">{t("hostProfile.renewalLink")}</dt><dd className="min-w-0">{saved?.renewUrl ? (/^https?:\/\//i.test(saved.renewUrl.trim()) ? <a href={saved.renewUrl.trim()} target="_blank" rel="noreferrer noopener" className="inline-flex max-w-full items-center gap-1 truncate text-primary hover:underline"><span className="truncate">{saved.renewUrl}</span><ExternalLink className="h-3 w-3 shrink-0" /></a> : <span className="truncate">{saved.renewUrl}</span>) : "—"}</dd></div>
          <div><dt className="text-xs text-muted-foreground">{t("hostProfile.owner")}</dt><dd>{saved?.owner || "—"}</dd></div>
          {saved?.note && <div className="sm:col-span-2"><dt className="text-xs text-muted-foreground">{t("hostProfile.note")}</dt><dd className="whitespace-pre-wrap break-words">{saved.note}</dd></div>}
        </dl>
      )}
    </section>
  );
}
