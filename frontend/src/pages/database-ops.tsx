import { LoadingState, TableStateRow } from "@/components/ui/states";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useMemo, useState } from "react";
import { Activity, Gauge, HardDrive, Loader2, RefreshCw, Wrench, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage, responseError } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Checkbox } from "@/components/ui/checkbox";
import "@/i18n/pages/database-ops";

type Advice = { level: "good" | "warn" | "info"; title: string; detail: string };
export type TableRowInfo = { schema: string; name: string; engine: string; rows: number; data: number; index: number; free: number };
type Pending = { kind: "kill"; id: string; info: string } | { kind: "optimize" | "analyze" | "check"; table: TableRowInfo };

function rowsOf(data: unknown): string[][] {
  const response = (data as { response?: { rows?: unknown } } | undefined)?.response;
  return Array.isArray(response?.rows) ? (response.rows as string[][]) : [];
}

/** Turns ops_overview rows (status and variables, name/value) into a map. */
export function overviewMap(rows: string[][]): Record<string, string> {
  const map: Record<string, string> = {};
  for (const row of rows) if (row[0]) map[row[0].toLowerCase()] = row[1] ?? "";
  return map;
}

export function parseTables(rows: string[][]): TableRowInfo[] {
  return rows.filter((row) => row.length >= 7).map((row) => ({ schema: row[0], name: row[1], engine: row[2], rows: Number(row[3]) || 0, data: Number(row[4]) || 0, index: Number(row[5]) || 0, free: Number(row[6]) || 0 }));
}

/** Fragmented tables: at least 10 MB and 20% of the table reclaimable. */
export function fragmented(table: TableRowInfo) {
  return table.free >= 10 * 1024 * 1024 && table.free >= 0.2 * (table.data + table.index);
}

type Tx = ReturnType<typeof useI18n>["tx"];

/** Operations advice from global status and variables. Ratios only once the
 * server has seen enough traffic for them to mean something. */
export function databaseAdvice(values: Record<string, string>, tables: TableRowInfo[], tx: Tx): Advice[] {
  const n = (key: string) => Number(values[key.toLowerCase()]) || 0;
  const advice: Advice[] = [];
  const requests = n("Innodb_buffer_pool_read_requests");
  if (requests > 10000) {
    const hit = 1 - n("Innodb_buffer_pool_reads") / requests;
    advice.push(hit < 0.99
      ? { level: "warn", title: tx("缓冲池命中率 {p}%", "Buffer pool hit rate {p}%", { p: (hit * 100).toFixed(2) }), detail: tx("低于 99%，读请求经常落到磁盘。内存允许时可调大 innodb_buffer_pool_size（当前 {v}）。", "Below 99%: reads often hit disk. Raise innodb_buffer_pool_size (now {v}) if memory allows.", { v: formatBytes(n("innodb_buffer_pool_size")) }) }
      : { level: "good", title: tx("缓冲池命中率 {p}%", "Buffer pool hit rate {p}%", { p: (hit * 100).toFixed(2) }), detail: tx("缓存充足。", "The cache is large enough.") });
  }
  const max = n("max_connections");
  if (max > 0) {
    const used = n("Max_used_connections") / max;
    advice.push(used > 0.8
      ? { level: "warn", title: tx("连接数峰值 {u}/{m}", "Peak connections {u}/{m}", { u: n("Max_used_connections"), m: max }), detail: tx("峰值超过上限的 80%，接近会出现 Too many connections。检查应用连接池或调大 max_connections。", "Peak above 80% of the limit; check the app's pool or raise max_connections.") }
      : { level: "good", title: tx("连接数峰值 {u}/{m}", "Peak connections {u}/{m}", { u: n("Max_used_connections"), m: max }), detail: tx("连接余量充足。", "Plenty of headroom.") });
  }
  const tmp = n("Created_tmp_tables");
  if (tmp > 1000 && n("Created_tmp_disk_tables") / tmp > 0.25) {
    advice.push({ level: "warn", title: tx("磁盘临时表占 {p}%", "{p}% temporary tables on disk", { p: Math.round(n("Created_tmp_disk_tables") / tmp * 100) }), detail: tx("排序/分组的结果经常写盘。检查缺索引的 GROUP BY / ORDER BY，或同时调大 tmp_table_size 与 max_heap_table_size。", "Sorts and groupings often spill to disk; add indexes or raise tmp_table_size and max_heap_table_size together.") });
  }
  if ((values.slow_query_log || "").toUpperCase() !== "ON") {
    advice.push({ level: "info", title: tx("慢查询日志未开启", "Slow query log is off"), detail: tx("开启后才能找到慢 SQL（slow_query_log=ON，long_query_time 建议 1 秒）。", "Turn it on to find slow SQL (slow_query_log=ON, long_query_time 1s).") });
  } else if (n("Slow_queries") > 0) {
    advice.push({ level: "info", title: tx("累计慢查询 {n} 条", "{n} slow queries", { n: n("Slow_queries") }), detail: tx("阈值 {s} 秒，日志位于服务器的 slow_query_log_file。", "Threshold {s}s; see the server's slow query log file.", { s: values.long_query_time || "—" }) });
  }
  const uptime = n("Uptime");
  if (uptime > 3600 && n("Aborted_connects") / (uptime / 3600) > 20) {
    advice.push({ level: "warn", title: tx("失败连接 {n} 次", "{n} failed connections", { n: n("Aborted_connects") }), detail: tx("每小时超过 20 次，可能是密码错误的程序或暴力破解。数据库端口不应对公网开放，可在安全中心查看端口暴露。", "Over 20 per hour: a misconfigured app or brute force. Keep the port off the internet; see Security Center exposure.") });
  }
  const frag = tables.filter(fragmented);
  if (frag.length) advice.push({ level: "warn", title: tx("{n} 张表碎片较多", "{n} fragmented tables", { n: frag.length }), detail: tx("可回收 {s}。在下方表列表中对其执行「优化」（会先备份该库）。", "{s} reclaimable. Optimize them below (the database is backed up first).", { s: formatBytes(frag.reduce((sum, t) => sum + t.free, 0)) }) });
  const myisam = tables.filter((t) => t.engine.toLowerCase() === "myisam");
  if (myisam.length) advice.push({ level: "info", title: tx("{n} 张 MyISAM 表", "{n} MyISAM tables", { n: myisam.length }), detail: tx("MyISAM 不支持事务和崩溃恢复，建议在维护窗口转换为 InnoDB。", "MyISAM has no transactions or crash recovery; convert to InnoDB in a maintenance window.") });
  return advice;
}

function duration(seconds: number, tx: Tx) {
  if (seconds >= 86400) return tx("{n} 天", "{n}d", { n: Math.floor(seconds / 86400) });
  if (seconds >= 3600) return tx("{n} 小时", "{n}h", { n: Math.floor(seconds / 3600) });
  return tx("{n} 分钟", "{n}m", { n: Math.floor(seconds / 60) });
}

function opsError(error: unknown, t: ReturnType<typeof useI18n>["t"], tx: Tx) {
  const raw = error instanceof Error ? error.message : String(error || "");
  if (/invalid database request|request is invalid/i.test(raw)) return tx("这台主机的 Agent 版本不支持数据库运维工具，升级 Agent 后可用。", "This host's agent is too old for the operations tools; upgrade the agent.");
  return errorMessage(error, t);
}

export function DatabaseOps({ hostId, query, base }: { hostId: string; query: string; base: { engine: string; port: number; credentialId: string } }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [view, setView] = useState<"overview" | "processes" | "tables">("overview");
  const [pending, setPending] = useState<Pending | null>(null);
  const [backupFirst, setBackupFirst] = useState(true);
  const [acting, setActing] = useState(false);
  const [showSleep, setShowSleep] = useState(false);
  const load = (op: string) => (signal: AbortSignal) => v8Api.getDatabaseOps(hostId, op, { query, signal }).then((response) => { if (!response.success) throw responseError(response, t); return response; });
  const overview = useV8Query(load("overview"), [hostId, query], { passSignal: true, dedupKey: `db-ops-overview-${hostId}-${query}` });
  const tables = useV8Query(load("tables"), [hostId, query], { passSignal: true, dedupKey: `db-ops-tables-${hostId}-${query}` });
  const processes = useV8Query(load("processes"), [hostId, query], { enabled: view === "processes", passSignal: true, dedupKey: `db-ops-processes-${hostId}-${query}` });

  const values = useMemo(() => overviewMap(rowsOf(overview.data)), [overview.data]);
  const tableRows = useMemo(() => parseTables(rowsOf(tables.data)), [tables.data]);
  const advice = useMemo(() => (overview.data ? databaseAdvice(values, tableRows, tx) : []), [overview.data, values, tableRows, tx]);
  const processRows = rowsOf(processes.data).filter((row) => showSleep || row[4] !== "Sleep");
  const n = (key: string) => Number(values[key.toLowerCase()]) || 0;
  const uptime = n("Uptime");

  async function confirm() {
    if (!pending) return;
    setActing(true);
    try {
      if (pending.kind === "kill") {
        const response = await v8Api.runDatabaseOps(hostId, "kill", { ...base, target: pending.id, confirm: true });
        if (!response.success) throw responseError(response, t);
        toast(t("databaseOps.killedConnection", { id: pending.id }));
        processes.reload();
      } else {
        const table = pending.table;
        if (pending.kind === "optimize" && backupFirst) {
          const backup = await v8Api.createDatabaseBackup(hostId, { ...base, database: table.schema, confirm: true });
          if (!backup.success) throw new Error(t("databaseOps.thePreChangeBackup"));
        }
        const response = await v8Api.runDatabaseOps(hostId, pending.kind, { ...base, database: table.schema, target: table.name, confirm: true });
        if (!response.success) throw responseError(response, t);
        const result = rowsOf(response).map((row) => row.slice(2).join(" ")).filter(Boolean).join("；");
        toast(pending.kind === "check" ? t("databaseOps.checkFinished") : pending.kind === "optimize" ? t("databaseOps.optimized") : t("databaseOps.statisticsUpdated"), `${table.schema}.${table.name} ${result}`);
        tables.reload();
      }
      setPending(null);
    } catch (error) {
      toast(t("databaseOps.actionFailed"), opsError(error, t, tx));
    } finally {
      setActing(false);
    }
  }

  const tone = { good: "text-success", warn: "text-warning", info: "text-primary" } as const;
  const failed = overview.error || tables.error;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <TabBar>
          {([["overview", t("databaseOps.performance")], ["processes", t("databaseOps.processes")], ["tables", t("databaseOps.tables")]] as const).map(([value, label]) => (
            <TabBarItem key={value} active={view === value} onClick={() => setView(value)}>{label}</TabBarItem>
          ))}
        </TabBar>
        <Button variant="ghost" size="sm" className="ml-auto" onClick={() => { overview.reload(); tables.reload(); if (view === "processes") processes.reload(); }}><RefreshCw className={`h-4 w-4 ${overview.loading || tables.loading || processes.loading ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
      </div>
      {failed ? <p className="rounded-xl bg-muted/50 p-4 text-sm text-muted-foreground">{opsError(failed, t, tx)}</p> : view === "overview" ? (
        overview.loading && !overview.data ? <LoadingState className="py-6" /> : (
          <div className="space-y-4">
            <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(150px,1fr))]">
              {[
                [Activity, t("databaseOps.uptime"), uptime ? duration(uptime, tx) : "—"],
                [Gauge, "QPS", uptime ? (n("Questions") / uptime).toFixed(1) : "—"],
                [Activity, t("databaseOps.connections"), `${n("Threads_connected")} / ${n("max_connections") || "—"}`],
                [Activity, t("databaseOps.running"), String(n("Threads_running"))],
                [HardDrive, t("databaseOps.bufferPool"), formatBytes(n("innodb_buffer_pool_size"))],
                [HardDrive, t("databaseOps.dataSize"), formatBytes(tableRows.reduce((sum, item) => sum + item.data + item.index, 0))],
              ].map(([Icon, label, value]) => {
                const I = Icon as typeof Activity;
                return <div key={String(label)} className="rounded-xl border border-border/70 p-3"><p className="flex items-center gap-1.5 text-xs text-muted-foreground"><I className="h-3.5 w-3.5" />{String(label)}</p><p className="mt-1 text-lg font-semibold tabular-nums">{String(value)}</p></div>;
              })}
            </div>
            <p className="text-xs text-muted-foreground">{[values.version, values.version_comment].filter(Boolean).join(" · ")}{values.character_set_server ? ` · ${values.character_set_server}` : ""}</p>
            <ul className="space-y-2">
              {advice.map((item, index) => (
                <li key={index} className="rounded-xl border border-border/70 p-3">
                  <p className={`text-sm font-medium ${tone[item.level]}`}>{item.title}</p>
                  <p className="mt-0.5 text-xs text-muted-foreground">{item.detail}</p>
                </li>
              ))}
            </ul>
          </div>
        )
      ) : view === "processes" ? (
        processes.loading && !processes.data ? <LoadingState className="py-6" /> : processes.error ? <p className="text-sm text-destructive">{opsError(processes.error, t, tx)}</p> : (
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={showSleep} onChange={(event) => setShowSleep(event.target.checked)} />{t("databaseOps.showIdleSleepConnections")}</label>
            <Table>
              <TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("databaseOps.user")}</TableHead><TableHead>{t("databaseOps.host")}</TableHead><TableHead>{t("databaseOps.db")}</TableHead><TableHead>{t("databaseOps.state")}</TableHead><TableHead>{t("databaseOps.time")}</TableHead><TableHead>SQL</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>
                {processRows.length === 0 && <TableStateRow colSpan={8} title={t("databaseOps.nothingRunning")} />}
                {processRows.map((row) => (
                  <TableRow key={row[0]}>
                    <TableCell className="font-mono text-xs">{row[0]}</TableCell>
                    <TableCell className="text-xs">{row[1]}</TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">{row[2]}</TableCell>
                    <TableCell className="text-xs">{row[3] || "—"}</TableCell>
                    <TableCell className="text-xs">{[row[4], row[6]].filter(Boolean).join(" · ")}</TableCell>
                    <TableCell className={`text-xs tabular-nums ${Number(row[5]) > 30 && row[4] !== "Sleep" ? "font-semibold text-warning" : ""}`}>{row[5]}s</TableCell>
                    <TableCell className="max-w-[320px] truncate font-mono text-xs" title={row[7]}>{row[7] || "—"}</TableCell>
                    <TableCell className="text-right"><Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setPending({ kind: "kill", id: row[0], info: `${row[1]}@${row[2]} ${row[7] || row[4]}` })}><XCircle className="h-3.5 w-3.5" />{t("databaseOps.kill")}</Button></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )
      ) : tables.loading && !tables.data ? <LoadingState className="py-6" /> : (
        <Table>
          <TableHeader><TableRow><TableHead>{t("databaseOps.table")}</TableHead><TableHead>{t("databaseOps.engine")}</TableHead><TableHead className="text-right">{t("databaseOps.rowsEst")}</TableHead><TableHead className="text-right">{t("databaseOps.data")}</TableHead><TableHead className="text-right">{t("databaseOps.index")}</TableHead><TableHead className="text-right">{t("databaseOps.free")}</TableHead><TableHead className="text-right">{t("databaseOps.maintain")}</TableHead></TableRow></TableHeader>
          <TableBody>
            {tableRows.length === 0 && <TableStateRow colSpan={7} title={t("databaseOps.noUserTablesYet")} />}
            {tableRows.map((table) => (
              <TableRow key={`${table.schema}.${table.name}`}>
                <TableCell className="font-mono text-xs"><span className="text-muted-foreground">{table.schema}.</span>{table.name}</TableCell>
                <TableCell className={`text-xs ${table.engine.toLowerCase() === "myisam" ? "text-warning" : ""}`}>{table.engine}</TableCell>
                <TableCell className="text-right text-xs tabular-nums">{table.rows.toLocaleString()}</TableCell>
                <TableCell className="text-right text-xs tabular-nums">{formatBytes(table.data)}</TableCell>
                <TableCell className="text-right text-xs tabular-nums">{formatBytes(table.index)}</TableCell>
                <TableCell className={`text-right text-xs tabular-nums ${fragmented(table) ? "font-semibold text-warning" : "text-muted-foreground"}`}>{formatBytes(table.free)}</TableCell>
                <TableCell>
                  <div className="flex justify-end gap-1">
                    <Button size="sm" variant="ghost" onClick={() => setPending({ kind: "check", table })}>{t("databaseOps.check")}</Button>
                    <Button size="sm" variant="ghost" onClick={() => setPending({ kind: "analyze", table })}>{t("databaseOps.analyze")}</Button>
                    <Button size="sm" variant={fragmented(table) ? "outline" : "ghost"} onClick={() => { setBackupFirst(true); setPending({ kind: "optimize", table }); }}><Wrench className="h-3.5 w-3.5" />{t("databaseOps.optimize")}</Button>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !acting && setPending(null)}>
        <DialogContent>
          {pending && (
            <>
              <DialogHeader>
                <DialogTitle>{pending.kind === "kill" ? t("databaseOps.killConnection", { id: pending.id }) : pending.kind === "optimize" ? t("databaseOps.optimizeTable") : pending.kind === "analyze" ? t("databaseOps.analyzeTable") : t("databaseOps.checkTable")}</DialogTitle>
                <DialogDescription>
                  {pending.kind === "kill" ? t("databaseOps.theRunningStatementIs")
                    : pending.kind === "optimize" ? t("databaseOps.rebuildsTheTableAnd")
                    : pending.kind === "analyze" ? t("databaseOps.refreshesIndexStatisticsSo")
                    : t("databaseOps.readOnlyCheckFor")}
                </DialogDescription>
              </DialogHeader>
              <p className="rounded-lg bg-muted/40 p-3 font-mono text-xs break-all">{pending.kind === "kill" ? pending.info : `${pending.table.schema}.${pending.table.name} · ${formatBytes(pending.table.data + pending.table.index)}`}</p>
              {pending.kind === "optimize" && <label className="flex items-center gap-2 text-sm"><Checkbox checked={backupFirst} onChange={(event) => setBackupFirst(event.target.checked)} />{t("databaseOps.backUpFirstRecommended", { db: pending.table.schema })}</label>}
              <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button>
                <Button variant={pending.kind === "kill" ? "destructive" : "default"} onClick={() => void confirm()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{t("common.confirm")}</Button>
              </div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
