import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { desktopPost, type DesktopBridgeApi } from "@/lib/desktop";

export type DesktopActions = DesktopBridgeApi;

type Tab = { path: string; title: string; hostId?: string };

/**
 * Connects the workbench to the client's title bar. The tabs on the bar are
 * the workbench's own: this publishes them and lets the bar act on them, so
 * there is one set of tabs and not two to keep in step.
 */
export function DesktopBridge({ tabs, active, split, actions }: { tabs: readonly Tab[]; active: string; split: string; actions: DesktopActions }) {
  const { language } = useI18n();
  const latest = useRef(actions);
  latest.current = actions;
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", refresh: tick, retry: 0 });

  useEffect(() => {
    window.__spDesktopBridge = {
      activate: (path) => latest.current.activate(path),
      close: (path) => latest.current.close(path),
      reorder: (source, target) => latest.current.reorder(source, target),
      newTab: () => latest.current.newTab(),
      toggleSplit: () => latest.current.toggleSplit(),
      splitWith: (path) => latest.current.splitWith(path),
      navigate: (path) => latest.current.navigate(path),
      closeOthers: (path) => latest.current.closeOthers(path),
      closeRight: (path) => latest.current.closeRight(path),
      copyLink: (path) => latest.current.copyLink(path),
      reopenClosed: () => latest.current.reopenClosed(),
      requestClose: () => latest.current.requestClose(),
    };
    desktopPost({ t: "bridge" });
    return () => { delete window.__spDesktopBridge; };
  }, []);

  // The same fleet read that gives the host tree its status dots.
  const fleet = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [tick], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  const fleetHosts = ((fleet.data as { overview?: { hosts?: { items?: Array<{ hostId?: string; status?: string }> } } } | undefined)?.overview?.hosts?.items) || [];
  const isOffline = (hostId: string) => {
    const status = fleetHosts.find((item) => item.hostId === hostId)?.status;
    return status === "offline" || status === "stale";
  };
  const list = hosts.data?.hosts || [];
  const published = JSON.stringify({
    tabs: tabs.map((tab) => {
      const host = tab.hostId ? list.find((item) => item.id === tab.hostId) : undefined;
      // Only pages inside a host workspace carry the host's name.
      const scoped = host && tab.path.includes("/hosts/");
      return { path: tab.path, title: tab.title, host: scoped ? host.name || host.address : undefined, offline: scoped ? isOffline(host.id) : undefined };
    }),
    active,
    split,
  });
  useEffect(() => { desktopPost({ t: "state", state: JSON.parse(published) }); }, [published]);
  useEffect(() => { desktopPost({ t: "lang", lang: language }); }, [language]);
  return null;
}
