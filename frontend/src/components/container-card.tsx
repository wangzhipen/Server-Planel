import "@/i18n/pages/container-card";
import type { ReactNode } from "react";
import { Box } from "lucide-react";
import { v8Api } from "@/api/v8";
import { HoverCard, useHoverCard } from "@/components/hover-card";
import { Badge } from "@/components/ui/badge";
import { PlainButton } from "@/components/ui/plain-button";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { openAppPath } from "@/lib/app-navigate";

type Item = { containerId: string; name?: string; image?: string; status?: string; ports?: string };

/** The container a full ID, a short one or a name stands for. */
export function findContainer(items: readonly Item[] | undefined, ref: string): Item | undefined {
  const name = ref.replace(/^\//, "");
  return items?.find((item) => item.containerId === ref || (item.name || "").replace(/^\//, "") === name) || (ref.length >= 12 ? items?.find((item) => item.containerId.startsWith(ref) || ref.startsWith(item.containerId)) : undefined);
}

/** A container named anywhere in the panel: its state on hover. The element
 * inside keeps its own click. */
export function ContainerHover({ hostId, container, children }: { hostId: string; container: string; children: ReactNode }) {
  const card = useHoverCard<HTMLSpanElement>();
  return (
    <span ref={card.trigger} {...card.events} onClick={card.close}>
      {children}
      {card.anchor && <Card hostId={hostId} container={container} anchor={card.anchor} onEnter={card.keep} onLeave={card.hide} onPicked={card.close} />}
    </span>
  );
}

function Card({ hostId, container, anchor, onEnter, onLeave, onPicked }: { hostId: string; container: string; anchor: DOMRect; onEnter: () => void; onLeave: () => void; onPicked: () => void }) {
  const { t } = useI18n();
  const snapshot = useV8Query((signal) => v8Api.getDockerSnapshot(hostId, { signal }), [hostId], { passSignal: true, dedupKey: `container-card:${hostId}`, cacheTtlMs: 15000, retry: 0 });
  const item = findContainer(snapshot.data?.containers as Item[] | undefined, container);
  const name = (item?.name || container).replace(/^\//, "");
  const up = (item?.status || "").toLowerCase().includes("up");
  return (
    <HoverCard anchor={anchor} label={name} onEnter={onEnter} onLeave={onLeave}>
      <div className="flex items-center gap-2">
        <Box className="h-4 w-4 shrink-0 text-primary" />
        <span className="min-w-0 flex-1 truncate font-medium">{name}</span>
        {item?.status ? <Badge variant={up ? "success" : "warning"}>{statusLabel(item.status, t)}</Badge> : null}
      </div>
      {item ? (
        <dl className="mt-2 grid grid-cols-[3rem_1fr] gap-x-2 gap-y-1 text-xs">
          <dt className="text-muted-foreground">{t("containerCard.image")}</dt><dd className="truncate font-mono" title={item.image}>{item.image || "—"}</dd>
          <dt className="text-muted-foreground">{t("containerCard.ports")}</dt><dd className="line-clamp-2 break-all font-mono">{item.ports || "—"}</dd>
        </dl>
      ) : <p className="mt-2 text-xs text-muted-foreground">{t(snapshot.data ? "containerCard.gone" : snapshot.error ? "containerCard.failed" : "containerCard.loading")}</p>}
      {item && <PlainButton type="button" className="mt-2 w-full rounded-md border-t pt-2 text-center text-xs text-muted-foreground hover:text-primary" onClick={() => { onPicked(); openAppPath(`/hosts/${encodeURIComponent(hostId)}/docker?open=${encodeURIComponent(item.containerId)}`); }}>{t("containerCard.open")}</PlainButton>}
    </HoverCard>
  );
}
