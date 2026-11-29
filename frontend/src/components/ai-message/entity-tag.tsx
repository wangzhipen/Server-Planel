// An object named in an answer (plan I3). A host is the panel's usual host
// link: its state on hover and the host menu on right click. A container,
// website or alert is a tag that opens its page, with a right-click menu to
// open it, ask the assistant about it or copy its name and ID.
import "@/i18n/pages/ai-entity";
import type { ReactNode } from "react";
import { BellRing, Box, ExternalLink, Globe, Sparkles } from "lucide-react";
import { ContainerHover } from "@/components/container-card";
import { HostLink } from "@/components/host-link";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { askAI } from "@/lib/ask-ai";
import { openAppPath } from "@/lib/app-navigate";
import { openContextMenu } from "@/lib/context-menu";
import { copyItem } from "@/lib/entity-menus";
import type { EntityTarget } from "@/lib/panel-links";

const icons = { container: Box, site: Globe, alert: BellRing } as const;

export function EntityTag({ target, children }: { target: EntityTarget; children: ReactNode }) {
  const { t } = useI18n();
  if (target.kind === "host") return <HostLink hostId={target.id} name={typeof children === "string" ? children : undefined} className="font-medium text-primary">{children}</HostLink>;
  const Icon = icons[target.kind];
  const name = typeof children === "string" ? children : target.id;
  const menu = (event: React.MouseEvent) => {
    event.preventDefault();
    openContextMenu(event, [
      { label: t("aiEntity.open"), icon: <ExternalLink className="h-4 w-4" />, onSelect: () => openAppPath(target.path) },
      { label: t("aiEntity.ask"), icon: <Sparkles className="h-4 w-4" />, onSelect: () => askAI({ prompt: t("aiEntity.askPrompt", { kind: t(`aiEntity.kind.${target.kind}`), name, id: target.id }), hostId: target.hostId }) },
      "separator",
      copyItem(t("aiEntity.copyName"), name),
      copyItem(t("aiEntity.copyId"), target.id),
    ], name);
  };
  const tag = (
    <PlainButton type="button" title={target.kind === "container" ? undefined : `${t(`aiEntity.kind.${target.kind}`)} · ${target.id}`} onClick={() => openAppPath(target.path)} onContextMenu={menu} className="mx-0.5 inline-flex max-w-full items-center gap-1 rounded-md bg-muted px-1.5 py-0.5 align-baseline text-[.92em] font-medium hover:bg-accent hover:text-primary">
      <Icon className="h-3 w-3 shrink-0 text-muted-foreground" />
      <span className="truncate">{children}</span>
    </PlainButton>
  );
  return target.kind === "container" && target.hostId ? <ContainerHover hostId={target.hostId} container={target.id}>{tag}</ContainerHover> : tag;
}
