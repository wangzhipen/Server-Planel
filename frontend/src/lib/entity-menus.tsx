import type { DragEvent } from "react";
import { Copy, FolderOpen, Gauge, Server, SquareTerminal } from "lucide-react";
import { localize } from "@/i18n";
import { openAppPath } from "@/lib/app-navigate";
import { copyText } from "@/lib/clipboard";
import type { ContextMenuItem } from "@/lib/context-menu";
import "@/i18n/pages/entity-menus";
import { translate } from "@/i18n";

// Menu items and drag data shared by every place an entity appears, so a
// host offers the same right-click actions in a table, a link or a card.

const icon = "h-4 w-4";

export function copyItem(label: string, value: string | undefined): ContextMenuItem | null {
  return value ? { label, icon: <Copy className={icon} />, onSelect: () => void copyText(value) } : null;
}

export function hostMenuItems(hostId: string, name?: string, address?: string): Array<ContextMenuItem | null> {
  const go = (page: string) => () => openAppPath(`/hosts/${encodeURIComponent(hostId)}/${page}`);
  return [
    { label: translate("entityMenus.openDetails"), icon: <Server className={icon} />, onSelect: go("overview") },
    { label: translate("entityMenus.openTerminal"), icon: <SquareTerminal className={icon} />, onSelect: go("terminal") },
    { label: translate("entityMenus.files"), icon: <FolderOpen className={icon} />, onSelect: go("files") },
    { label: translate("entityMenus.monitoring"), icon: <Gauge className={icon} />, onSelect: go("monitoring") },
    "separator",
    copyItem(translate("entityMenus.copyName"), name),
    copyItem(translate("entityMenus.copyAddress"), address),
    copyItem(translate("entityMenus.copyId"), hostId),
  ];
}

/** A host being dragged: drop it on the drop bar to open its terminal or files. */
export const HOST_DRAG_TYPE = "application/x-server-panel-host";

export function startHostDrag(event: DragEvent, hostId: string, name?: string) {
  event.dataTransfer.setData(HOST_DRAG_TYPE, JSON.stringify({ hostId, name: name || "" }));
  event.dataTransfer.setData("text/plain", name || hostId);
  event.dataTransfer.effectAllowed = "copyLink";
}

export function draggedHost(data: Pick<DataTransfer, "getData">): { hostId: string; name: string } | null {
  try {
    const value = JSON.parse(data.getData(HOST_DRAG_TYPE) || "null");
    return value && typeof value.hostId === "string" && value.hostId ? { hostId: value.hostId, name: typeof value.name === "string" ? value.name : "" } : null;
  } catch {
    return null;
  }
}

export function isHostDrag(data: Pick<DataTransfer, "types"> | null | undefined) {
  return Boolean(data && Array.from(data.types).includes(HOST_DRAG_TYPE));
}
