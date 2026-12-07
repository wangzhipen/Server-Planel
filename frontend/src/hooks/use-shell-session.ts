import { useEffect } from "react";
import { v8Api } from "@/api/v8";
import { setAsyncCacheNamespace, useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { setPanelPalette } from "@/lib/preferences";
import { useAppStore } from "@/stores/app-store";
import { useDefaultHost } from "@/lib/use-default-host";
import { auditorPath } from "@/lib/auditor";
import { appRelativePath } from "@/app/routes";
import "@/i18n/pages/use-shell-session";

function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function initials(value: string) {
  const parts = value.trim().split(/\s+/).filter(Boolean);
  return (
    (parts.length > 1
      ? parts[0][0] + parts[parts.length - 1][0]
      : value.slice(0, 2)
    ).toUpperCase() || "SP"
  );
}

/**
 * What every shell does around the signed-in user, whichever frame it draws:
 * the account's cache namespace and theme, the first host, the document title
 * and the "/" search key.
 */
export function useShellSession(title: string, onNavigate: (path: string) => void) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) => v8Api.listHosts({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const session = useV8Query(
    (signal) => v8Api.getCurrentSession({ signal }).then((response) => requireSuccess(response, t("header.sessionUnavailable"))),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  // The administrator's default theme applies wherever the user has not picked one.
  useEffect(() => {
    const theme = (session.data as { panel?: { theme?: string } } | undefined)?.panel?.theme;
    if (typeof theme === "string") setPanelPalette(theme || "stone");
  }, [session.data]);
  useEffect(() => {
    const userId = String(session.data?.user?.id || "").trim();
    // Do not switch back to the anonymous namespace while the session request
    // is being refreshed after a namespace reset. Doing so would cancel the
    // replacement request in a loop and keep every page in loading state.
    if (userId) setAsyncCacheNamespace(userId);
  }, [session.data?.user?.id]);
  useEffect(() => {
    // Only host workspace pages are about a host, and it is the one in the
    // address: a selection made elsewhere must not lend this page its name.
    const match = window.location.pathname.match(/\/hosts\/([^/]+)/);
    let routeHostId = "";
    if (match?.[1]) {
      try { routeHostId = decodeURIComponent(match[1]); } catch { routeHostId = match[1]; }
    }
    const host = routeHostId ? hosts.data?.hosts.find((item) => item.id === routeHostId) : undefined;
    const hostLabel = host?.name || host?.address;
    document.title = hostLabel && hostLabel !== title
      ? `${title} · ${hostLabel} · ${t("app.brand")}`
      : `${title} · ${t("app.brand")}`;
  }, [hosts.data, t, title]);
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    // "/" opens global search unless the user is typing somewhere.
    const openSearch = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      if (target && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName) || target.closest(".xterm"))) return;
      event.preventDefault();
      onNavigate("/search");
    };
    window.addEventListener("keydown", openSearch);
    return () => window.removeEventListener("keydown", openSearch);
  }, [onNavigate]);
  // An auditor has only the audit pages; anywhere else would show refusals.
  const auditor = session.data?.user?.role === "auditor";
  useEffect(() => {
    if (auditor && !auditorPath(appRelativePath(window.location.pathname))) onNavigate("/audit");
  }, [auditor, onNavigate, title]);
  const currentUser = session.data?.user || {};
  const username = String(currentUser.username || currentUser.name || t("header.currentSession"));
  const rawRole = String(currentUser.role || "");
  const role = rawRole === "admin" ? t("useShellSession.administrator") : rawRole === "member" ? t("useShellSession.operator") : rawRole === "user" ? t("useShellSession.user") : rawRole === "readonly" ? t("useShellSession.readOnly") : rawRole === "auditor" ? t("header.roleAuditor") : rawRole || t("header.roleUnavailable");
  return { hosts, session, username, role };
}
