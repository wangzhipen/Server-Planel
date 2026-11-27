import { useEffect, useRef, useState } from "react";
import { Download, History, Loader2, Lock, LockOpen, Play, Search, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { clip } from "@/lib/ask-ai";
import { fileSafe, save } from "@/lib/chart-export";
import { AskAIButton } from "@/components/ask-ai-button";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AIFillButton } from "@/components/ai-entry/lazy";

type Engine = "mysql" | "postgresql";
type Column = { name: string };
type Result = { columns: Column[]; records: Array<Array<string | null>>; hasMore?: boolean; affectedRows?: number; output?: string; total?: number };
export type HistoryEntry = { sql: string; database: string; at: number; ms?: number; rows?: number; error?: string; readOnly: boolean };

const HISTORY_LIMIT = 50;
const READ_KINDS = new Set(["select", "show", "explain", "describe", "desc", "with", "values", "table"]);

/** First keyword after leading comments and brackets, like the server's check. */
export function sqlKind(sql: string, engine: Engine): string {
  let s = sql;
  for (;;) {
    s = s.replace(/^[\s(]+/, "");
    if (s.startsWith("--") || (engine === "mysql" && s.startsWith("#"))) {
      const n = s.indexOf("\n");
      if (n < 0) return "";
      s = s.slice(n + 1);
    } else if (s.startsWith("/*")) {
      const n = s.indexOf("*/");
      if (n < 0) return "";
      s = s.slice(n + 2);
    } else break;
  }
  return (/^[A-Za-z_]+/.exec(s)?.[0] || "").toLowerCase();
}

export function isReadStatement(sql: string, engine: Engine) {
  return READ_KINDS.has(sqlKind(sql, engine));
}

function csvCell(value: string | null) {
  if (value === null) return "";
  return /[",\n\r]/.test(value) ? `"${value.replace(/"/g, '""')}"` : value;
}

export function resultCsv(result: Result) {
  const lines = [result.columns.map((column) => csvCell(column.name)).join(",")];
  for (const row of result.records) lines.push(row.map(csvCell).join(","));
  return lines.join("\r\n");
}

/** History lives in this browser, per host and engine. */
function historyKey(hostId: string, engine: Engine) {
  return `server-panel:sql-history:${hostId}:${engine}`;
}
function readHistory(hostId: string, engine: Engine): HistoryEntry[] {
  try {
    const value = JSON.parse(localStorage.getItem(historyKey(hostId, engine)) || "[]");
    return Array.isArray(value) ? value.slice(0, HISTORY_LIMIT) : [];
  } catch {
    return [];
  }
}
function writeHistory(hostId: string, engine: Engine, entries: HistoryEntry[]) {
  try {
    localStorage.setItem(historyKey(hostId, engine), JSON.stringify(entries.slice(0, HISTORY_LIMIT)));
  } catch {
    // Storage full or blocked: history is a convenience.
  }
}

type Template = { label: [string, string]; hint: [string, string]; sql: string };

const TEMPLATES: Record<Engine, Template[]> = {
  mysql: [
    { label: ["慢查询 Top 20", "Slowest queries"], hint: ["按总耗时排序，来自 performance_schema", "By total time, from performance_schema"], sql: "SELECT LEFT(DIGEST_TEXT, 300) AS query, SCHEMA_NAME AS db, COUNT_STAR AS calls,\n  ROUND(SUM_TIMER_WAIT / 1e12, 3) AS total_s, ROUND(AVG_TIMER_WAIT / 1e9, 2) AS avg_ms,\n  SUM_ROWS_EXAMINED AS rows_examined, SUM_NO_INDEX_USED AS no_index, LAST_SEEN\nFROM performance_schema.events_statements_summary_by_digest\nWHERE DIGEST_TEXT IS NOT NULL\nORDER BY SUM_TIMER_WAIT DESC\nLIMIT 20" },
    { label: ["复制状态", "Replication status"], hint: ["MySQL 8.0.22+ / MariaDB 10.5+；旧版本用下一项", "MySQL 8.0.22+ / MariaDB 10.5+; older ones use the next"], sql: "SHOW REPLICA STATUS" },
    { label: ["复制状态（旧版本）", "Replication status (older)"], hint: ["SHOW SLAVE STATUS", "SHOW SLAVE STATUS"], sql: "SHOW SLAVE STATUS" },
    { label: ["二进制日志", "Binary logs"], hint: ["binlog 文件和大小", "Binlog files and sizes"], sql: "SHOW BINARY LOGS" },
    { label: ["锁等待", "Lock waits"], hint: ["谁在等谁（sys 库）", "Who waits for whom (sys schema)"], sql: "SELECT wait_age, locked_table, waiting_pid, LEFT(waiting_query, 200) AS waiting_query,\n  blocking_pid, LEFT(blocking_query, 200) AS blocking_query\nFROM sys.innodb_lock_waits" },
    { label: ["未使用的索引", "Unused indexes"], hint: ["自启动以来没被用过的索引（sys 库）", "Indexes unused since start (sys schema)"], sql: "SELECT * FROM sys.schema_unused_indexes" },
    { label: ["全表扫描最多的语句", "Most full scans"], hint: ["没用上索引的语句", "Statements without an index"], sql: "SELECT LEFT(query, 300) AS query, db, exec_count, no_index_used_count, rows_examined_avg\nFROM sys.statements_with_full_table_scans\nORDER BY no_index_used_count DESC\nLIMIT 20" },
    { label: ["最大的表", "Largest tables"], hint: ["数据 + 索引大小", "Data plus index size"], sql: "SELECT TABLE_SCHEMA AS db, TABLE_NAME AS name, TABLE_ROWS AS rows_approx,\n  ROUND((DATA_LENGTH + INDEX_LENGTH) / 1048576, 1) AS size_mb\nFROM information_schema.TABLES\nWHERE TABLE_SCHEMA NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')\nORDER BY DATA_LENGTH + INDEX_LENGTH DESC\nLIMIT 20" },
  ],
  postgresql: [
    { label: ["慢查询 Top 20", "Slowest queries"], hint: ["需要 pg_stat_statements 扩展（PostgreSQL 13+）", "Needs the pg_stat_statements extension (PostgreSQL 13+)"], sql: "SELECT left(query, 300) AS query, calls, round(total_exec_time::numeric / 1000, 3) AS total_s,\n  round(mean_exec_time::numeric, 2) AS avg_ms, rows\nFROM pg_stat_statements\nORDER BY total_exec_time DESC\nLIMIT 20" },
    { label: ["正在执行的语句", "Running queries"], hint: ["pg_stat_activity 里非空闲的连接", "Non-idle sessions in pg_stat_activity"], sql: "SELECT pid, usename, datname, state, now() - query_start AS running, wait_event, left(query, 200) AS query\nFROM pg_stat_activity\nWHERE state <> 'idle' AND pid <> pg_backend_pid()\nORDER BY query_start" },
    { label: ["复制状态（主库）", "Replication (primary)"], hint: ["连到这台的从库和延迟", "Replicas of this server and their lag"], sql: "SELECT client_addr, application_name, state, sync_state, sent_lsn, replay_lsn, write_lag, replay_lag\nFROM pg_stat_replication" },
    { label: ["复制状态（从库）", "Replication (replica)"], hint: ["是否为从库，最后回放时间", "Whether this is a replica, last replay"], sql: "SELECT pg_is_in_recovery() AS replica, pg_last_xact_replay_timestamp() AS last_replay,\n  now() - pg_last_xact_replay_timestamp() AS lag" },
    { label: ["锁等待", "Lock waits"], hint: ["被阻塞的连接和阻塞者", "Blocked sessions and who blocks them"], sql: "SELECT pid, pg_blocking_pids(pid) AS blocked_by, now() - query_start AS waiting, left(query, 200) AS query\nFROM pg_stat_activity\nWHERE cardinality(pg_blocking_pids(pid)) > 0" },
    { label: ["最大的表", "Largest tables"], hint: ["表 + 索引 + TOAST 大小", "Table, index and TOAST size"], sql: "SELECT schemaname, relname, n_live_tup AS rows, pg_size_pretty(pg_total_relation_size(relid)) AS size\nFROM pg_stat_user_tables\nORDER BY pg_total_relation_size(relid) DESC\nLIMIT 20" },
    { label: ["未使用的索引", "Unused indexes"], hint: ["统计重置以来没被扫描过", "Never scanned since statistics reset"], sql: "SELECT schemaname, relname, indexrelname, pg_size_pretty(pg_relation_size(indexrelid)) AS size\nFROM pg_stat_user_indexes\nWHERE idx_scan = 0\nORDER BY pg_relation_size(indexrelid) DESC" },
  ],
};

/** The SQL editor: one statement at a time, read-only unless switched off. */
export function DatabaseSQL({ hostId, engine, port, credentialId, databases }: { hostId: string; engine: Engine; port: number; credentialId: string; databases: string[] }) {
  const { t, tx } = useI18n();
  const [database, setDatabase] = useState("");
  const [sql, setSql] = useState("");
  const [readOnly, setReadOnly] = useState(true);
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const [failure, setFailure] = useState("");
  const [elapsed, setElapsed] = useState<number | null>(null);
  const [history, setHistory] = useState<HistoryEntry[]>(() => readHistory(hostId, engine));
  const [panel, setPanel] = useState<"templates" | "history">("templates");
  const [confirming, setConfirming] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  const editor = useRef<HTMLTextAreaElement>(null);
  const abort = useRef<AbortController | null>(null);

  useEffect(() => {
    abort.current?.abort();
    abort.current = null;
    setRunning(false);
    setHistory(readHistory(hostId, engine));
    setResult(null);
    setFailure("");
    setDatabase("");
  }, [hostId, engine]);
  useEffect(() => () => abort.current?.abort(), []);

  function remember(entry: HistoryEntry) {
    setHistory((current) => {
      const next = [entry, ...current.filter((item) => item.sql !== entry.sql || item.database !== entry.database)].slice(0, HISTORY_LIMIT);
      writeHistory(hostId, engine, next);
      return next;
    });
  }

  async function run(statement: string, options: { readOnly: boolean; confirm?: boolean }) {
    const text = statement.trim();
    if (!text || running) return;
    if (!options.readOnly && !options.confirm && !isReadStatement(text, engine)) {
      setConfirming(text);
      return;
    }
    abort.current?.abort();
    const controller = new AbortController();
    abort.current = controller;
    setRunning(true);
    setFailure("");
    const started = performance.now();
    try {
      const response = await v8Api.call<{ response?: Result; milliseconds?: number }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/sql`, {
        engine, port, credentialId, database: database || undefined, sql: text, readOnly: options.readOnly, confirm: Boolean(options.confirm),
      }, { signal: controller.signal });
      if (controller.signal.aborted) return;
      const value: Result = { columns: [], records: [], ...response.response };
      const ms = response.milliseconds ?? Math.round(performance.now() - started);
      setResult(value);
      setElapsed(ms);
      setFilter("");
      remember({ sql: text, database, at: Date.now(), ms, rows: value.columns.length ? value.records.length : value.affectedRows, readOnly: options.readOnly });
    } catch (error) {
      if (controller.signal.aborted) return;
      const message = errorMessage(error, t);
      setFailure(message);
      setResult(null);
      remember({ sql: text, database, at: Date.now(), error: message.slice(0, 200), readOnly: options.readOnly });
    } finally {
      if (abort.current === controller) {
        abort.current = null;
        setRunning(false);
      }
    }
  }

  /** The selected text when there is a selection, else the whole editor. */
  function current() {
    const area = editor.current;
    if (area && area.selectionEnd > area.selectionStart) return area.value.slice(area.selectionStart, area.selectionEnd);
    return sql;
  }

  function explain() {
    const statement = current().trim().replace(/;+\s*$/, "");
    if (!statement) return;
    void run(/^explain\b/i.test(statement) ? statement : `EXPLAIN ${statement}`, { readOnly: true });
  }

  const shown = result && filter.trim()
    ? result.records.filter((row) => row.some((cell) => cell !== null && cell.toLowerCase().includes(filter.trim().toLowerCase())))
    : result?.records || [];
  const exportName = fileSafe(`sql-${database || engine}-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-")}`);
  const pendingWrite = !readOnly && sql.trim() !== "" && !isReadStatement(current(), engine);

  return (
    <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_260px]">
      <div className="min-w-0 space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-2 text-sm">
            <span className="text-muted-foreground">{tx("数据库", "Database")}</span>
            <Select className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" value={database} onChange={(event) => setDatabase(event.target.value)}>
              <option value="">{engine === "postgresql" ? "postgres" : tx("（不指定）", "(none)")}</option>
              {databases.map((name) => <option key={name} value={name}>{name}</option>)}
            </Select>
          </label>
          <PlainButton
            type="button"
            onClick={() => setReadOnly(!readOnly)}
            aria-pressed={readOnly}
            title={readOnly ? tx("只读：语句在只读会话中执行，数据库会拒绝任何写入", "Read-only: statements run in a read-only session, the database refuses any write") : tx("可写：修改数据的语句执行前会再确认一次", "Writable: statements that change data are confirmed first")}
            className={cn("inline-flex h-9 items-center gap-1.5 rounded-lg border px-3 text-sm", readOnly ? "border-success/40 bg-success/10 text-success" : "border-warning/50 bg-warning/10 text-warning")}
          >
            {readOnly ? <Lock className="h-4 w-4" /> : <LockOpen className="h-4 w-4" />}
            {readOnly ? tx("只读模式", "Read-only") : tx("可写模式", "Writable")}
          </PlainButton>
          <div className="ml-auto flex flex-wrap gap-2">
            <AIFillButton kind="sql" value={sql} onFill={setSql} hostId={hostId} hint={`engine: ${engine}${database ? `, database: ${database}` : ""}`} />
            <Button size="sm" variant="outline" disabled={running || !sql.trim()} onClick={explain} title={tx("查看执行计划，不会执行语句", "Show the plan without running the statement")}><Search className="h-4 w-4" />EXPLAIN</Button>
            <Button size="sm" disabled={running || !sql.trim()} onClick={() => void run(current(), { readOnly })}>
              {running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}
            </Button>
          </div>
        </div>
        <Textarea
          ref={editor}
          value={sql}
          onChange={(event) => setSql(event.target.value)}
          onKeyDown={(event) => {
            if ((event.ctrlKey || event.metaKey) && event.key === "Enter") {
              event.preventDefault();
              void run(current(), { readOnly });
            }
          }}
          spellCheck={false}
          rows={8}
          placeholder={engine === "postgresql" ? "SELECT * FROM pg_stat_activity" : "SELECT * FROM information_schema.PROCESSLIST"}
          aria-label={tx("SQL 语句", "SQL statement")}
          className="min-h-40 w-full resize-y rounded-lg border bg-muted/30 p-3 font-mono text-sm leading-relaxed outline-none focus:ring-2 focus:ring-ring"
        />
        <p className="text-xs text-muted-foreground">
          {tx("Ctrl+Enter 执行；选中一部分只执行选中的语句。一次一条语句，最多返回 {n} 行，超过 25 秒会被中止。", "Ctrl+Enter runs; with a selection only the selection runs. One statement at a time, up to {n} rows, stopped after 25 seconds.", { n: 1000 })}
          {pendingWrite && <span className="ml-1 text-warning">{tx("这条语句会修改数据，执行前会让你确认。", "This statement changes data; you will be asked to confirm.")}</span>}
        </p>

        {failure && (
          <div role="alert" className="space-y-2 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm">
            <p className="whitespace-pre-wrap break-words font-mono text-xs text-destructive">{failure}</p>
            <AskAIButton compact hostId={hostId} label={tx("让 AI 看看这个错误", "Ask AI about this error")} prompt={() => tx("这条 {engine} 语句执行失败，请解释原因并给出改正后的语句：\n\n```sql\n{sql}\n```\n\n错误：{error}", "This {engine} statement failed. Explain why and give a corrected statement:\n\n```sql\n{sql}\n```\n\nError: {error}", { engine, sql: clip(current(), 3000), error: failure })} />
          </div>
        )}

        {result && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              {result.columns.length > 0
                ? <span>{tx("{n} 行", "{n} rows", { n: result.records.length })}{result.hasMore ? tx("（只显示前 {n} 行）", " (first {n} only)", { n: result.records.length }) : ""}</span>
                : <span>{tx("执行成功，影响 {n} 行", "Done, {n} rows affected", { n: result.affectedRows ?? 0 })}</span>}
              {elapsed !== null && <span>· {elapsed} ms</span>}
              {result.columns.length > 0 && (
                <>
                  <Input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={tx("在结果里筛选", "Filter results")} className="ml-auto h-7 w-40 rounded-md border bg-background px-2 text-xs" />
                  <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => save(new Blob(["﻿" + resultCsv(result)], { type: "text/csv;charset=utf-8" }), `${exportName}.csv`)}><Download className="h-3.5 w-3.5" />CSV</Button>
                  <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => save(new Blob([JSON.stringify(result.records.map((row) => Object.fromEntries(result.columns.map((column, index) => [column.name, row[index] ?? null]))), null, 2)], { type: "application/json" }), `${exportName}.json`)}><Download className="h-3.5 w-3.5" />JSON</Button>
                  <AskAIButton compact hostId={hostId} prompt={() => tx("请分析这条 {engine} 语句和它的结果（{n} 行），指出值得注意的地方和优化建议：\n\n```sql\n{sql}\n```\n\n结果（CSV，可能已截断）：\n```\n{csv}\n```", "Look at this {engine} statement and its result ({n} rows); point out anything notable and how to improve it:\n\n```sql\n{sql}\n```\n\nResult (CSV, may be truncated):\n```\n{csv}\n```", { engine, n: result.records.length, sql: clip(current(), 2000), csv: clip(resultCsv({ ...result, records: result.records.slice(0, 60) }), 5000) })} />
                </>
              )}
            </div>
            {result.output && <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{result.output}</pre>}
            {result.columns.length > 0 && (
              <div className="max-h-[calc(var(--panel-viewport-height,100dvh)-22rem)] overflow-auto rounded-lg border">
                <table className="w-full border-collapse text-xs">
                  <thead className="sticky top-0 bg-muted">
                    <tr>{result.columns.map((column, index) => <th key={index} className="whitespace-nowrap border-b px-2 py-1.5 text-left font-medium">{column.name}</th>)}</tr>
                  </thead>
                  <tbody>
                    {shown.map((row, rowIndex) => (
                      <tr key={rowIndex} className="odd:bg-background even:bg-muted/20 hover:bg-primary/5">
                        {result.columns.map((_, index) => {
                          const cell = row[index] ?? null;
                          return <td key={index} title={cell ?? "NULL"} className="max-w-xs truncate border-b px-2 py-1 font-mono">{cell === null ? <span className="italic text-muted-foreground">NULL</span> : cell}</td>;
                        })}
                      </tr>
                    ))}
                  </tbody>
                </table>
                {shown.length === 0 && <p className="p-4 text-center text-xs text-muted-foreground">{filter ? tx("没有匹配的行", "No matching rows") : tx("没有返回行", "No rows")}</p>}
              </div>
            )}
          </div>
        )}
      </div>

      <aside className="min-w-0 space-y-2">
        <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5 text-sm">
          <PlainButton type="button" role="tab" aria-selected={panel === "templates"} onClick={() => setPanel("templates")} className={cn("h-7 rounded-md px-3", panel === "templates" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{tx("常用", "Common")}</PlainButton>
          <PlainButton type="button" role="tab" aria-selected={panel === "history"} onClick={() => setPanel("history")} className={cn("h-7 rounded-md px-3", panel === "history" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{tx("历史 ({n})", "History ({n})", { n: history.length })}</PlainButton>
        </div>
        {panel === "templates" ? (
          <ul className="space-y-1">
            {TEMPLATES[engine].map((template) => (
              <li key={template.sql}>
                <PlainButton type="button" className="w-full rounded-lg border p-2 text-left hover:bg-muted/50" onClick={() => { setSql(template.sql); void run(template.sql, { readOnly: true }); }}>
                  <span className="block text-sm font-medium">{tx(...template.label)}</span>
                  <span className="block text-xs text-muted-foreground">{tx(...template.hint)}</span>
                </PlainButton>
              </li>
            ))}
          </ul>
        ) : (
          <div className="space-y-1">
            {history.length === 0 && <p className="p-2 text-xs text-muted-foreground"><History className="mr-1 inline h-3.5 w-3.5" />{tx("执行过的语句会记在这台电脑的浏览器里。", "Statements you run are kept in this browser.")}</p>}
            {history.map((entry) => (
              <PlainButton key={`${entry.at}-${entry.sql}`} type="button" title={entry.sql} className="block w-full rounded-lg border p-2 text-left hover:bg-muted/50" onClick={() => { setSql(entry.sql); setDatabase(databases.includes(entry.database) ? entry.database : ""); }}>
                <span className="line-clamp-2 break-all font-mono text-xs">{entry.sql}</span>
                <span className={cn("mt-0.5 block text-micro", entry.error ? "text-destructive" : "text-muted-foreground")}>
                  {new Date(entry.at).toLocaleString()}{entry.database ? ` · ${entry.database}` : ""}
                  {entry.error ? ` · ${tx("失败", "failed")}` : entry.ms !== undefined ? ` · ${entry.ms} ms` : ""}
                  {!entry.readOnly ? ` · ${tx("可写", "write")}` : ""}
                </span>
              </PlainButton>
            ))}
            {history.length > 0 && <Button size="sm" variant="ghost" onClick={() => { setHistory([]); writeHistory(hostId, engine, []); }}><Trash2 className="h-4 w-4" />{tx("清空历史", "Clear history")}</Button>}
          </div>
        )}
      </aside>

      <Dialog open={confirming !== null} onOpenChange={(open) => { if (!open) setConfirming(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{tx("执行会修改数据的语句？", "Run a statement that changes data?")}</DialogTitle>
            <DialogDescription>{tx("这条语句会直接在{db}上执行，不能撤销。重要数据请先备份。", "It runs directly on {db} and cannot be undone. Back up important data first.", { db: database || (engine === "postgresql" ? "postgres" : tx("数据库服务器", "the database server")) })}</DialogDescription>
          </DialogHeader>
          <pre className="max-h-60 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{confirming}</pre>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setConfirming(null)}>{tx("取消", "Cancel")}</Button>
            <Button variant="destructive" onClick={() => { const statement = confirming || ""; setConfirming(null); void run(statement, { readOnly: false, confirm: true }); }}>{tx("确认执行", "Run it")}</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
