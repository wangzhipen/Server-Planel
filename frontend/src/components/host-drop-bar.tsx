import { useEffect, useState, type DragEvent } from "react";
import { FolderOpen, Gauge, SquareTerminal } from "lucide-react";
import { useI18n } from "@/i18n";
import { openAppPath } from "@/lib/app-navigate";
import { draggedHost, isHostDrag } from "@/lib/entity-menus";
import { cn } from "@/lib/utils";
import "@/i18n/pages/host-drop-bar";

/**
 * While a host is being dragged (from a list, a link or a card), a bar at
 * the bottom offers where to drop it: its terminal, files or monitoring.
 */
export function HostDropBar() {
  const { t } = useI18n();
  const [dragging, setDragging] = useState(false);
  const [over, setOver] = useState("");
  useEffect(() => {
    const start = (event: globalThis.DragEvent) => { if (isHostDrag(event.dataTransfer)) setDragging(true); };
    const end = () => { setDragging(false); setOver(""); };
    document.addEventListener("dragstart", start);
    document.addEventListener("dragend", end);
    document.addEventListener("drop", end);
    return () => {
      document.removeEventListener("dragstart", start);
      document.removeEventListener("dragend", end);
      document.removeEventListener("drop", end);
    };
  }, []);
  if (!dragging) return null;
  const targets = [
    ["terminal", SquareTerminal, t("hostDropBar.openTerminal")],
    ["files", FolderOpen, t("hostDropBar.files")],
    ["monitoring", Gauge, t("hostDropBar.monitoring")],
  ] as const;
  const accept = (event: DragEvent, page: string) => {
    if (!isHostDrag(event.dataTransfer)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
    setOver(page);
  };
  const drop = (event: DragEvent, page: string) => {
    const host = draggedHost(event.dataTransfer);
    event.preventDefault();
    setDragging(false);
    setOver("");
    if (host) openAppPath(`/hosts/${encodeURIComponent(host.hostId)}/${page}`);
  };
  return (
    <div role="region" aria-label={t("hostDropBar.dropToOpen")} className="fixed bottom-6 left-1/2 z-[270] flex -translate-x-1/2 gap-2 rounded-2xl border bg-background/95 p-2 shadow-elev3 backdrop-blur">
      {targets.map(([page, Icon, label]) => (
        <div
          key={page}
          onDragEnter={(event) => accept(event, page)}
          onDragOver={(event) => accept(event, page)}
          onDragLeave={() => setOver((value) => value === page ? "" : value)}
          onDrop={(event) => drop(event, page)}
          className={cn("flex h-16 w-28 flex-col items-center justify-center gap-1 rounded-xl border-2 border-dashed text-xs transition-colors", over === page ? "border-primary bg-primary/10 text-primary" : "border-border text-muted-foreground")}
        >
          <Icon className="h-5 w-5" />
          {label}
        </div>
      ))}
    </div>
  );
}
