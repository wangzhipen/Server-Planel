import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { CornerDownLeft, FolderOpen, Plus, Search, Server, Sparkles, TerminalSquare } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { APP_ROUTES } from "@/app/routes";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { askAI } from "@/lib/ask-ai";
import { recentFirst, readRecentChoices, rememberChoice } from "@/lib/palette-recent";

type Item = { id: string; group: string; label: string; hint?: string; keywords: string; icon: ReactNode; path: string };

/** The host of the page in view (/hosts/{id}/…), so a question is about it. */
function currentHostId() {
  const match = /^\/hosts\/([^/?#]+)/.exec(window.location.pathname);
  return match ? decodeURIComponent(match[1]) : undefined;
}

/** Ctrl/⌘+K: ask the AI anything, or jump to any page, host workspace or common action. */
export function CommandPalette({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const listRef = useRef<HTMLUListElement | null>(null);
  const chosenRef = useRef(false);
  const [recent, setRecent] = useState<string[]>([]);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === "k") {
        // The terminal keeps Ctrl+K (readline: kill to end of line).
        if ((event.target as HTMLElement | null)?.closest?.(".xterm")) return;
        event.preventDefault();
        setOpen((value) => !value);
      }
    };
    const onOpen = (event: Event) => setOpen((value) => (event as CustomEvent<{ toggle?: boolean } | null>).detail?.toggle ? !value : true);
    window.addEventListener("keydown", onKey);
    window.addEventListener("server-panel:command-palette", onOpen);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("server-panel:command-palette", onOpen);
    };
  }, []);
  useEffect(() => {
    if (open) { setQuery(""); setIndex(0); setRecent(readRecentChoices()); return; }
    window.dispatchEvent(new CustomEvent("server-panel:command-palette-closed", { detail: { chosen: chosenRef.current } }));
    chosenRef.current = false;
  }, [open]);

  const items = useMemo<Item[]>(() => {
    const pages: Item[] = APP_ROUTES.filter((route) => !route.navHidden && !route.requiresHost).map((route) => {
      const Icon = route.icon;
      return { id: `page:${route.key}`, group: tx("页面", "Pages"), label: t(route.labelKey), hint: t(route.descriptionKey), keywords: `${route.key} ${route.path}`, icon: <Icon />, path: route.path };
    });
    const actions: Item[] = [
      { id: "new:site", group: tx("快捷操作", "Actions"), label: tx("创建网站", "New website"), keywords: "site website nginx new", icon: <Plus />, path: "/websites" },
      { id: "new:cron", group: tx("快捷操作", "Actions"), label: tx("新建定时任务", "New scheduled task"), keywords: "cron task schedule", icon: <Plus />, path: "/cron" },
      { id: "new:probe", group: tx("快捷操作", "Actions"), label: tx("新建拨测", "New probe"), keywords: "probe monitor uptime", icon: <Plus />, path: "/probe" },
      { id: "new:backup", group: tx("快捷操作", "Actions"), label: tx("立即备份", "Back up now"), keywords: "backup", icon: <Plus />, path: "/backups" },
      { id: "new:host", group: tx("快捷操作", "Actions"), label: tx("添加服务器", "Add server"), keywords: "host server agent add", icon: <Plus />, path: "/hosts" },
    ];
    const hostItems: Item[] = (hosts.data?.hosts || []).flatMap((host) => {
      const name = host.name || host.address || host.id;
      const base = `/hosts/${encodeURIComponent(host.id)}`;
      const keywords = `${name} ${host.address || ""}`;
      return [
        { id: `host:${host.id}`, group: tx("服务器", "Servers"), label: name, hint: host.address, keywords, icon: <Server />, path: `${base}/overview` },
        { id: `host:${host.id}:terminal`, group: tx("服务器", "Servers"), label: `${name} · ${tx("终端", "Terminal")}`, keywords: `${keywords} terminal shell ssh`, icon: <TerminalSquare />, path: `${base}/terminal` },
        { id: `host:${host.id}:files`, group: tx("服务器", "Servers"), label: `${name} · ${tx("文件", "Files")}`, keywords: `${keywords} files`, icon: <FolderOpen />, path: `${base}/files` },
      ];
    });
    return [...pages, ...actions, ...hostItems];
  }, [hosts.data, t, tx]);

  const filtered = useMemo(() => {
    const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (!words.length) return recentFirst(items, recent, tx("最近使用", "Recent"), (item) => !item.id.includes(":terminal") && !item.id.includes(":files")).slice(0, 40);
    const matches = items.filter((item) => {
      const text = `${item.label} ${item.hint || ""} ${item.keywords}`.toLowerCase();
      return words.every((word) => text.includes(word));
    }).slice(0, 40);
    // A question goes to the AI: first when nothing matches or it reads like
    // a sentence, last otherwise.
    const ask: Item = { id: "ask-ai", group: tx("问 AI", "Ask AI"), label: tx("问 AI：{q}", "Ask AI: {q}", { q: query.trim() }), hint: currentHostId() ? tx("针对当前主机", "about this host") : undefined, keywords: "", icon: <Sparkles />, path: "" };
    const sentence = query.trim().length >= 24 || /[?？吗么呢怎为何]/.test(query);
    return !matches.length || sentence ? [ask, ...matches] : [...matches, ask];
  }, [items, query, recent, tx]);

  useEffect(() => { setIndex(0); }, [query]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${index}"]`)?.scrollIntoView({ block: "nearest" });
  }, [index]);

  function choose(item: Item | undefined) {
    if (!item) return;
    chosenRef.current = true;
    setOpen(false);
    if (item.id === "ask-ai") {
      askAI({ prompt: query.trim(), hostId: currentHostId() });
      return;
    }
    rememberChoice(item.id);
    onNavigate(item.path);
  }

  let lastGroup = "";
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="top-[15%] max-w-xl translate-y-0 gap-0 overflow-hidden p-0">
        <DialogTitle className="sr-only">{tx("快速跳转", "Quick jump")}</DialogTitle>
        <div className="flex items-center gap-2 border-b pl-4 pr-12">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <input
            autoFocus
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "ArrowDown") { event.preventDefault(); setIndex((value) => Math.min(filtered.length - 1, value + 1)); }
              else if (event.key === "ArrowUp") { event.preventDefault(); setIndex((value) => Math.max(0, value - 1)); }
              else if (event.key === "Enter") { event.preventDefault(); choose(filtered[index]); }
            }}
            placeholder={tx("问 AI，或搜索页面、服务器、操作…", "Ask the AI, or search pages, servers, actions…")}
            className="field-bare h-12 w-full border-0 bg-transparent text-sm"
          />
        </div>
        <ul ref={listRef} className="max-h-[60vh] overflow-y-auto p-1.5" role="listbox">
          {filtered.map((item, position) => {
            const header = item.group !== lastGroup ? item.group : "";
            lastGroup = item.group;
            return (
              <li key={`${item.group}:${item.id}`}>
                {header && <p className="px-2.5 pb-1 pt-2 text-xs font-medium text-muted-foreground">{header}</p>}
                <button
                  type="button"
                  role="option"
                  aria-selected={position === index}
                  data-index={position}
                  onMouseMove={() => setIndex(position)}
                  onClick={() => choose(item)}
                  className={cn("flex w-full items-center gap-3 rounded-lg px-2.5 py-2 text-left text-sm", position === index ? "bg-primary/10" : "hover:bg-muted")}
                >
                  <span className="grid h-4 w-4 shrink-0 place-items-center text-muted-foreground [&>svg]:h-4 [&>svg]:w-4">{item.icon}</span>
                  <span className="min-w-0 flex-1 truncate">{item.label}</span>
                  {item.hint && <span className="hidden max-w-[45%] truncate text-xs text-muted-foreground sm:block">{item.hint}</span>}
                  {position === index && <CornerDownLeft className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                </button>
              </li>
            );
          })}
          {!filtered.length && <li className="py-10 text-center text-sm text-muted-foreground">{tx("没有匹配的结果", "No matches")}</li>}
        </ul>
        <div className="flex items-center gap-3 border-t px-4 py-2 text-[11px] text-muted-foreground">
          <span>↑↓ {tx("选择", "move")}</span><span>Enter {tx("打开", "open")}</span><span className="ml-auto">Ctrl / ⌘ + K</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
