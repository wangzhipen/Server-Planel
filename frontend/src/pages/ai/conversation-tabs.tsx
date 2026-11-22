// Several conversations at once (DA5): what each conversation's run is doing
// (a dot in the chat list and on the tabs), and in the client a tab for each
// conversation opened, so one can be followed while others run on.
import "@/i18n/pages/ai-sessions";
import { useEffect, useMemo, useRef, useState } from "react";
import { Loader2, Plus, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { PlainButton } from "@/components/ui/plain-button";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { parseRuns } from "@/lib/ai-runs";
import { addTab, closeTab, markSeen, readSeen, readTabs, sessionStates, setViewingConversation, writeTabs, type SessionState } from "@/lib/ai-sessions";
import { cn } from "@/lib/utils";

const BUSY_POLL_MS = 5_000;
const IDLE_POLL_MS = 30_000;

/** Each conversation's state, polled faster while one is at work. */
export function useSessionStates(conversationId: string, sending: boolean) {
  const [tick, setTick] = useState(0);
  const [seenVersion, setSeenVersion] = useState(0);
  const runs = useV8Query("ai-session-states", () => v8Api.call<unknown>("GET", "/api/v8/ai/run-history?limit=40").then(parseRuns), [], { refresh: tick, retry: 0, staleWhileRevalidate: true });
  // eslint-disable-next-line react-hooks/exhaustive-deps -- seenVersion re-reads the stored marks
  const states = useMemo(() => sessionStates(runs.data || [], readSeen(), Date.now()), [runs.data, seenVersion]);
  const busy = [...states.values()].some((state) => state === "running" || state === "waiting");
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), busy ? BUSY_POLL_MS : IDLE_POLL_MS);
    return () => window.clearInterval(timer);
  }, [busy]);
  // A turn that starts or ends here shows at once.
  const last = useRef(sending);
  useEffect(() => {
    if (last.current !== sending) setTick((value) => value + 1);
    last.current = sending;
  }, [sending]);
  // What the person has on screen counts as seen, and the notices know it.
  const shown = states.get(conversationId);
  useEffect(() => {
    setViewingConversation(conversationId);
    if (conversationId) {
      markSeen(conversationId);
      setSeenVersion((value) => value + 1);
    }
  }, [conversationId, shown]);
  useEffect(() => () => setViewingConversation(""), []);
  return states;
}

const dotClass: Record<SessionState, string> = { running: "", waiting: "bg-warning", done: "bg-success", failed: "bg-destructive" };

/** A conversation's state as a small mark; nothing when there is no news. */
export function SessionDot({ state, className }: { state?: SessionState; className?: string }) {
  const { t } = useI18n();
  if (!state) return null;
  const label = t(`aiSessions.states.${state}`);
  if (state === "running") return <span role="img" aria-label={label} title={label} className={cn("shrink-0", className)}><Loader2 className="h-3 w-3 animate-spin text-primary" /></span>;
  return <span role="img" aria-label={label} title={label} className={cn("h-2 w-2 shrink-0 rounded-full", dotClass[state], className)} />;
}

/** The client's open conversations, kept across restarts. */
export function useConversationTabs(conversationId: string, states: ReadonlyMap<string, SessionState>) {
  const [tabs, setTabs] = useState<string[]>(readTabs);
  useEffect(() => {
    if (!conversationId) return;
    setTabs((current) => {
      const next = addTab(current, conversationId, states);
      if (next.length !== current.length || next.some((tab, index) => tab !== current[index])) writeTabs(next);
      return next;
    });
    // The states only decide which tab makes room; a change of them alone adds nothing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conversationId]);
  function close(id: string): string | undefined {
    const result = closeTab(tabs, id, conversationId);
    setTabs(result.tabs);
    writeTabs(result.tabs);
    return result.show;
  }
  /** A conversation that no longer exists loses its tab. */
  function prune(existing: ReadonlySet<string>) {
    const kept = tabs.filter((tab) => existing.has(tab) || tab === conversationId);
    if (kept.length !== tabs.length) {
      setTabs(kept);
      writeTabs(kept);
    }
  }
  return { tabs, close, prune };
}

export function ConversationTabs({ tabs, active, titles, states, onOpen, onClose, onNew }: { tabs: string[]; active: string; titles: ReadonlyMap<string, string>; states: ReadonlyMap<string, SessionState>; onOpen: (id: string) => void; onClose: (id: string) => void; onNew: () => void }) {
  const { t } = useI18n();
  return (
    <div role="tablist" aria-label={t("aiSessions.tabs")} data-testid="ai-conversation-tabs" className="no-scrollbar flex h-9 shrink-0 items-end gap-0.5 overflow-x-auto overflow-y-hidden border-b border-border/70 px-2">
      {tabs.map((id) => {
        const selected = id === active;
        const title = titles.get(id) || t("aiSessions.untitled");
        return (
          <div key={id} role="presentation" className={cn("group flex h-8 min-w-[7rem] max-w-[13rem] shrink items-center gap-1.5 rounded-t-md border border-b-0 pl-2.5 pr-1 text-xs", selected ? "border-border/70 bg-card font-medium text-foreground" : "border-transparent text-muted-foreground hover:bg-muted/60 hover:text-foreground")}>
            <PlainButton type="button" role="tab" aria-selected={selected} className="flex min-w-0 flex-1 items-center gap-1.5 text-left md:min-h-0" title={title} onClick={() => onOpen(id)}>
              <SessionDot state={states.get(id)} />
              <span className="truncate">{title}</span>
            </PlainButton>
            <PlainButton type="button" className={cn("grid h-5 w-5 shrink-0 place-items-center rounded text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0", selected ? "" : "opacity-0 focus-visible:opacity-100 group-hover:opacity-100")} aria-label={t("aiSessions.closeTab")} title={t("aiSessions.closeTab")} onClick={() => onClose(id)}>
              <X className="h-3 w-3" />
            </PlainButton>
          </div>
        );
      })}
      <PlainButton type="button" className="mb-1 grid h-7 w-7 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0" aria-label={t("aiSessions.newTab")} title={t("aiSessions.newTab")} onClick={onNew}>
        <Plus className="h-3.5 w-3.5" />
      </PlainButton>
    </div>
  );
}
