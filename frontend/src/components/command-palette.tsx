import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { markGuideStep } from "@/lib/guide";
import { AppWindow, BellOff, BellRing, CornerDownLeft, Download, FolderOpen, Gauge, Globe, Layers, Lock, MonitorCog, Play, Plus, RotateCw, Search, Server, Sparkles, Square, Star, TerminalSquare } from "lucide-react";
import "@/i18n/pages/usability-fixes";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { useNativeState } from "@/desktop/native";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { APP_ROUTES } from "@/app/routes";
import { routeShown, usePanelModules } from "@/lib/panel-modules";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { askAI } from "@/lib/ask-ai";
import { recentFirst, readRecentChoices, rememberChoice } from "@/lib/palette-recent";
import { rankPaletteMatches } from "@/lib/palette-rank";
import { hostTarget, readFavouriteHosts, toggleFavouriteHost, type HostOpen } from "@/lib/quick-connect";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/command-palette";

export type PaletteKind = "all" | "page" | "host" | "action";
export const paletteKinds: PaletteKind[] = ["all", "page", "host", "action"];

/** Whether an entry belongs to the kind the search is narrowed to. */
export function paletteKindMatches(id: string, kind: PaletteKind) {
  if (kind === "all") return true;
  if (kind === "page") return id.startsWith("page:");
  if (kind === "host") return id.startsWith("host:");
  return /^(new|client|service|services-loading):?/.test(id);
}

type Item = { id: string; group: string; label: string; hint?: string; keywords: string; icon: ReactNode; path: string; run?: () => void; hostId?: string };
type ServiceAction = "restart" | "start" | "stop";
type PendingAction = { hostId: string; hostName: string; service: string; action: ServiceAction };

/** The service action a query asks for, if it asks for one. */
function serviceVerb(query: string): ServiceAction | null {
  const text = query.toLowerCase();
  if (/重启|restart/.test(text)) return "restart";
  if (/停止|stop/.test(text)) return "stop";
  if (/启动|start/.test(text)) return "start";
  return null;
}

/** The host of the page in view (/hosts/{id}/… or /app/hosts/{id}/…), so a question is about it. */
function currentHostId() {
  const match = /\/hosts\/([^/?#]+)/.exec(window.location.pathname);
  if (!match?.[1]) return undefined;
  try { return decodeURIComponent(match[1]); } catch { return match[1]; }
}

/** Ctrl/⌘+K: ask the AI anything, or jump to any page, host workspace or common action. */
// Words people search for that the page names leave out, as [Chinese, English];
// both are searched whatever the interface language.
const PAGE_KEYWORD_PAIRS: Partial<Record<string, [string, string]>> = {
  docker: ["容器 镜像", "container image"],
  compose: ["编排", "compose stack"],
  software: ["软件 安装", "package"],
  storage: ["磁盘 分区 挂载", "disk mount swap"],
  plugins: ["插件 扩展", "plugin extension"],
  desktop: ["远程桌面", "rdp vnc remote desktop"],
  deployments: ["部署 发布", "deploy release"],
  ai: ["AI 助手 对话 自动化 编排", "assistant chat automate"],
  mcp: ["MCP 令牌", "token"],
  penetration: ["穿透 隧道", "tunnel frp"],
  k8s: ["集群 容器 蓝图 灰度 规格 高可用 漏洞 网络策略 端口转发 晋级 数据库 交接 演练", "kubernetes cluster rightsizing availability trivy netpol portforward promote handover"],
  backups: ["备份 还原 演练 容灾", "backup restore drill"],
  security: ["安全 防火墙 漏洞 扫描", "security firewall scan"],
  audit: ["审计 日志 黑匣子 追踪", "audit logs blackbox trace"],
  // Features that live inside another page: DNS records and DDNS open from
  // Websites, MongoDB and imports sit on Databases, WireGuard on Network.
  websites: ["网站 域名 域名解析 解析记录 DNS DDNS 动态域名 证书 SSL Nginx", "dns records ddns domain certificate ssl cloudflare aliyun tencent"],
  database: ["数据库 MySQL PostgreSQL Redis MongoDB Mongo 导入 CSV 建表 表结构", "mysql postgres redis mongodb mongo import csv table schema"],
  network: ["网络 网卡 路由 WireGuard VPN 测速 带宽 DNS 对比 防火墙", "wireguard vpn wg speed test bandwidth interfaces routes"],
  files: ["文件 分享 分享链接 从网址下载 URL 下载 回收站", "share link url download fetch recycle"],
  notifications: ["通知 提醒 渠道 短信 电话 Telegram", "notification sms phone call telegram channels"],
};
const PAGE_KEYWORDS: Partial<Record<string, string>> = Object.fromEntries(Object.entries(PAGE_KEYWORD_PAIRS).map(([key, pair]) => [key, (pair || []).join(" ")]));

// Settings sections the palette offers, with words that find them.
const SETTINGS_SECTIONS: Array<[string, string]> = [
  ["general", "常规 默认目录 general"],
  ["appearance", "外观 主题 语言 theme language"],
  ["members", "成员 用户 权限 members users"],
  ["credentials", "凭据 密钥 credentials"],
  // "通知渠道" found nothing: the channel words people type are listed too (found in acceptance, r390).
  ["notifications", "通知 渠道 通知渠道 外部通知渠道 邮件 邮箱 email smtp qq 钉钉 企业微信 飞书 telegram webhook 短信 电话 语音 sms phone voice call notifications channels"],
  ["security", "安全 登录 密码 security login"],
  ["ai", "AI 设置 模型 轻量模型 用量 预算 模型评测 评测 model light usage budget evaluation"],
  ["advanced", "高级 advanced 模块 modules kubernetes k8s 虚拟机 vmlab mcp 插件 plugins"],
  ["about", "关于 版本 更新 about version"],
];


export function CommandPalette({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const [kind, setKind] = useState<PaletteKind>("all");
  const listRef = useRef<HTMLUListElement | null>(null);
  const chosenRef = useRef(false);
  const [recent, setRecent] = useState<string[]>([]);
  const [favourites, setFavourites] = useState<string[]>([]);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const native = useNativeState();
  const { modules } = usePanelModules();
  const lockedRef = useRef(false);
  lockedRef.current = native.locked;
  const { toast } = useToast();
  const desktop = isDesktop();
  // Services are asked for only once a query talks about starting or stopping one.
  const verb = serviceVerb(query);
  const [services, setServices] = useState<Record<string, Array<{ name: string; status: string; canRestart: boolean; canStart: boolean; canStop: boolean }>> | null>(null);
  const servicesAsked = useRef(false);
  useEffect(() => {
    if (!open || !verb || servicesAsked.current || !hosts.data?.hosts) return;
    servicesAsked.current = true;
    const controller = new AbortController();
    const list = hosts.data.hosts.filter((host) => host.enabled !== false).slice(0, 20);
    void Promise.all(list.map((host) => v8Api.listHostServices(host.id, { signal: controller.signal }).then((result) => [host.id, result.services || []] as const).catch(() => [host.id, []] as const)))
      .then((entries) => { if (!controller.signal.aborted) setServices(Object.fromEntries(entries)); });
    return () => controller.abort();
  }, [open, verb, hosts.data]);
  useEffect(() => { if (!open) { servicesAsked.current = false; setServices(null); } }, [open]);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [running, setRunning] = useState(false);
  const verbLabel = (action: ServiceAction) => action === "restart" ? t("commandPalette.restart") : action === "start" ? t("commandPalette.start") : t("commandPalette.stop");
  const runAction = async () => {
    if (!pending) return;
    setRunning(true);
    try {
      const result = await v8Api.serviceAction(pending.hostId, pending.service, { hostId: pending.hostId, serviceName: pending.service, action: pending.action, confirm: true });
      if (result.success !== true) throw new Error(t("commandPalette.theActionDidnT"));
      toast(t("commandPalette.done", { service: pending.service, verb: verbLabel(pending.action) }), pending.hostName);
      setPending(null);
    } catch (value) {
      toast(t("commandPalette.failed", { service: pending.service, verb: verbLabel(pending.action) }), value instanceof Error ? value.message : String(value));
    } finally {
      setRunning(false);
    }
  };

  useEffect(() => { if (open) markGuideStep("palette"); }, [open]);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (lockedRef.current) return;
      if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === "k") {
        // The terminal keeps Ctrl+K (readline: kill to end of line).
        if ((event.target as HTMLElement | null)?.closest?.(".xterm")) return;
        event.preventDefault();
        setOpen((value) => !value);
      }
    };
    const onOpen = (event: Event) => !lockedRef.current && setOpen((value) => (event as CustomEvent<{ toggle?: boolean } | null>).detail?.toggle ? !value : true);
    window.addEventListener("keydown", onKey);
    window.addEventListener("server-panel:command-palette", onOpen);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("server-panel:command-palette", onOpen);
    };
  }, []);
  useEffect(() => {
    if (open) { setQuery(""); setIndex(0); setKind("all"); setRecent(readRecentChoices()); setFavourites(readFavouriteHosts()); return; }
    window.dispatchEvent(new CustomEvent("server-panel:command-palette-closed", { detail: { chosen: chosenRef.current } }));
    chosenRef.current = false;
  }, [open]);

  const items = useMemo<Item[]>(() => {
    // Every page, also those reached through another page's tabs (containers,
    // plugins, remote desktop…) and the settings sections: the palette used
    // to find only the top-level navigation.
    const pagesGroup = t("commandPalette.pages");
    // Optional modules that are turned off are left out (lib/panel-modules.ts).
    const pages: Item[] = APP_ROUTES.filter((route) => routeShown(route.key, modules)).map((route) => {
      const Icon = route.icon;
      return { id: `page:${route.key}`, group: pagesGroup, label: t(route.labelKey), hint: t(route.descriptionKey), keywords: `${route.key} ${route.path} ${PAGE_KEYWORDS[route.key] || ""}`, icon: <Icon />, path: route.path };
    });
    // DNS lives in a dialog on the websites page; its own entry finds it
    // before the network page, which only mentions DNS servers.
    if (routeShown("websites", modules)) pages.push({ id: "page:dns", group: pagesGroup, label: t("usabilityFixes.dnsEntry"), hint: t("usabilityFixes.dnsEntryHint"), keywords: "dns ddns domain records", icon: <Globe />, path: "/websites?dns=1" });
    const SettingsIcon = APP_ROUTES.find((route) => route.key === "settings")?.icon || Search;
    const settingsLabel = t("nav.settings.label");
    const settingsItems: Item[] = SETTINGS_SECTIONS.map(([section, keywords]) => ({ id: `settings:${section}`, group: pagesGroup, label: `${settingsLabel} · ${t(`settings.sections.${section}`)}`, keywords: `settings ${section} ${keywords}`, icon: <SettingsIcon />, path: `/settings/${section}` }));
    const actions: Item[] = [
      { id: "new:site", group: t("commandPalette.actions"), label: t("commandPalette.newWebsite"), keywords: "site website nginx new", icon: <Plus />, path: "/websites" },
      { id: "new:cron", group: t("commandPalette.actions"), label: t("commandPalette.newScheduledTask"), keywords: "cron task schedule", icon: <Plus />, path: "/cron" },
      { id: "new:probe", group: t("commandPalette.actions"), label: t("commandPalette.newProbe"), keywords: "probe monitor uptime", icon: <Plus />, path: "/probe" },
      { id: "new:backup", group: t("commandPalette.actions"), label: t("commandPalette.backUpNow"), keywords: "backup", icon: <Plus />, path: "/backups" },
      { id: "new:host", group: t("commandPalette.actions"), label: t("commandPalette.addServer"), keywords: "host server agent add", icon: <Plus />, path: "/hosts" },
    ];
    const hostItems: Item[] = (hosts.data?.hosts || []).flatMap((host) => {
      const name = host.name || host.address || host.id;
      const base = `/hosts/${encodeURIComponent(host.id)}`;
      const keywords = `${name} ${host.address || ""}`;
      return [
        { id: `host:${host.id}`, group: t("commandPalette.servers"), label: name, hint: host.address, keywords, icon: <Server />, path: `${base}/overview`, hostId: host.id },
        { id: `host:${host.id}:terminal`, group: t("commandPalette.servers"), label: `${name} · ${t("commandPalette.terminal")}`, keywords: `${keywords} terminal shell ssh`, icon: <TerminalSquare />, path: `${base}/terminal` },
        { id: `host:${host.id}:files`, group: t("commandPalette.servers"), label: `${name} · ${t("commandPalette.files")}`, keywords: `${keywords} files`, icon: <FolderOpen />, path: `${base}/files` },
      ];
    });
    const client: Item[] = !desktop ? [] : [
      native.settings.mutedUntil
        ? { id: "client:unmute", group: t("commandPalette.client"), label: t("commandPalette.resumeNotifications"), keywords: "notify notification resume", icon: <BellRing />, path: "", run: () => desktopPost({ t: "mute", minutes: 0 }) }
        : { id: "client:mute", group: t("commandPalette.client"), label: t("commandPalette.pauseNotificationsForAn"), keywords: "notify notification mute pause quiet", icon: <BellOff />, path: "", run: () => desktopPost({ t: "mute", minutes: 60 }) },
      ...(native.settings.lock.enabled ? [{ id: "client:lock", group: t("commandPalette.client"), label: t("commandPalette.lockTheClient"), keywords: "lock", icon: <Lock />, path: "", run: () => desktopPost({ t: "lockNow" }) }] : []),
      { id: "client:mini", group: t("commandPalette.client"), label: t("commandPalette.miniMonitor"), keywords: "mini monitor", icon: <Gauge />, path: "", run: () => desktopPost({ t: "openMini" }) },
      ...(native.panels.length > 1 ? [{ id: "client:overview", group: t("commandPalette.client"), label: t("commandPalette.allPanels"), keywords: "panels overview", icon: <Layers />, path: "", run: () => window.dispatchEvent(new Event("server-panel:overview")) }] : []),
      { id: "client:new-window", group: t("commandPalette.client"), label: t("commandPalette.newWindow"), keywords: "window new", icon: <AppWindow />, path: "", run: () => desktopPost({ t: "newWindow" }) },
      { id: "client:settings", group: t("commandPalette.client"), label: t("commandPalette.clientSettings"), keywords: "client settings", icon: <MonitorCog />, path: "", run: () => window.dispatchEvent(new Event("server-panel:client-settings")) },
      { id: "client:update", group: t("commandPalette.client"), label: t("commandPalette.checkForClientUpdates"), keywords: "update version", icon: <Download />, path: "", run: () => { desktopPost({ t: "checkUpdate" }); window.dispatchEvent(new Event("server-panel:client-settings")); } },
    ];
    const serviceItems: Item[] = !verb || !services ? [] : (hosts.data?.hosts || []).flatMap((host) => (services[host.id] || [])
      .filter((service) => verb === "restart" ? service.canRestart : verb === "start" ? service.canStart : service.canStop)
      .map((service) => {
        const hostName = host.name || host.address || host.id;
        return {
          id: `service:${host.id}:${service.name}:${verb}`,
          group: t("commandPalette.services"),
          label: `${verbLabel(verb)} ${service.name}`,
          hint: `${hostName} · ${service.status}`,
          keywords: `${service.name} ${hostName} ${host.address || ""} restart start stop`,
          icon: verb === "restart" ? <RotateCw /> : verb === "start" ? <Play /> : <Square />,
          path: "",
          run: () => setPending({ hostId: host.id, hostName, service: service.name, action: verb }),
        };
      }));
    return [...serviceItems, ...pages, ...settingsItems, ...actions, ...client, ...hostItems];
  }, [modules, hosts.data, t, tx, desktop, native.settings.mutedUntil, native.settings.lock.enabled, native.panels.length, verb, services]); // eslint-disable-line react-hooks/exhaustive-deps

  const filtered = useMemo(() => paletteResults().filter((item) => paletteKindMatches(item.id, kind)), [items, query, recent, favourites, tx, verb, services, kind]); // eslint-disable-line react-hooks/exhaustive-deps

  function paletteResults(): Item[] {
    const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (!words.length) {
      const starred = favourites.flatMap((id) => items.filter((item) => item.id === `host:${id}`)).map((item) => ({ ...item, group: t("commandPalette.starredServers") }));
      const rest = recentFirst(items.filter((item) => !starred.some((star) => star.id === item.id)), recent, t("commandPalette.recent"), (item) => !item.id.includes(":terminal") && !item.id.includes(":files"));
      return [...starred, ...rest].slice(0, 40);
    }
    const matches = rankPaletteMatches(items.filter((item) => {
      const text = `${item.label} ${item.hint || ""} ${item.keywords}`.toLowerCase();
      return words.every((word) => text.includes(word));
    }), words).slice(0, 40);
    if (verb && !services) matches.unshift({ id: "services-loading", group: t("commandPalette.services"), label: t("commandPalette.readingEachServerS"), keywords: "", icon: <RotateCw />, path: "" });
    // A question goes to the AI: first when nothing matches or it reads like
    // a sentence, last otherwise.
    const ask: Item = { id: "ask-ai", group: t("commandPalette.askAi"), label: t("commandPalette.askAi2", { q: query.trim() }), hint: currentHostId() ? t("commandPalette.aboutThisHost") : undefined, keywords: "", icon: <Sparkles />, path: "" };
    const sentence = query.trim().length >= 24 || /[?？吗么呢怎为何]/.test(query);
    return !matches.length || sentence ? [ask, ...matches] : [...matches, ask];
  }

  useEffect(() => { setIndex(0); }, [query, kind]);
  const kindLabel = (value: PaletteKind) => value === "all" ? t("commandPalette.all") : value === "page" ? t("commandPalette.pages") : value === "host" ? t("commandPalette.servers") : t("commandPalette.actions2");
  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${index}"]`)?.scrollIntoView({ block: "nearest" });
  }, [index]);

  function choose(item: Item | undefined, how: HostOpen = "terminal") {
    if (!item || item.id === "services-loading") return;
    chosenRef.current = true;
    setOpen(false);
    if (item.hostId) {
      // A server opens where you work on it: the terminal by default,
      // files with Shift, remote desktop with Alt, its overview with Ctrl.
      rememberChoice(item.id);
      onNavigate(hostTarget(item.hostId, how));
      return;
    }
    if (item.run) {
      item.run();
      return;
    }
    if (item.id === "ask-ai") {
      askAI({ prompt: query.trim(), hostId: currentHostId() });
      return;
    }
    rememberChoice(item.id);
    onNavigate(item.path);
  }

  let lastGroup = "";
  return (
    <>
    <Dialog open={Boolean(pending)} onOpenChange={(value) => { if (!value && !running) setPending(null); }}>
      <DialogContent className="max-w-md">
        <DialogTitle>{pending && t("commandPalette.text", { verb: verbLabel(pending.action), service: pending.service })}</DialogTitle>
        <p className="mt-2 text-sm text-muted-foreground">{pending && t("commandPalette.thisWillOnConnections", { host: pending.hostName, verb: verbLabel(pending.action), service: pending.service })}</p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" disabled={running} onClick={() => setPending(null)}>{t("commandPalette.cancel")}</Button>
          <Button variant={pending?.action === "stop" ? "destructive" : "default"} loading={running} onClick={() => void runAction()}>{pending && verbLabel(pending.action)}</Button>
        </div>
      </DialogContent>
    </Dialog>
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="top-[15%] max-w-xl translate-y-0 gap-0 overflow-hidden p-0">
        <DialogTitle className="sr-only">{t("commandPalette.quickJump")}</DialogTitle>
        <div className="flex items-center gap-2 border-b pl-4 pr-12">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <Input
            autoFocus
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "ArrowDown") { event.preventDefault(); setIndex((value) => Math.min(filtered.length - 1, value + 1)); }
              else if (event.key === "ArrowUp") { event.preventDefault(); setIndex((value) => Math.max(0, value - 1)); }
              else if (event.key === "Tab") { event.preventDefault(); setKind((value) => paletteKinds[(paletteKinds.indexOf(value) + (event.shiftKey ? paletteKinds.length - 1 : 1)) % paletteKinds.length]); }
              else if (event.key === "Enter") { event.preventDefault(); choose(filtered[index], event.altKey ? "desktop" : event.shiftKey ? "files" : event.ctrlKey || event.metaKey ? "overview" : "terminal"); }
            }}
            placeholder={t("commandPalette.askTheAiOr")}
            className="field-bare h-12 w-full border-0 bg-transparent text-sm"
          />
        </div>
        <div className="flex gap-1 border-b px-3 py-1.5" role="tablist" aria-label={t("commandPalette.kind")}>
          {paletteKinds.map((value) => <PlainButton key={value} type="button" role="tab" aria-selected={kind === value} tabIndex={-1} onClick={() => setKind(value)} className={cn("rounded-md px-2 py-0.5 text-xs", kind === value ? "bg-primary/10 font-medium text-foreground" : "text-muted-foreground hover:bg-muted")}>{kindLabel(value)}</PlainButton>)}
          <span className="ml-auto self-center text-micro text-muted-foreground">Tab {t("commandPalette.switch")}</span>
        </div>
        <ul ref={listRef} className="max-h-[60vh] overflow-y-auto p-1.5" role="listbox">
          {filtered.map((item, position) => {
            const header = item.group !== lastGroup ? item.group : "";
            lastGroup = item.group;
            return (
              <li key={`${item.group}:${item.id}`}>
                {header && <p className="px-2.5 pb-1 pt-2 text-xs font-medium text-muted-foreground">{header}</p>}
                <PlainButton
                  type="button"
                  role="option"
                  aria-selected={position === index}
                  data-index={position}
                  onMouseMove={() => setIndex(position)}
                  onClick={(event) => choose(item, event.altKey ? "desktop" : event.shiftKey ? "files" : event.ctrlKey || event.metaKey ? "overview" : "terminal")}
                  className={cn("group flex w-full items-center gap-3 rounded-lg px-2.5 py-2 text-left text-sm", position === index ? "bg-primary/10" : "hover:bg-muted")}
                >
                  <span className="grid h-4 w-4 shrink-0 place-items-center text-muted-foreground [&>svg]:h-4 [&>svg]:w-4">{item.icon}</span>
                  <span className="min-w-0 flex-1 truncate">{item.label}</span>
                  {item.hint && <span className="hidden max-w-[45%] truncate text-xs text-muted-foreground sm:block">{item.hint}</span>}
                  {item.hostId && (
                    <span
                      role="button"
                      tabIndex={-1}
                      aria-label={favourites.includes(item.hostId) ? t("commandPalette.unstar") : t("commandPalette.star")}
                      title={favourites.includes(item.hostId) ? t("commandPalette.unstar") : t("commandPalette.starListedFirstWhen")}
                      onClick={(event) => { event.stopPropagation(); setFavourites(toggleFavouriteHost(item.hostId as string)); }}
                      className={cn("grid h-5 w-5 shrink-0 place-items-center rounded hover:bg-muted", favourites.includes(item.hostId) ? "text-amber-500" : "text-muted-foreground opacity-0 group-hover:opacity-100", position === index && "opacity-100")}
                    >
                      <Star className={cn("h-3.5 w-3.5", favourites.includes(item.hostId) && "fill-current")} />
                    </span>
                  )}
                  {position === index && <CornerDownLeft className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                </PlainButton>
              </li>
            );
          })}
          {!filtered.length && <li className="py-10 text-center text-sm text-muted-foreground">{t("commandPalette.noMatches")}</li>}
        </ul>
        <div className="flex items-center gap-3 border-t px-4 py-2 text-micro text-muted-foreground">
          <span>↑↓ {t("commandPalette.move")}</span><span>Enter {t("commandPalette.open")}</span>{filtered[index]?.hostId && <span>{t("commandPalette.serverEnterTerminalShift")}</span>}<span className="ml-auto">Ctrl / ⌘ + K</span>
        </div>
      </DialogContent>
    </Dialog>
    </>
  );
}
