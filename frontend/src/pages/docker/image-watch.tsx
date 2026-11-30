// The daily image check (internal/web/image_watch.go): what it found for a
// host, and its switch.
import { useEffect, useState } from "react";
import { v8Api } from "@/api/v8";
import { Checkbox } from "@/components/ui/checkbox";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/batch466";

export type ImageWatch = { enabled: boolean; canEdit: boolean; checkedAt: string; error: string; updates: { image: string; id: string }[]; unchecked: { image: string; error: string }[] };

/** All names of an image row: further ones are listed behind its tag. */
export const imageNames = (row: { repository: string; tag: string }) => String(row.tag || "").split(/,\s*/).map((tag, index) => (index ? tag : `${row.repository}:${tag}`));

/** Whether a check should have got an answer for an image and did not. */
export const unanswered = (error?: string) => Boolean(error) && error !== "pinned or local image" && error !== "built locally, not pulled from a registry";

const path = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/docker/image-watch`;

/** The last daily result of a host; undefined until it is read. */
export function useImageWatch(hostId: string, ready: boolean) {
  const [found, setFound] = useState<{ hostId: string; value: ImageWatch } | null>(null);
  useEffect(() => {
    if (!hostId || !ready) return;
    const controller = new AbortController();
    // Only badges depend on it: without an answer there are none.
    v8Api.call<ImageWatch>("GET", path(hostId), undefined, { signal: controller.signal }).then((value) => setFound({ hostId, value })).catch(() => undefined);
    return () => controller.abort();
  }, [hostId, ready]);
  return { value: found?.hostId === hostId ? found.value : undefined, set: (value: ImageWatch) => setFound({ hostId, value }) };
}

export function ImageWatchLine({ hostId, watch }: { hostId: string; watch: ReturnType<typeof useImageWatch> }) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const value = watch.value;
  if (!value) return null;
  async function toggle(enabled: boolean) {
    setBusy(true);
    setProblem("");
    try {
      watch.set(await v8Api.call<ImageWatch>("PUT", path(hostId), { enabled }));
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mb-3 space-y-1 text-sm">
      <label className="flex items-start gap-2">
        <Checkbox className="mt-0.5" checked={value.enabled} disabled={busy || !value.canEdit} onChange={(event) => void toggle(event.target.checked)} />{t("imageWatch.enabled")}
      </label>
      {value.enabled && (
        <p className="text-xs text-muted-foreground">
          {value.checkedAt ? t("imageWatch.checked", { time: formatTimestamp(value.checkedAt) }) : t("imageWatch.never")}
          {value.updates.length ? ` · ${t("imageWatch.found", { count: value.updates.length })}` : ""}
        </p>
      )}
      {value.enabled && value.unchecked.length > 0 && (
        <details className="text-xs text-warning">
          <summary className="cursor-pointer">{t("imageWatch.unchecked", { count: value.unchecked.length })}</summary>
          <ul className="mt-1 space-y-0.5 text-muted-foreground">{value.unchecked.map((item) => <li key={item.image} className="break-all"><span className="font-mono">{item.image}</span> · {item.error}</li>)}</ul>
          <p className="mt-1 text-muted-foreground">{t("imageWatch.uncheckedHint")}</p>
        </details>
      )}
      {value.enabled && value.error && <p className="break-words text-xs text-warning">{t("imageWatch.failed", { error: value.error })}</p>}
      {problem && <p role="alert" className="text-destructive">{problem}</p>}
    </div>
  );
}
