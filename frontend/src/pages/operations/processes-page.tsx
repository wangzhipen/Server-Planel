// Processes on a host: the list, search, kernel threads and ending one.
import { DataTable, type DataColumn } from "@/components/data-table";
import { PageActions } from "@/components/page-shell";
import { useRemembered } from "@/lib/remembered";
import { useState } from "react";
import { ListTree, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { ProcessDetailDialog, ProcessTree } from "@/pages/process-detail";
import { Busy, type JsonRecord, Output, type ReadyProps, Shell, structuredRows, text } from "@/pages/operations/shared";
import { Checkbox } from "@/components/ui/checkbox";

type ProcessRow = {
  pid: number;
  user: string;
  name?: string;
  command: string;
  cpu: string;
  memory: string;
  startTime: string;
  elapsedSeconds: number;
  raw: string;
};

function processRows(value: JsonRecord): ProcessRow[] {
  return structuredRows(value.processes ?? value.Processes).map(
    (item) => ({
      pid: Number(item.pid ?? item.PID ?? 0),
      user: text(item.user ?? item.User),
      name: text(item.name ?? item.Name ?? item.command ?? item.Command),
      command: text(item.command ?? item.Command ?? item.name ?? item.Name),
      cpu: String(item.cpuPercent ?? item.CPUPercent ?? 0),
      memory: String(item.memoryPercent ?? item.MemoryPercent ?? 0),
      startTime: text(item.startTime ?? item.StartTime),
      elapsedSeconds: Number(item.elapsedSeconds ?? item.ElapsedSeconds ?? 0),
      raw: JSON.stringify(item),
    }),
  );
}

const kernelThreadName = /^(kworker|ksoftirqd|migration|watchdog|rcu_|kthreadd|bioset|kblockd|kswapd|khugepaged|kintegrityd|kdevtmpfs|netns|khungtaskd|writeback|md$|edac-poller|watchdogd|kauditd|kthrotld|ata_sff|scsi_|jbd2|ext4-|xfs|kcompactd|ksmd|crypto|kaluad|irq\/|cpuhp|idle_inject|oom_reaper|lru-add-drain|deferwq|devfreq|ipv6_addrconf|kstrp|charger|zswap|ttm|nvme|blkcg|tpm_|mm_percpu|slub_flush|inet_frag|rpciod|xprtiod|nfsiod)/;

/** Kernel threads have no command line ("[kworker/0:1]") and no memory. */
export function isKernelThread(row: { name?: string; command: string; user: string; memory: string }) {
  if (row.command.startsWith("[") && row.command.endsWith("]")) return true;
  return row.user === "root" && Number(row.memory) === 0 && (row.command === row.name || !row.name) && kernelThreadName.test(row.command);
}

export function formatUptime(seconds: number, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (!seconds) return "—";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return tx("{d} 天 {h} 小时", "{d}d {h}h", { d: days, h: hours });
  if (hours) return tx("{h} 小时 {m} 分", "{h}h {m}m", { h: hours, m: minutes });
  return tx("{m} 分钟", "{m} min", { m: Math.max(1, minutes) });
}

export function ProcessesPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  const [selected, setSelected] = useState<ProcessRow | null>(null);
  const [showKernel, setShowKernel] = useRemembered("processes.kernel", false);
  const [treeView, setTreeView] = useRemembered("processes.tree", false);
  const [detailPid, setDetailPid] = useState<number | null>(null);
  const { toast } = useToast();
  return (
    <Shell
      area="processes"
      title={t("nav.processes.label")}
      description={t("core.operationDescription")}
      preferredHostId={hostId}
      capability="processes"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const allRows = processRows(state.result);
        const kernelCount = allRows.filter(isKernelThread).length;
        const rows = showKernel ? allRows : allRows.filter((row) => !isKernelThread(row));
        // Detail, tree and turning a process into a service read /proc, so Linux only.
        const linuxHost = Boolean(state.hostId) && !/windows/i.test(state.host?.os || "");
        const columns: DataColumn<ProcessRow>[] = [
          { key: "pid", header: t("core.pid"), value: (row) => row.pid, className: "font-mono", cell: (row) => row.pid },
          { key: "user", header: t("core.user"), value: (row) => row.user, className: "whitespace-nowrap", cell: (row) => row.user },
          {
            key: "name", header: t("core.processName"), required: true, value: (row) => row.name || row.command, csv: (row) => row.command, className: "max-w-[18rem]",
            cell: (row) => <>
              <p className="truncate font-medium" title={row.command}>{row.name || row.command}</p>
              {row.name && row.command !== row.name && <p className="truncate font-mono text-xs text-muted-foreground" title={row.command}>{row.command}</p>}
            </>,
          },
          { key: "cpu", header: t("core.cpu"), value: (row) => Number(row.cpu), className: "tabular-nums", cell: (row) => `${row.cpu}%` },
          { key: "memory", header: t("core.memory"), value: (row) => Number(row.memory), className: "tabular-nums", cell: (row) => `${row.memory}%` },
          {
            key: "uptime", header: tx("已运行", "Uptime"), value: (row) => row.elapsedSeconds, className: "whitespace-nowrap",
            cell: (row) => <span title={row.startTime && row.startTime !== "-" ? tx("启动于 {time}", "Started {time}", { time: formatTimestamp(row.startTime) === "—" ? row.startTime : formatTimestamp(row.startTime) }) : undefined}>{formatUptime(row.elapsedSeconds, tx)}</span>,
          },
          {
            key: "actions", header: t("core.actions"), required: true, align: "right", className: "whitespace-nowrap",
            cell: (row) => <>
              {linuxHost && <Button size="sm" variant="ghost" onClick={() => setDetailPid(Number(row.pid))} disabled={!state.ready}>{tx("详情", "Details")}</Button>}
              <Button
                size="sm"
                variant="ghost"
                className="text-destructive hover:text-destructive"
                onClick={() => setSelected(row)}
                disabled={!state.ready || Number(row.pid) < 2}
                disabledReason={Number(row.pid) < 2 ? tx("系统的第一个进程不能结束", "The system's first process cannot be ended") : undefined}
              >
                {tx("结束", "End")}
              </Button>
            </>,
          },
        ];
        async function terminate() {
          if (!selected || !state.hostId) return;
          const ok = await state.run("terminate", {
            pid: selected.pid,
            confirm: true,
          });
          // The dialog closes either way: run() reports a failure, and leaving
          // the question open invites sending the same signal again.
          setSelected(null);
          if (ok) toast(t("core.operationSuccess"));
        }
        return (
          <>
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <CardTitle>{t("core.processes")}</CardTitle>
                    <CardDescription>
                      {t("core.operationDescription")}
                    </CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {linuxHost && <Button size="sm" variant={treeView ? "default" : "outline"} onClick={() => setTreeView(!treeView)} disabled={!state.ready} title={tx("按父子关系显示进程", "Show processes by parent")}><ListTree className="h-4 w-4" />{tx("进程树", "Tree")}</Button>}
                    <PageActions><Button
                      variant="outline"
                      onClick={() => void state.run("list")}
                      disabled={!state.ready || state.busy}
                    >
                      <RefreshCw className="h-4 w-4" />
                      {t("core.refreshData")}
                    </Button></PageActions>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                {treeView && linuxHost && state.ready && state.hostId ? (
                  <ProcessTree hostId={state.hostId} onOpen={setDetailPid} />
                ) : state.error ? (
                  <div
                    className="flex flex-wrap items-center gap-3 text-sm text-red-600"
                    role="alert"
                  >
                    <span>{errorMessage(state.error, t)}</span>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => void state.retry()}
                    >
                      {t("common.retry")}
                    </Button>
                  </div>
                ) : state.busy && !state.output ? (
                  <Busy />
                ) : rows.length ? (
                  <DataTable
                    id="processes"
                    columns={columns}
                    rows={rows}
                    rowKey={(row) => `${row.pid}-${row.command}`}
                    searchPlaceholder={tx("搜索进程名、命令、用户、PID", "Search name, command, user, PID")}
                    searchText={(row) => row.raw}
                    initialSort={{ key: "cpu", direction: "desc" }}
                    exportName="processes"
                    toolbar={kernelCount > 0 && <label className="flex h-9 cursor-pointer items-center gap-2 rounded-md border px-3 text-sm text-muted-foreground"><Checkbox checked={showKernel} onChange={(event) => setShowKernel(event.target.checked)} />{tx("显示内核线程（{n}）", "Kernel threads ({n})", { n: kernelCount })}</label>}
                  />
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
              </CardContent>
            </Card>
            {detailPid !== null && state.hostId && <ProcessDetailDialog hostId={state.hostId} pid={detailPid} onClose={() => setDetailPid(null)} onOpen={setDetailPid} />}
            <Dialog
              open={Boolean(selected)}
              onOpenChange={(open) => !open && setSelected(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {tx("向进程 {name}（PID {pid}）发送结束信号（SIGTERM）。如果它是系统或面板依赖的服务，结束后相关功能会中断。", "Send SIGTERM to {name} (PID {pid}). If it is a system service or something the panel relies on, those features stop.", { name: selected?.name || selected?.command || "", pid: selected?.pid || "—" })}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setSelected(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant="destructive"
                    onClick={() => void terminate()}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}

export function parseProcesses(output: string): ProcessRow[] {
  return output
    .split(/\r?\n/)
    .map((raw) => {
      const match = raw
        .trim()
        .match(/^(\d+)\s+(\S+)\s+(\S+)\s+([\d.]+)\s+([\d.]+)/);
      return match
        ? {
            pid: Number(match[1]),
            user: match[2],
            command: match[3],
            cpu: match[4],
            memory: match[5],
            startTime: "-",
            elapsedSeconds: 0,
            raw,
          }
        : null;
    })
    .filter((row): row is ProcessRow => Boolean(row));
}
