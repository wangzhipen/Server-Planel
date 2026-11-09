import { useEffect, useRef, useState } from "react";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";

type Tx = (zh: string, en: string) => string;

/** g then a letter: the module it jumps to. */
export const goKeys: Array<[string, string, (tx: Tx) => string]> = [
  ["d", "/", (tx) => tx("仪表盘", "Dashboard")],
  ["h", "/hosts", (tx) => tx("服务器", "Servers")],
  ["m", "/monitor", (tx) => tx("监控", "Monitoring")],
  ["a", "/alerts", (tx) => tx("告警", "Alerts")],
  ["n", "/notifications", (tx) => tx("通知", "Notifications")],
  ["t", "/terminal", (tx) => tx("终端", "Terminal")],
  ["f", "/files", (tx) => tx("文件", "Files")],
  ["s", "/services", (tx) => tx("服务", "Services")],
  ["p", "/processes", (tx) => tx("进程", "Processes")],
  ["c", "/cron", (tx) => tx("定时任务", "Scheduled tasks")],
  ["k", "/docker", (tx) => tx("容器", "Containers")],
  ["w", "/websites", (tx) => tx("网站", "Websites")],
  ["b", "/backups", (tx) => tx("备份", "Backups")],
  ["l", "/deployments", (tx) => tx("部署", "Deployments")],
  ["i", "/ai", (tx) => tx("AI 助手", "AI assistant")],
];

/** Typing into something: the keys are the field's, not ours. */
export function isTypingTarget(target: EventTarget | null) {
  const element = target as HTMLElement | null;
  if (!element || typeof element.closest !== "function") return false;
  if (element.closest(".xterm, [contenteditable=''], [contenteditable='true'], .monaco-editor, .cm-editor, [role='dialog'], canvas")) return true;
  const tag = element.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

/** The visible table rows of the page in view, the ones j and k move through. */
function listRows(): HTMLElement[] {
  const root = document.querySelector("main") || document.body;
  return Array.from(root.querySelectorAll<HTMLElement>("table tbody tr, [data-list-row]")).filter((row) => row.offsetParent !== null && !row.querySelector("td[colspan]"));
}

/** Enter on a row opens it: its first link, or the row itself when it is clickable. */
export function openRow(row: HTMLElement) {
  const link = row.querySelector<HTMLAnchorElement>("a[href]");
  if (link) { link.click(); return true; }
  if (row.getAttribute("role") === "button" || row.hasAttribute("data-list-row") || /\bcursor-pointer\b/.test(row.className)) { row.click(); return true; }
  return false;
}

/**
 * Keys for the whole panel, active only when the cursor is not in a field,
 * editor or terminal: / search, g + letter to a module, j / k through list
 * rows with Enter to open, ? for this list.
 */
export function KeyboardShortcuts({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const pendingG = useRef(0);
  const active = useRef<HTMLElement | null>(null);
  const navigate = useRef(onNavigate);
  navigate.current = onNavigate;

  useEffect(() => {
    const mark = (row: HTMLElement | null) => {
      active.current?.removeAttribute("data-kbd-active");
      active.current = row;
      if (row) { row.setAttribute("data-kbd-active", ""); row.scrollIntoView({ block: "nearest" }); }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || isTypingTarget(event.target)) return;
      // The client's lock screen makes the page inert.
      if (document.getElementById("root")?.inert) return;
      const key = event.key;
      if (pendingG.current && Date.now() - pendingG.current < 1500) {
        pendingG.current = 0;
        const target = goKeys.find(([letter]) => letter === key.toLowerCase());
        if (target) { event.preventDefault(); mark(null); navigate.current(target[1]); }
        return;
      }
      pendingG.current = 0;
      if (key === "g") { pendingG.current = Date.now(); return; }
      if (key === "/") { event.preventDefault(); window.dispatchEvent(new CustomEvent("server-panel:command-palette")); return; }
      if (key === "?") { event.preventDefault(); setOpen((value) => !value); return; }
      if (key === "j" || key === "k" || key === "ArrowDown" || key === "ArrowUp") {
        // Arrows only once a row is chosen, so they still scroll the page otherwise.
        const rows = listRows();
        const current = active.current && rows.includes(active.current) ? rows.indexOf(active.current) : -1;
        if ((key === "ArrowDown" || key === "ArrowUp") && current < 0) return;
        if (!rows.length) return;
        event.preventDefault();
        const down = key === "j" || key === "ArrowDown";
        mark(rows[current < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, current + (down ? 1 : -1)))]);
        return;
      }
      // Enter on a focused button or link is that control's.
      if (key === "Enter" && active.current?.isConnected && !(event.target as HTMLElement | null)?.closest?.("button, a, [role='button']")) {
        if (openRow(active.current)) event.preventDefault();
        return;
      }
      if (key === "Escape" && active.current) mark(null);
    };
    const onPointer = () => active.current && mark(null);
    window.addEventListener("keydown", onKey);
    window.addEventListener("pointerdown", onPointer);
    const onOpen = () => setOpen(true);
    window.addEventListener("server-panel:shortcuts", onOpen);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("pointerdown", onPointer);
      window.removeEventListener("server-panel:shortcuts", onOpen);
      mark(null);
    };
  }, []);

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("键盘快捷键", "Keyboard shortcuts")}</DialogTitle>
          <DialogDescription>{tx("光标在输入框、编辑器或终端里时，这些单键不生效。", "These single keys do nothing while the cursor is in a field, editor or terminal.")}</DialogDescription>
        </DialogHeader>
        <div className="mt-2 min-h-0 flex-1 space-y-4 overflow-y-auto pr-1">
          <ShortcutGroups />
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** The panel-wide keys, shared by the web sheet and the client's own sheet. */
export function ShortcutGroups() {
  const { tx } = useI18n();
  const groups: Array<{ title: string; keys: Array<[string, string]> }> = [
    {
      title: tx("通用", "General"),
      keys: [
        ["Ctrl+K / /", tx("搜索页面、服务器和操作，或问 AI", "Search pages, servers and actions, or ask the AI")],
        ["Tab", tx("在搜索里切换类型：全部、页面、服务器、操作", "In search, switch kind: all, pages, servers, actions")],
        ["?", tx("显示这张速查表", "Show this sheet")],
      ],
    },
    {
      title: tx("列表", "Lists"),
      keys: [
        ["j / k", tx("下一行 / 上一行（选中后也可用 ↓ ↑）", "Next / previous row (↓ ↑ too once one is chosen)")],
        [tx("回车", "Enter"), tx("打开选中的行", "Open the chosen row")],
        ["Esc", tx("取消选中", "Clear the choice")],
      ],
    },
    { title: tx("跳转（先按 g 再按字母）", "Go to (g, then a letter)"), keys: goKeys.map(([letter, , label]) => [`g ${letter}`, label(tx)]) },
  ];
  return <>
    {groups.map((group) => (
      <section key={group.title}>
        <h3 className="mb-1.5 text-xs font-medium text-muted-foreground">{group.title}</h3>
        <dl className="divide-y rounded-lg border">
          {group.keys.map(([keys, action]) => (
            <div key={keys} className="flex items-center justify-between gap-4 px-3 py-1.5 text-[13px]">
              <dt>{action}</dt>
              <dd><kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-[11px]">{keys}</kbd></dd>
            </div>
          ))}
        </dl>
      </section>
    ))}
  </>;
}
