// Keeping the chosen host valid, and notices about host access and tabs.
import { useEffect } from "react";
import { appRelativePath } from "@/app/routes";
import { reconcileHostSelection, resolveRequestedHostRoute, useAppStore } from "@/stores/app-store";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useDefaultHost } from "@/lib/use-default-host";
import "@/i18n/pages/notices";

export function HostContextReconciler({ pathname }: { pathname: string }) {
  const { selectedHostId, setSelectedHostId, invalidateSelectedHost } =
    useAppStore();
  const workspaceMatch = appRelativePath(pathname).match(/^\/hosts\/([^/]+)/);
  const requestedHostId = workspaceMatch?.[1]
    ? decodeURIComponent(workspaceMatch[1])
    : "";
  const hosts = useAsync((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  const requestedHostAccessible = Boolean(
    requestedHostId &&
    hosts.data?.hosts.some((host) => host.id === requestedHostId),
  );
  const hostProbe = useAsync(
    (signal) =>
      requestedHostId
        ? v8Api.getHost(requestedHostId, { signal })
        : Promise.resolve(undefined),
    [requestedHostId, requestedHostAccessible],
    {
      enabled: Boolean(
        hosts.data && requestedHostId && !requestedHostAccessible,
      ),
      passSignal: true,
      dedupKey: requestedHostId
        ? `host-route-probe:${requestedHostId}`
        : undefined,
    },
  );
  const requestedHostRoute = resolveRequestedHostRoute(
    requestedHostId,
    hosts.data?.hosts.map((host) => host.id) || [],
    hostProbe.loading,
    hostProbe.data?.host.id || "",
    Number((hostProbe.error as { status?: unknown } | undefined)?.status),
  );
  useEffect(() => {
    if (!hosts.data?.hosts) return;
    if (requestedHostId && requestedHostRoute !== "none") {
      if (requestedHostRoute === "loading") return;
      if (requestedHostRoute === "accessible") {
        if (selectedHostId !== requestedHostId) {
          setSelectedHostId(requestedHostId, { syncUrl: false });
        }
        return;
      }
      invalidateSelectedHost(requestedHostId, {
        status: requestedHostRoute === "denied" ? 403 : 404,
      });
      return;
    }
    const ids = hosts.data.hosts.map((host) => host.id);
    // A new choice waits until it is known which hosts are online.
    if (!(selectedHostId && ids.includes(selectedHostId)) && ids.length && !fallbackHost) return;
    const next = reconcileHostSelection(selectedHostId, ids, fallbackHost?.id);
    if (next !== selectedHostId) setSelectedHostId(next, { syncUrl: false });
  }, [
    fallbackHost,
    invalidateSelectedHost,
    requestedHostRoute,
    requestedHostId,
    hosts.data,
    pathname,
    selectedHostId,
    setSelectedHostId,
  ]);
  return null;
}

export function HostAccessNotice() {
  const { t } = useI18n();
  const { toast } = useToast();
  useEffect(() => {
    const listener = (event: Event) => {
      const status = Number(
        (event as CustomEvent<{ status?: number }>).detail?.status,
      );
      toast(
        status === 403
          ? t("hostAvailability.hostNoPermission")
          : t("hostAvailability.hostNotFound"),
        t("hostAvailability.permissionDenied"),
      );
    };
    window.addEventListener("server-panel:host-invalid", listener);
    return () =>
      window.removeEventListener("server-panel:host-invalid", listener);
  }, [t, toast]);
  return null;
}

export function DesktopTabLimitNotice() {
  const { toast } = useToast();
  const { t, tx } = useI18n();
  useEffect(() => {
    const show = () => toast(t("notices.tabLimitReachedClose"));
    window.addEventListener("server-panel:desktop-tab-limit", show);
    return () => window.removeEventListener("server-panel:desktop-tab-limit", show);
  }, [toast, tx]);
  return null;
}
