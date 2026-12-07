import { lazy, Suspense, useEffect, useState } from "react";
import { ChevronUp, TerminalSquare } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { useNativeEvent } from "@/desktop/native";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/drop-terminal";
import { translate } from "@/i18n";

const TerminalPage = lazy(() => import("@/pages/terminal-page").then((module) => ({ default: module.TerminalPage })));

const HOST_KEY = "server-panel:drop-terminal-host";

function readHost() {
  try {
    return localStorage.getItem(HOST_KEY) || "";
  } catch {
    return "";
  }
}

/**
 * A terminal that slides down from the top of the client (F12 inside the
 * client, or the global shortcut from anywhere) to run a command and slide
 * away. Its sessions stay connected while it is hidden.
 */
export function DropTerminal() {
  const [open, setOpen] = useState(false);
  const [mounted, setMounted] = useState(false);
  const [hostId, setHostId] = useState(readHost);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const list = (hosts.data?.hosts || []).filter((host) => host.enabled !== false);
  const chosen = list.some((host) => host.id === hostId) ? hostId : list[0]?.id || "";
  useNativeEvent("dropTerminal", (event) => setOpen((value) => (event.toggle === true ? !value : true)));
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "F12" || event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return;
      event.preventDefault();
      event.stopPropagation();
      setOpen((value) => !value);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  useEffect(() => { if (open) setMounted(true); }, [open]);
  useEffect(() => {
    if (!open) return;
    // Focus the terminal once it has slid in.
    const timer = window.setTimeout(() => (document.querySelector(".drop-terminal .xterm-helper-textarea") as HTMLTextAreaElement | null)?.focus(), 220);
    return () => window.clearTimeout(timer);
  }, [open, chosen]);
  function pick(id: string) {
    setHostId(id);
    try {
      localStorage.setItem(HOST_KEY, id);
    } catch {
      // The choice still holds for this run.
    }
  }
  if (!mounted) return null;
  return (
    <div
      className={cn("drop-terminal fixed inset-x-0 top-0 z-[60] flex h-[46vh] min-h-64 flex-col border-b bg-background shadow-2xl transition-transform duration-200 ease-out", open ? "translate-y-0" : "pointer-events-none -translate-y-full")}
      aria-hidden={!open}
      role="dialog"
      aria-label={translate("dropTerminal.dropDownTerminal")}
    >
      <div className="flex h-9 shrink-0 items-center gap-2 border-b px-3 text-xs">
        <TerminalSquare className="h-4 w-4 text-primary" />
        <Select aria-label={translate("dropTerminal.host")} value={chosen} onChange={(event) => pick(event.target.value)} className="w-auto h-7 rounded-md border bg-background px-2">
          {list.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
        </Select>
        <span className="text-muted-foreground">{translate("dropTerminal.f12HidesItSessions")}</span>
        <PlainButton type="button" className="ml-auto inline-flex h-7 items-center gap-1 rounded-md px-2 hover:bg-muted" onClick={() => setOpen(false)}><ChevronUp className="h-4 w-4" />{translate("dropTerminal.hide")}</PlainButton>
      </div>
      <div className="min-h-0 flex-1 overflow-hidden p-2">
        {chosen ? (
          <WorkbenchVisibilityProvider path={`/drop-terminal/${chosen}`} active={open} focused={open}>
            <Suspense fallback={null}>
              <TerminalPage key={chosen} hostId={chosen} compact />
            </Suspense>
          </WorkbenchVisibilityProvider>
        ) : <p className="p-4 text-sm text-muted-foreground">{translate("dropTerminal.noServersYet")}</p>}
      </div>
    </div>
  );
}
