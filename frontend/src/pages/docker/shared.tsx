// Helpers and small views of the Docker page: the summary tiles, networks and
// command output.
import "@/i18n/pages/docker-state";
import { useState } from "react";
import { Box, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DataTable } from "@/components/data-table";
import { useI18n, localize } from "@/i18n";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/docker-shared";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

// Docker's own networks cannot be removed; the daemon refuses it.
const BUILT_IN_NETWORKS = new Set(["bridge", "host", "none"]);

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export type ContainerStat = { id: string; name: string; cpuPercent: number; memUsage: string; memPercent: number; netIO: string; blockIO: string; pids: number };

/** docker exec into a container with bash when it has one, sh otherwise;
 * through sudo when the terminal account is not root. */
export function containerShellCommand(containerId: string) {
  const id = containerId.replace(/[^A-Za-z0-9_.-]/g, "");
  return `S=""; [ "$(id -u)" = 0 ] || S="sudo"; $S docker exec -it ${id} sh -c 'command -v bash >/dev/null 2>&1 && exec bash || exec sh'`;
}

// The host's answer is one JSON string inside the panel's response.
export function inspectText(value: unknown) {
  const output = (value as { docker?: { output?: unknown } })?.docker?.output;
  if (typeof output !== "string" || !output) return JSON.stringify(value, null, 2);
  try {
    return JSON.stringify(JSON.parse(output), null, 2);
  } catch {
    return output;
  }
}

export function containerActionText(action: string | undefined, name: string) {
  switch (action) {
    case "start": return translate("dockerShared.startContainer", { name });
    case "stop": return translate("dockerShared.stopContainerWhatIt", { name });
    case "restart": return translate("dockerShared.restartContainerWhatIt", { name });
    case "remove": return translate("dockerShared.deleteContainerDataNot", { name });
    default: return "";
  }
}

export function Summary({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Box;
  label: string;
  value: string;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-4 pt-5">
        <div className="shrink-0 rounded-lg bg-accent p-2.5 text-primary">
          <Icon className="h-5 w-5" />
        </div>
        <div className="min-w-0">
          <p className="text-sm text-muted-foreground">{label}</p>
          <p className="mt-1 line-clamp-2 break-all text-lg font-semibold" title={value}>{value}</p>
        </div>
      </CardContent>
    </Card>
  );
}

export function NetworkCard({
  networks,
  ready,
  allowMutations,
  acting,
  onRefresh,
  onInspect,
  onCreate,
  onRemove,
}: {
  networks: Array<Record<string, unknown>>;
  ready: boolean;
  allowMutations: boolean;
  acting: boolean;
  onRefresh: () => void;
  onInspect: (id: string) => void;
  onCreate: (name: string, driver: string) => void;
  onRemove: (id: string) => void;
}) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [driver, setDriver] = useState("bridge");
  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between">
          <div>
            <CardTitle>{t("docker.networks")}</CardTitle>
            <CardDescription>
              {t("docker.networksDescription")}
            </CardDescription>
          </div>
          <Button
            variant="outline"
            onClick={onRefresh}
            disabled={!ready || acting}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap gap-2">
          <Input
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder={t("docker.networkName")}
            className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
          />
          <Select
            value={driver}
            onChange={(event) => setDriver(event.target.value)}
            className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option>bridge</option>
            <option>overlay</option>
            <option>host</option>
            <option>none</option>
            <option>macvlan</option>
            <option>ipvlan</option>
          </Select>
          <Button
            onClick={() => {
              onCreate(name, driver);
              setName("");
            }}
            disabled={!ready || !allowMutations || acting || !name}
          >
            {t("docker.createNetwork")}
          </Button>
        </div>
        <DataTable
          id="docker-networks"
          rows={networks}
          rowKey={(network) => String(network.networkId || network.id || network.name || "")}
          emptyTitle={t("docker.noNetworks")}
          exportName="docker-networks"
          columns={[
            { key: "name", header: t("docker.networkName"), required: true, width: 220, value: (network) => String(network.name || ""), cell: (network) => <span className="font-medium">{String(network.name || "—")}</span> },
            { key: "driver", header: t("docker.driver"), width: 110, value: (network) => String(network.driver || ""), cell: (network) => String(network.driver || "—") },
            { key: "scope", header: translate("dockerShared.scope"), width: 110, value: (network) => String(network.scope || ""), cell: (network) => String(network.scope || "—") },
            { key: "containers", header: t("docker.containers"), width: 100, align: "right", value: networkContainers, cell: networkContainers },
            { key: "actions", header: t("core.actions"), required: true, align: "right", width: 180, cell: (network) => { const id = String(network.networkId || network.id || ""); return <div className="flex justify-end gap-2">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => onInspect(id)}
                          disabled={!ready || acting}
                        >
                          {t("docker.inspect")}
                        </Button>
                        {!BUILT_IN_NETWORKS.has(String(network.name || "")) && <Button
                          size="sm"
                          variant="destructive"
                          onClick={() => onRemove(id)}
                          disabled={!ready || !allowMutations || acting || !id}
                        >
                          {t("docker.delete")}
                        </Button>}
                      </div>; } },
          ]}
        />
      </CardContent>
    </Card>
  );
}

export function Output({
  value,
  placeholder,
}: {
  value: string;
  placeholder: string;
}) {
  return (
    <pre className="min-h-24 max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-4 text-xs">
      {value || placeholder}
    </pre>
  );
}

export type DockerImageRow = { imageId: string; repository: string; tag: string; size?: string };

// sizeBytes turns "1.2GB" or "300MB" into bytes so the size column sorts.
export function sizeBytes(value?: string) {
  const match = /^([0-9.]+)\s*([kKMGT]?)i?B$/.exec(String(value || "").trim());
  if (!match) return 0;
  const power = { "": 0, k: 1, K: 1, M: 2, G: 3, T: 4 }[match[2] as "" | "k" | "K" | "M" | "G" | "T"];
  return Number(match[1]) * 1000 ** power;
}

/**
 * A container's state in words, from docker ps's status. Its relative time
 * ("Up Less than a second") is frozen when the snapshot was taken and read as
 * wrong half a minute later (found in acceptance, r390), so only the state,
 * the exit code and the health are kept; the raw text stays as a tooltip.
 */
export function containerStateText(status: string, t: (key: string, values?: Record<string, string>) => string) {
  const raw = String(status || "").trim();
  const lower = raw.toLowerCase();
  const health = /\((healthy|unhealthy|health: starting)\)/.exec(lower)?.[1];
  const healthText = health === "healthy" ? t("dockerState.healthy") : health === "unhealthy" ? t("dockerState.unhealthy") : health ? t("dockerState.starting") : "";
  let state: string;
  if (lower.includes("(paused)")) state = t("dockerState.paused");
  else if (lower.startsWith("up")) state = t("dockerState.running");
  else if (lower.startsWith("restarting")) state = t("dockerState.restarting");
  else if (lower.startsWith("exited")) {
    const code = /^exited \((-?\d+)\)/.exec(lower)?.[1];
    state = code ? t("dockerState.exitedCode", { code }) : t("dockerState.exited");
  } else if (lower.startsWith("created")) state = t("dockerState.created");
  else if (lower.startsWith("dead")) state = t("dockerState.dead");
  else if (lower.startsWith("removal")) state = t("dockerState.removing");
  else return raw;
  return healthText ? `${state} · ${healthText}` : state;
}

/** A coarse span: under a minute, minutes, hours or days. */
export function containerSpan(ms: number, t: (key: string, values?: Record<string, string>) => string) {
  const minutes = Math.floor(Math.max(0, ms) / 60_000);
  if (minutes < 1) return t("dockerState.lessThanMinute");
  if (minutes < 60) return t("dockerState.minutes", { n: String(minutes) });
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return t("dockerState.hours", { n: String(hours) });
  return t("dockerState.days", { n: String(Math.floor(hours / 24)) });
}

/**
 * How long a running container has been up, or how long ago a stopped one
 * stopped, counted from now rather than from when the list was read (the
 * list said "Up 3 hours" for ever, r391 optimisation 9). Empty when the host
 * did not say (an older Agent).
 */
export function containerAge(container: { status: string; startedAt?: string; finishedAt?: string }, now: number, t: (key: string, values?: Record<string, string>) => string) {
  const up = String(container.status || "").toLowerCase().startsWith("up");
  const at = Date.parse(String((up ? container.startedAt : container.finishedAt) || ""));
  if (!Number.isFinite(at)) return "";
  const span = containerSpan(now - at, t);
  return up ? t("dockerState.upFor", { d: span }) : t("dockerState.stoppedAgo", { d: span });
}

function networkContainers(network: Record<string, unknown>) {
  return Array.isArray(network.containers) ? network.containers.length : 0;
}
