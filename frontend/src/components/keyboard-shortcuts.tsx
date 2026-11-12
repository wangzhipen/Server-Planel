import { useEffect, useRef, useState } from "react";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";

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

// Each person can give a destination another letter, or none, on this
// computer: kept in the browser (or the client), as { path: letter }.
const GO_KEYS_STORAGE = "sp.shortcuts.go";
export type GoKeyOverrides = Record<string, string>;

export function readGoKeyOverrides(): GoKeyOverrides {
  try {
    const value = JSON.parse(window.localStorage.getItem(GO_KEYS_STORAGE) || "{}") as unknown;
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    return Object.fromEntries(Object.entries(value as Record<string, unknown>).filter(([path, letter]) => goKeys.some(([, known]) => known === path) && typeof letter === "string" && (letter === "" || /^[a-z]$/.test(letter)))) as GoKeyOverrides;
  } catch {
    return {};
  }
}

export function writeGoKeyOverrides(overrides: GoKeyOverrides) {
  try {
    if (Object.keys(overrides).length) window.localStorage.setItem(GO_KEYS_STORAGE, JSON.stringify(overrides));
    else window.localStorage.removeItem(GO_KEYS_STORAGE);
  } catch {
    // Storage blocked: the defaults keep working.
  }
  window.dispatchEvent(new Event("server-panel:shortcuts-changed"));
}

/** The letters in effect: the defaults with this person's changes; "" turns one off. */
export function effectiveGoKeys(overrides: GoKeyOverrides) {
  return goKeys.map(([letter, path, label]) => [path in overrides ? overrides[path] : letter, path, label] as [string, string, (tx: Tx) => string]);
}

/** Letters given to more than one destination: only the first would work. */
export function goKeyConflicts(keys: Array<[string, string, unknown]>) {
  const seen = new Map<string, number>();
  for (const [letter] of keys) if (letter) seen.set(letter, (seen.get(letter) || 0) + 1);
  return [...seen].filter(([, count]) => count > 1).map(([letter]) => letter);
}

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
 * editor or terminal: g + letter to a module, j / k through list rows with
 * Enter to open, ? for this list. "/" (global search) lives in the shell.
 */
export function KeyboardShortcuts({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const pendingG = useRef(0);
  const active = useRef<HTMLElement | null>(null);
  const navigate = useRef(onNavigate);
  navigate.current = onNavigate;
  const keys = useRef(effectiveGoKeys(readGoKeyOverrides()));

  useEffect(() => {
    const reload = () => { keys.current = effectiveGoKeys(readGoKeyOverrides()); };
    window.addEventListener("server-panel:shortcuts-changed", reload);
    window.addEventListener("storage", reload);
    return () => { window.removeEventListener("server-panel:shortcuts-changed", reload); window.removeEventListener("storage", reload); };
  }, []);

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
        const target = keys.current.find(([letter]) => letter && letter === key.toLowerCase());
        if (target) { event.preventDefault(); mark(null); navigate.current(target[1]); }
        return;
      }
      pendingG.current = 0;
      if (key === "g") { pendingG.current = Date.now(); return; }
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
        ["Ctrl+K", tx("快速跳转：页面、服务器和操作，或问 AI", "Quick jump: pages, servers and actions, or ask the AI")],
        ["/", tx("打开全局搜索", "Open global search")],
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
  ];
  return <>
    {groups.map((group) => (
      <section key={group.title}>
        <h3 className="mb-1.5 text-xs font-medium text-muted-foreground">{group.title}</h3>
        <dl className="divide-y rounded-lg border">
          {group.keys.map(([keys, action]) => (
            <div key={keys} className="flex items-center justify-between gap-4 px-3 py-1.5 text-body-sm">
              <dt>{action}</dt>
              <dd><kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-micro">{keys}</kbd></dd>
            </div>
          ))}
        </dl>
      </section>
    ))}
    <GoKeys />
  </>;
}

/** The g-letter jumps, with each letter changeable for this computer. */
function GoKeys() {
  const { tx } = useI18n();
  const [editing, setEditing] = useState(false);
  const [overrides, setOverrides] = useState<GoKeyOverrides>(() => readGoKeyOverrides());
  const keys = effectiveGoKeys(overrides);
  const conflicts = goKeyConflicts(keys);
  const change = (path: string, letter: string) => {
    const fallback = goKeys.find(([, known]) => known === path)?.[0];
    const next = { ...overrides };
    if (letter === fallback) delete next[path];
    else next[path] = letter;
    setOverrides(next);
    writeGoKeyOverrides(next);
  };
  const reset = () => { setOverrides({}); writeGoKeyOverrides({}); };
  return (
    <section>
      <div className="mb-1.5 flex items-center justify-between gap-2">
        <h3 className="text-xs font-medium text-muted-foreground">{tx("跳转（先按 g 再按字母）", "Go to (g, then a letter)")}</h3>
        <div className="flex items-center gap-3 text-xs">
          {editing && Object.keys(overrides).length > 0 && <PlainButton type="button" className="text-muted-foreground hover:text-foreground" onClick={reset}>{tx("恢复默认", "Reset")}</PlainButton>}
          <PlainButton type="button" className="text-primary hover:underline" onClick={() => setEditing((value) => !value)}>{editing ? tx("完成", "Done") : tx("自定义", "Customize")}</PlainButton>
        </div>
      </div>
      {editing && <p className="mb-1.5 text-xs text-muted-foreground">{tx("只保存在这台电脑上。留空表示不用快捷键。", "Kept on this computer only. Leave a letter empty to turn it off.")}</p>}
      {conflicts.length > 0 && <p className="mb-1.5 text-xs text-warning">{tx("字母 {list} 用了不止一次，只有第一个生效。", "Letters {list} are used more than once; only the first works.").replace("{list}", conflicts.join(", "))}</p>}
      <dl className="divide-y rounded-lg border">
        {keys.map(([letter, path, label]) => (
          <div key={path} className="flex items-center justify-between gap-4 px-3 py-1.5 text-body-sm">
            <dt>{label(tx)}</dt>
            <dd>
              {editing
                ? <span className="inline-flex items-center gap-1 font-mono text-micro">g <Input aria-label={tx("{name} 的字母", "Letter for {name}").replace("{name}", label(tx))} value={letter} maxLength={1} onChange={(event) => change(path, event.target.value.toLowerCase().replace(/[^a-z]/g, ""))} className={`h-6 w-7 rounded border bg-background text-center ${letter && conflicts.includes(letter) ? "border-warning" : ""}`} /></span>
                : letter ? <kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-micro">{`g ${letter}`}</kbd> : <span className="text-xs text-muted-foreground">{tx("未设置", "Off")}</span>}
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
