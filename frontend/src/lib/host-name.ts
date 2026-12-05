// One way to name a host the page only knows by id. Records outlive their
// hosts (alerts, tasks, backups, policies, transfers), and pages fell back to
// the raw id, so a deleted host showed as "host-33ba1440-8df3-…" in many
// places (found in acceptance, r390). Once the host list has loaded, an id
// that is not in it is named a deleted host with a short id; while the list
// is loading the short id is shown.
import "@/i18n/pages/host-names";
import { useCallback } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";

export type NamedHost = { id: string; name?: string; address?: string };
type Translate = (key: string, values?: Record<string, string>) => string;

/** The first eight characters after "host-": enough to tell hosts apart. */
export const shortHostId = (id: string) => id.replace(/^host-/, "").slice(0, 8);

/** A host in a picker or a list: its name, with its address (or a short id)
 * added when another host has the same name, so the two can be told apart. */
export function hostChoice(item: NamedHost, all: readonly NamedHost[]) {
  const name = item.name || item.address || item.id;
  const twin = all.some((other) => other.id !== item.id && (other.name || other.address || other.id) === name);
  if (!twin) return name;
  return item.address && item.address !== name ? `${name} · ${item.address}` : `${name} · ${shortHostId(item.id)}`;
}

export function hostDisplayName(id: string | undefined | null, hosts: readonly NamedHost[] | undefined, t: Translate) {
  if (!id) return "";
  if (!hosts) return shortHostId(id);
  const host = hosts.find((item) => item.id === id);
  if (host) return host.name || host.address || shortHostId(id);
  return t("hostNames.deleted", { id: shortHostId(id) });
}

/** hostDisplayName over the shared host list, for pages that have none at hand. */
export function useHostName() {
  const { t } = useI18n();
  const hosts = useV8Query("hosts-list", (signal) => v8Api.listHosts({ signal }), [], { passSignal: true, retry: 0 });
  const list = hosts.data?.hosts;
  return useCallback((id?: string | null) => hostDisplayName(id, list, t), [list, t]);
}
