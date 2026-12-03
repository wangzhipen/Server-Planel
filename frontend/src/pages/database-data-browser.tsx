import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, ChevronLeft, ChevronRight, Columns3, Eye, KeyRound, Loader2, Pencil, Plus, RefreshCw, Rows3, Search, Table2, Trash2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FailureReasonCard } from "@/components/failure-reason";
import { DatabaseSelect } from "@/pages/database-select";
import { useAccountProfile } from "@/pages/account-settings";
import { formatBytes } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AlterTableDialog, CreateTableDialog, CsvImportDialog } from "@/pages/database-tools";

type Column = { name: string; type: string; primary: boolean; nullable: boolean; generated: boolean; autoIncrement: boolean; hasDefault: boolean };
type Data = { columns?: Column[]; tables?: string[]; records?: (string | null)[][]; hasMore?: boolean; total?: number; insertId?: string };
type Draft = Record<string, { mode: "value" | "null" | "default"; value: string }>;
type TableStats = { engine: string; rows: number; data: number; index: number; collation: string };
type Kind = "number" | "bool" | "date" | "json" | "binary" | "text";
const field = "h-9 rounded-lg border bg-background px-3 text-sm";

/** How a column's values are shown and edited, from its SQL type. */
export function columnKind(type: string): Kind {
  const t = type.toLowerCase();
  if (/^(tinyint\(1\)|bool|boolean|bit\(1\))/.test(t)) return "bool";
  if (/^(tinyint|smallint|mediumint|int|integer|bigint|decimal|numeric|float|double|real|year)\b/.test(t)) return "number";
  if (/^(date|datetime|timestamp|time)\b/.test(t)) return "date";
  if (/^json\b/.test(t)) return "json";
  if (/blob|binary|^bit\b|geometry/.test(t)) return "binary";
  return "text";
}

function prettyJSON(value: string) {
  try { return JSON.stringify(JSON.parse(value), null, 2); } catch { return value; }
}

function dataError(error: unknown, tx: ReturnType<typeof useI18n>["tx"]) {
  const message = error instanceof Error ? error.message : String(error);
  if (/row changed|refresh before/i.test(message)) return tx("这条数据已经变化或不存在，请刷新后重新查看。", "The row changed or no longer exists. Refresh before editing again.");
  if (/value rejected/i.test(message)) return tx("数据库拒绝了字段值，请检查类型、必填字段和唯一键。", "The database rejected a value. Check types, required fields and unique keys.");
  if (/upgraded MySQL Agent/i.test(message)) return tx("此主机的 Agent 需要升级后才能管理数据行。", "Upgrade this host's Agent to manage table rows.");
  if (/too large/i.test(message)) return tx("结果过大，请减少每页数量或使用精确筛选。", "The result is too large. Reduce the page size or use an exact filter.");
  return message;
}

function Cell({ value, kind, tx }: { value: string | null; kind: Kind; tx: ReturnType<typeof useI18n>["tx"] }) {
  if (value === null) return <span className="text-micro italic text-muted-foreground/70">NULL</span>;
  if (value === "") return <span className="text-micro text-muted-foreground/70">{tx("（空）", "(empty)")}</span>;
  if (kind === "bool") return <span className={cn("inline-flex h-5 items-center rounded px-1.5 text-micro font-medium", value === "0" ? "bg-muted text-muted-foreground" : "bg-success/15 text-success")}>{value === "0" ? "false" : value === "1" ? "true" : value}</span>;
  if (kind === "number") return <span className="block text-right font-mono text-xs tabular-nums">{value}</span>;
  if (kind === "date") return <span className="whitespace-nowrap font-mono text-xs tabular-nums">{value}</span>;
  if (kind === "binary") return <span className="block max-w-48 truncate font-mono text-micro text-muted-foreground" title={value}>{value}</span>;
  if (kind === "json") return <span className="block max-w-72 truncate font-mono text-xs text-primary/90" title={value}>{value}</span>;
  return <span className="block max-w-72 truncate text-xs" title={value}>{value}</span>;
}

/** Explorer for one MySQL database: its tables with sizes, then a table's
 * rows (typed, paged, filterable, editable by primary key) and structure.
 * All cells remain strings/NULL: no JS-number conversion of BIGINT/DECIMAL. */
export function DatabaseDataBrowser({ hostId, database, credentialId, port, engine, onClose }: { hostId: string; database: string; credentialId: string; port: number; engine: string; onClose: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const account = useAccountProfile();
  const writable = account.profile?.role === "admin";
  const [confirm, confirmation] = useConfirm();
  const [tables, setTables] = useState<string[]>([]);
  const [stats, setStats] = useState<Map<string, TableStats>>(new Map());
  const [tableSearch, setTableSearch] = useState("");
  const visibleTables = tables;
 const [tableMode,setTableMode]=useState("contains");
 const [tableOffset,setTableOffset]=useState(0);
 const [tableTotal,setTableTotal]=useState(0);
 const [tablesMore,setTablesMore]=useState(false);
 const tableRequest=useRef<AbortController>();
  const [table, setTable] = useState("");
  const [view, setView] = useState<"data" | "structure">("data");
  const [data, setData] = useState<Data>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [limit, setLimit] = useState(25);
  const [offset, setOffset] = useState(0);
  const [filterColumn, setFilterColumn] = useState("");
  const [filterValue, setFilterValue] = useState("");
  const [filterNull, setFilterNull] = useState(false);
  const [filters, setFilters] = useState<Record<string, string | null>>({});
  const [detail, setDetail] = useState<(string | null)[] | null>(null);
  const [editor, setEditor] = useState<{ row: (string | null)[] | null; draft: Draft } | null>(null);
  const generation = useRef(0);
  const mutationEpoch = useRef(0);
  const alive = useRef(true);
  const request = useRef<AbortController>();
  useEffect(() => { alive.current = true; return () => { alive.current = false; request.current?.abort(); generation.current++; }; }, []);
  const columns = data.columns || [];
  const kinds = useMemo(() => columns.map((column) => columnKind(column.type)), [columns]);
  const hasBinary = kinds.includes("binary");
  const editable = writable && columns.some((c) => c.primary) && !hasBinary;
  const [tool, setTool] = useState<"" | "create" | "alter" | "csv">("");
  const target = { hostId, engine, port, credentialId, database };
  const base = { hostId, engine, port, credentialId, database };
  async function call(action: string, payload: object, signal?: AbortSignal) {
    const response = await v8Api.call<{ success: boolean; response: Data; message?: string }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/data/${action}`, { ...base, ...payload }, { signal });
    if (!response.success) throw new Error(response.message || tx("数据库请求失败", "Database request failed"));
    return response.response;
  }
  function reloadTables(signal?: AbortSignal) {
    setBusy(true);
    tableRequest.current?.abort();
    const controller=new AbortController(); tableRequest.current=controller;
    const abort=()=>controller.abort();signal?.addEventListener("abort",abort,{once:true});
    call("tables", { tableSearch:tableSearch.trim(),tableMatch:tableMode,limit:100,offset:tableOffset }, controller.signal)
      .then((result)=>{if(tableRequest.current===controller&&!controller.signal.aborted){setTables(result.tables||[]);setTableTotal(result.total||0);setTablesMore(Boolean(result.hasMore));setError("");}})
      .catch((e)=>{if(tableRequest.current===controller&&!controller.signal.aborted)setError(dataError(e,tx));})
      .finally(()=>{signal?.removeEventListener("abort",abort);if(tableRequest.current===controller&&!controller.signal.aborted)setBusy(false);});
    if(tableSearch||tableOffset) return;

    // Sizes and row estimates come from information_schema; optional.
    const query = `?engine=${engine}&credentialId=${encodeURIComponent(credentialId)}&port=${port}&database=${encodeURIComponent(database)}`;
    v8Api.getDatabaseOps(hostId, "tables", { query, signal }).then((response) => {
      const rows = ((response as { response?: { rows?: string[][] } }).response?.rows) || [];
      const next = new Map<string, TableStats>();
      for (const [schema, name, tableEngine, rowCount, dataBytes, indexBytes, , collation] of rows) {
        if (schema === database) next.set(name, { engine: tableEngine, rows: Number(rowCount) || 0, data: Number(dataBytes) || 0, index: Number(indexBytes) || 0, collation });
      }
      if (!signal?.aborted) setStats(next);
    }).catch(() => undefined);
  }
  useEffect(() => {
    const controller = new AbortController();
    const timer=window.setTimeout(()=>reloadTables(controller.signal),250);
    return () => {window.clearTimeout(timer);controller.abort();tableRequest.current?.abort();};
  }, [hostId, database, engine, port, credentialId, tableSearch, tableMode, tableOffset]);
  async function load() {
    if (!table) return;
    request.current?.abort();
    const controller = new AbortController(); request.current = controller;
    const current = ++generation.current;
    setBusy(true); setError("");
    try { const result = await call("query", { table, limit, offset, filters }, controller.signal); if (alive.current && current === generation.current) setData(result); }
    catch (e) { if (alive.current && current === generation.current && !controller.signal.aborted) { setError(dataError(e, tx)); setData({}); } }
    finally { if (alive.current && current === generation.current) setBusy(false); }
  }
  useEffect(() => { void load(); return () => request.current?.abort(); }, [table, limit, offset, filters]);
  function edit(row: (string | null)[] | null) {
    const draft = Object.create(null) as Draft;
    columns.forEach((c, i) => { const value = row?.[i]; draft[c.name] = { mode: row ? value === null ? "null" : "value" : c.generated || c.autoIncrement || c.hasDefault ? "default" : c.nullable ? "null" : "value", value: value ?? "" }; });
    setEditor({ row, draft });
  }
  function snapshot(row: (string | null)[]) { return Object.fromEntries(columns.map((c, i) => [c.name, row[i]])); }
  function primary(row: (string | null)[]) { return Object.fromEntries(columns.map((c, i) => [c, i] as const).filter(([c]) => c.primary).map(([c, i]) => [c.name, row[i]])); }
  async function showDetail(row: (string | null)[]) {
    const key = primary(row);
    if (!Object.keys(key).length || Object.keys(key).length > 10 || hasBinary) { setDetail(row); return; }
    setBusy(true); setError("");
    request.current?.abort(); const controller = new AbortController(); request.current = controller;
    try { const result = await call("query", { table, filters: key, limit: 1, offset: 0 }, controller.signal); if (!alive.current || controller.signal.aborted) return; if (JSON.stringify((result.columns || []).map(c => [c.name, c.type, c.primary])) !== JSON.stringify(columns.map(c => [c.name, c.type, c.primary]))) throw new Error(tx("表结构已变化，请刷新后重新查看。", "The table structure changed. Refresh before opening the row.")); if (!result.records?.length) throw new Error(tx("这条数据已不存在，请刷新。", "This row no longer exists. Refresh the table.")); setDetail(result.records[0]); }
    catch (e) { if (alive.current && !controller.signal.aborted) setError(dataError(e, tx)); }
    finally { if (alive.current && !controller.signal.aborted) setBusy(false); }
  }
  async function mutate(action: "insert" | "update" | "delete", row: (string | null)[] | null, values = {} as Record<string, string | null>) {
    const epoch = mutationEpoch.current;
    const currentScope = () => alive.current && epoch === mutationEpoch.current;
    const label = action === "delete" ? tx("删除这条数据", "Delete this row") : action === "update" ? tx("保存这条数据", "Save this row") : tx("新增一条数据", "Insert a row");
    if (!await confirm(action === "insert" ? tx("确认向 {d}.{t} 新增一条数据？", "Insert a row into {d}.{t}?", { d: database, t: table }) : tx("确认{action}？仅操作当前选中记录，主键：{key}", "Confirm {action}? Only the selected row is affected. Key: {key}", { action: label, key: JSON.stringify(primary(row!)) }), { title: label, confirmLabel: tx("确认", "Confirm"), destructive: action === "delete" })) return;
    if (!currentScope()) return;
    setBusy(true); setError("");
    try {
      const result = await call(action, { table, values, key: row ? primary(row) : {}, original: row ? snapshot(row) : {}, confirm: true });
      if (!currentScope()) return;
      setEditor(null); setDetail(null); toast(tx("操作完成", "Done"), label);
      const keys = columns.filter(c => c.primary);
      const inserted = Object.fromEntries(keys.map(c => [c.name, c.autoIncrement && result.insertId && result.insertId !== "0" ? result.insertId : values[c.name] ?? null]));
      if (action === "insert" && keys.length > 0 && keys.length <= 10 && Object.values(inserted).every(value => value !== null)) {
        setFilters(inserted); setOffset(0); setFilterColumn(keys.length === 1 ? keys[0].name : ""); setFilterValue(keys.length === 1 ? String(inserted[keys[0].name]) : ""); setFilterNull(false);
      } else { await load(); }
    }
    catch (e) { if (currentScope()) { setError(dataError(e, tx)); toast(tx("操作失败", "Failed"), dataError(e, tx)); } }
    finally { if (currentScope()) setBusy(false); }
  }
  function save() {
    if (!editor) return;
    const values: Record<string, string | null> = {};
    columns.forEach((c, i) => {
      const draft = editor.draft[c.name];
      if (c.generated || editor.row && c.primary || draft.mode === "default") return;
      const value = draft.mode === "null" ? null : draft.value;
      if (!editor.row || value !== editor.row[i]) values[c.name] = value;
    });
    if (!Object.keys(values).length) { toast(tx("没有需要保存的字段", "No fields to save")); return; }
    void mutate(editor.row ? "update" : "insert", editor.row, values);
  }
  function chooseTable(name: string) { mutationEpoch.current++; request.current?.abort(); generation.current++; setTable(name); setView("data"); setOffset(0); setFilters({}); setFilterColumn(""); setFilterValue(""); setFilterNull(false); setData({}); setDetail(null); setEditor(null); setError(""); setBusy(false); }
  const tableStats = table ? stats.get(table) : undefined;
  const activeFilter = Object.keys(filters).length > 0;

  const sidebar = (
    <aside className="flex min-h-0 flex-col rounded-xl border bg-card lg:max-h-[calc(100vh-14rem)]">
      <div className="flex items-center gap-2 border-b p-2">
        <Search className="ml-1 h-4 w-4 shrink-0 text-muted-foreground" />
        <Input aria-label={tx("搜索数据表", "Search tables")} className="h-8 min-w-0 flex-1 bg-transparent text-sm outline-none" value={tableSearch} onChange={(e) => {setTableSearch(e.target.value);setTableOffset(0);}} placeholder={tx("搜索表名", "Search tables")} />
        <span className="shrink-0 text-micro tabular-nums text-muted-foreground">{tableTotal}</span>
      </div>
      <div className="flex items-center gap-1 border-b p-2">
        <Button variant={tableMode==="exact"?"secondary":"ghost"} size="sm" onClick={()=>{setTableMode(tableMode==="exact"?"contains":"exact");setTableOffset(0);}}>{tx("精确匹配","Exact match")}</Button>
        <Button variant="ghost" size="icon" aria-label={tx("上一页数据表","Previous tables")} disabled={busy||tableOffset===0} onClick={()=>setTableOffset(Math.max(0,tableOffset-100))}><ChevronLeft className="h-4 w-4"/></Button>
        <span className="text-xs tabular-nums">{Math.floor(tableOffset/100)+1}</span>
        <Button variant="ghost" size="icon" aria-label={tx("下一页数据表","Next tables")} disabled={busy||!tablesMore} onClick={()=>setTableOffset(tableOffset+100)}><ChevronRight className="h-4 w-4"/></Button>
      </div>
      <ul className="min-h-0 flex-1 overflow-y-auto p-1 max-lg:max-h-48">
        {visibleTables.map((name) => (
          <li key={name}>
            <PlainButton type="button" onClick={() => chooseTable(name)} className={cn("flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-body-sm hover:bg-muted/60", table === name && "bg-primary/10 font-medium text-primary")}>
              <Table2 className="h-3.5 w-3.5 shrink-0 opacity-70" />
              <span className="min-w-0 flex-1 truncate font-mono">{name}</span>
              {stats.get(name) && <span className="shrink-0 text-micro tabular-nums text-muted-foreground">{stats.get(name)!.rows.toLocaleString()}</span>}
            </PlainButton>
          </li>
        ))}
        {!visibleTables.length && !busy && <li className="px-2 py-6 text-center text-xs text-muted-foreground">{tables.length ? tx("没有匹配的数据表", "No matching tables") : tx("这个数据库没有数据表", "No tables in this database")}</li>}
      </ul>
    </aside>
  );

  return <>
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="outline" size="sm" disabled={busy && !table} onClick={onClose}><ArrowLeft className="h-4 w-4" />{tx("数据库列表", "Databases")}</Button>
        <nav className="flex min-w-0 flex-wrap items-center gap-1.5 text-sm" aria-label={tx("位置", "Location")}>
          <PlainButton type="button" className={cn("font-mono hover:text-primary hover:underline", !table && "font-semibold")} onClick={() => chooseTable("")}>{database}</PlainButton>
          {table && <><ChevronRight className="h-3.5 w-3.5 text-muted-foreground" /><span className="truncate font-mono font-semibold">{table}</span></>}
        </nav>
        {writable && !table && <Button variant="outline" size="sm" className="ml-auto" disabled={busy} onClick={() => setTool("create")}><Plus className="h-4 w-4" />{t("dbTools.newTable")}</Button>}
        <Button variant="ghost" size="sm" className={cn(!(writable && !table) && "ml-auto")} disabled={busy} onClick={() => table ? void load() : reloadTables()}><RefreshCw className={cn("h-4 w-4", busy && "animate-spin")} />{tx("刷新", "Refresh")}</Button>
      </div>

      <div className="grid gap-4 lg:grid-cols-[15rem_minmax(0,1fr)]">
        {sidebar}
        <section className="min-w-0 space-y-3">
          {error && <div className="space-y-2"><p role="alert" className="rounded-lg border border-destructive/30 p-3 text-sm text-destructive">{error}</p><FailureReasonCard sources={[error]} /></div>}
          {!table ? (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow><TableHead>{tx("数据表", "Table")}</TableHead><TableHead className="text-right">{tx("约行数", "≈ Rows")}</TableHead><TableHead className="text-right">{tx("数据", "Data")}</TableHead><TableHead className="text-right">{tx("索引", "Index")}</TableHead><TableHead className="max-md:hidden">{tx("引擎", "Engine")}</TableHead><TableHead className="max-md:hidden">{tx("字符集", "Collation")}</TableHead></TableRow>
                </TableHeader>
                <TableBody>
                  {visibleTables.map((name) => {
                    const item = stats.get(name);
                    return (
                      <TableRow key={name} className="cursor-pointer" onClick={() => chooseTable(name)}>
                        <TableCell><span className="flex items-center gap-2 font-mono text-body-sm font-medium text-primary"><Table2 className="h-3.5 w-3.5 shrink-0" />{name}</span></TableCell>
                        <TableCell className="whitespace-nowrap text-right tabular-nums">{item ? item.rows.toLocaleString() : "—"}</TableCell>
                        <TableCell className="whitespace-nowrap text-right tabular-nums text-muted-foreground">{item ? formatBytes(item.data) : "—"}</TableCell>
                        <TableCell className="whitespace-nowrap text-right tabular-nums text-muted-foreground">{item ? formatBytes(item.index) : "—"}</TableCell>
                        <TableCell className="text-xs max-md:hidden">{item?.engine || "—"}</TableCell>
                        <TableCell className="font-mono text-xs text-muted-foreground max-md:hidden">{item?.collation || "—"}</TableCell>
                      </TableRow>
                    );
                  })}
                  {busy && !tables.length && <TableRow><TableCell colSpan={6} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
                  {!busy && !visibleTables.length && <TableRow><TableCell colSpan={6} className="text-center text-sm text-muted-foreground">{tables.length ? tx("没有匹配的数据表", "No matching tables") : tx("这个数据库没有数据表", "No tables in this database")}</TableCell></TableRow>}
                </TableBody>
              </Table>
              <p className="border-t px-3 py-2 text-micro text-muted-foreground">{tx("行数为 InnoDB 估算值；点击表名查看数据和结构。", "Row counts are InnoDB estimates; click a table to see its rows and structure.")}</p>
            </div>
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <TabBar>
                  {([["data", Rows3, tx("数据", "Data")], ["structure", Columns3, tx("结构", "Structure")]] as const).map(([value, Icon, label]) => (
                    <TabBarItem key={value} active={view === value} onClick={() => setView(value)}><Icon className="h-3.5 w-3.5" />{label}</TabBarItem>
                  ))}
                </TabBar>
                {tableStats && <span className="text-xs text-muted-foreground">{tableStats.engine} · {tx("约 {n} 行", "≈ {n} rows", { n: tableStats.rows.toLocaleString() })} · {formatBytes(tableStats.data + tableStats.index)}</span>}
                {writable && view === "structure" && <Button size="sm" variant="outline" className="ml-auto" disabled={busy || !columns.length} onClick={() => setTool("alter")}><Columns3 className="h-4 w-4" />{t("dbTools.alterMenu")}</Button>}
                {writable && view === "data" && <Button size="sm" variant="outline" className="ml-auto" disabled={busy || !columns.length} onClick={() => setTool("csv")}><Rows3 className="h-4 w-4" />{t("dbTools.csvMenu")}</Button>}
                {view === "data" && <Button size="sm" className={cn(!writable && "ml-auto")} disabled={busy || !columns.length || !writable || hasBinary} onClick={() => edit(null)}><Plus className="h-4 w-4" />{tx("新增数据", "Insert row")}</Button>}
              </div>

              {view === "structure" ? (
                <div className="overflow-x-auto">
                  <Table>
                    <TableHeader><TableRow><TableHead>#</TableHead><TableHead>{tx("字段", "Column")}</TableHead><TableHead>{tx("类型", "Type")}</TableHead><TableHead>{tx("可空", "Nullable")}</TableHead><TableHead>{tx("属性", "Attributes")}</TableHead></TableRow></TableHeader>
                    <TableBody>
                      {columns.map((c, i) => (
                        <TableRow key={c.name}>
                          <TableCell className="text-xs tabular-nums text-muted-foreground">{i + 1}</TableCell>
                          <TableCell className="font-mono text-body-sm font-medium"><span className="inline-flex items-center gap-1.5">{c.primary && <KeyRound className="h-3.5 w-3.5 text-warning" />}{c.name}</span></TableCell>
                          <TableCell className="font-mono text-xs text-primary/90">{c.type}</TableCell>
                          <TableCell className="text-xs">{c.nullable ? tx("是", "Yes") : <span className="text-muted-foreground">{tx("否", "No")}</span>}</TableCell>
                          <TableCell><div className="flex flex-wrap gap-1 text-micro">{c.primary && <span className="rounded bg-warning/15 px-1.5 py-0.5 text-warning">PRIMARY</span>}{c.autoIncrement && <span className="rounded bg-primary/10 px-1.5 py-0.5 text-primary">AUTO_INCREMENT</span>}{c.generated && <span className="rounded bg-muted px-1.5 py-0.5">GENERATED</span>}{c.hasDefault && <span className="rounded bg-muted px-1.5 py-0.5">DEFAULT</span>}</div></TableCell>
                        </TableRow>
                      ))}
                      {!columns.length && <TableRow><TableCell colSpan={5} className="text-center">{busy ? <LoadingState className="py-4" /> : <span className="text-sm text-muted-foreground">{tx("没有读取到字段", "No columns read")}</span>}</TableCell></TableRow>}
                    </TableBody>
                  </Table>
                </div>
              ) : (
                <>
                  <form className="flex flex-wrap items-center gap-2 rounded-xl border bg-muted/20 p-2" onSubmit={e => { e.preventDefault(); setOffset(0); setFilters(filterColumn ? { [filterColumn]: filterNull ? null : filterValue } : {}); }}>
                    <DatabaseSelect label={tx("筛选字段", "Filter field")} value={filterColumn} disabled={busy} onChange={setFilterColumn} options={[{value: "", label: tx("全部记录", "All rows")}, ...columns.map(c => ({value: c.name, label: c.name}))]} />
                    <span className="text-sm text-muted-foreground">=</span>
                    <Input aria-label={tx("精确值", "Exact value")} className={`${field} min-w-0 flex-1`} value={filterValue} disabled={busy || !filterColumn || filterNull} onChange={e => setFilterValue(e.target.value)} placeholder={tx("精确匹配，保留大小写与空格", "Exact match, including case and spaces")} />
                    <label className="flex items-center gap-1 text-xs"><Checkbox checked={filterNull} disabled={busy || !filterColumn} onChange={e => setFilterNull(e.target.checked)} />NULL</label>
                    <Button size="sm" variant="outline" disabled={busy || !table}><Search className="h-4 w-4" />{tx("查询", "Query")}</Button>
                    {activeFilter && <Button type="button" size="sm" variant="ghost" onClick={() => { setFilters({}); setFilterColumn(""); setFilterValue(""); setFilterNull(false); setOffset(0); }}><X className="h-4 w-4" />{tx("清除筛选", "Clear")}</Button>}
                  </form>
                  {!editable && columns.length > 0 && <p className="rounded-lg bg-muted/50 p-2 text-xs text-muted-foreground">{!writable ? tx("只有管理员可以修改表数据。", "Only administrators may change table data.") : hasBinary ? tx("此表含二进制字段，暂只支持查询；二进制内容显示为十六进制。", "This table contains binary fields and is read-only in this view. Binary values appear as hex.") : tx("此表没有主键，可查询和新增，编辑、删除已禁用。", "This table has no primary key. You may read and insert rows; editing and deletion are disabled.")}</p>}
                  <div className="relative max-h-[60vh] overflow-auto rounded-xl border">
                    {busy && <div className="absolute inset-x-0 top-0 z-20 h-0.5 animate-pulse bg-primary" />}
                    <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense className="border-separate border-spacing-0 [&_td]:border-b [&_th]:border-b">
                      <TableHeader className="sticky top-0 z-10">
                        <TableRow>
                          <TableHead className="sticky left-0 z-10 bg-muted text-micro">{tx("操作", "Actions")}</TableHead>
                          <TableHead className="bg-muted text-right text-micro">#</TableHead>
                          {columns.map((c, i) => (
                            <TableHead key={c.name} className={cn("bg-muted text-left align-bottom", kinds[i] === "number" && "text-right")}>
                              <span className="inline-flex items-center gap-1 whitespace-nowrap font-mono text-xs font-semibold">{c.primary && <KeyRound className="h-3 w-3 text-warning" />}{c.name}</span>
                              <span className="block whitespace-nowrap text-micro font-normal text-muted-foreground">{c.type}</span>
                            </TableHead>
                          ))}
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {(data.records || []).map((row, index) => (
                          <TableRow key={JSON.stringify(primary(row)) + index} className="group">
                            <TableCell className="sticky left-0 bg-card group-hover:bg-muted">
                              <div className="flex gap-0.5">
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("详情", "Details")} title={tx("详情", "Details")} disabled={busy} onClick={() => void showDetail(row)}><Eye className="h-3.5 w-3.5" /></Button>
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("编辑", "Edit")} title={tx("编辑", "Edit")} disabled={busy || !editable} onClick={() => edit(row)}><Pencil className="h-3.5 w-3.5" /></Button>
                                <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={tx("删除", "Delete")} title={tx("删除", "Delete")} disabled={busy || !editable} onClick={() => void mutate("delete", row)}><Trash2 className="h-3.5 w-3.5" /></Button>
                              </div>
                            </TableCell>
                            <TableCell className="text-right text-micro tabular-nums text-muted-foreground">{offset + index + 1}</TableCell>
                            {row.map((value, i) => <TableCell key={i}><Cell value={value} kind={kinds[i]} tx={tx} /></TableCell>)}
                          </TableRow>
                        ))}
                        {columns.length > 0 && !busy && !data.records?.length && <TableRow><TableCell colSpan={columns.length + 2} className="text-center text-sm text-muted-foreground">{activeFilter ? tx("没有符合条件的数据", "No matching rows") : tx("这张表还没有数据", "This table has no rows yet")}</TableCell></TableRow>}
                        {!columns.length && busy && <TableRow><TableCell colSpan={2} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
                      </TableBody>
                    </Table>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                    <span>{tx("第 {p} 页 · 本页 {n} 条", "Page {p} · {n} rows", { p: offset / limit + 1, n: data.records?.length || 0 })}</span>
                    <div className="flex items-center gap-2">
                      <DatabaseSelect label={tx("每页数量", "Page size")} value={String(limit)} disabled={busy} onChange={value => { setLimit(Number(value)); setOffset(0); }} options={[10, 25, 50, 100].map(n => ({value: String(n), label: `${n} ${tx("条 / 页", "rows / page")}`}))} />
                      <Button size="sm" variant="outline" disabled={busy || !offset} onClick={() => setOffset(Math.max(0, offset - limit))}><ChevronLeft className="h-4 w-4" />{tx("上一页", "Previous")}</Button>
                      <Button size="sm" variant="outline" disabled={busy || !data.hasMore} onClick={() => setOffset(offset + limit)}>{tx("下一页", "Next")}<ChevronRight className="h-4 w-4" /></Button>
                    </div>
                  </div>
                </>
              )}
            </>
          )}
        </section>
      </div>
    </div>
    <Dialog open={Boolean(detail)} onOpenChange={open => { if (!open) setDetail(null); }}>
      <DialogContent className="max-w-3xl">
        <DialogHeader><DialogTitle>{tx("记录详情", "Row details")} · {table}</DialogTitle><DialogDescription>{tx("完整字段值；NULL 与空字符串分别显示，JSON 已格式化。", "Full values; NULL and empty strings are distinct, JSON is formatted.")}</DialogDescription></DialogHeader>
        <dl className="max-h-[65vh] divide-y overflow-auto rounded-lg border">
          {columns.map((c, i) => (
            <div key={c.name} className="grid gap-1 px-3 py-2.5 sm:grid-cols-[11rem_minmax(0,1fr)] sm:gap-3">
              <dt className="min-w-0"><span className="flex items-center gap-1 truncate font-mono text-xs font-semibold">{c.primary && <KeyRound className="h-3 w-3 shrink-0 text-warning" />}{c.name}</span><span className="block font-mono text-micro text-muted-foreground">{c.type}</span></dt>
              <dd className="min-w-0 whitespace-pre-wrap break-all font-mono text-body-sm">{detail?.[i] === null ? <span className="italic text-muted-foreground">NULL</span> : detail?.[i] === "" ? <span className="text-muted-foreground">{tx("（空字符串）", "(empty string)")}</span> : kinds[i] === "json" ? prettyJSON(String(detail?.[i])) : detail?.[i]}</dd>
            </div>
          ))}
        </dl>
      </DialogContent>
    </Dialog>
    <Dialog open={Boolean(editor)} onOpenChange={open => { if (!open && !busy) setEditor(null); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader><DialogTitle>{editor?.row ? tx("编辑数据", "Edit row") : tx("新增数据", "Insert row")} · {table}</DialogTitle><DialogDescription>{tx("「默认值」表示不提交这个字段；NULL 表示空值。主键与生成字段不能编辑。", "\"Default\" omits the field; NULL is distinct from an empty string. Primary keys and generated columns cannot be edited.")}</DialogDescription></DialogHeader>
        <div className="max-h-[60vh] space-y-3 overflow-auto pr-1">
          {editor && columns.map((c, i) => {
            const draft = editor.draft[c.name];
            const kind = kinds[i];
            const locked = c.generated || Boolean(editor.row && c.primary) || kind === "binary";
            const setDraft = (next: Partial<Draft[string]>) => setEditor({ ...editor, draft: { ...editor.draft, [c.name]: { ...draft, ...next } } });
            const disabled = busy || locked || draft.mode !== "value";
            return (
              <div key={c.name} className="grid gap-1.5 sm:grid-cols-[10rem_minmax(0,1fr)] sm:items-start sm:gap-3">
                <label className="pt-2 text-sm" htmlFor={`db-field-${c.name}`}><span className="flex items-center gap-1 font-mono text-body-sm font-medium">{c.primary && <KeyRound className="h-3 w-3 text-warning" />}{c.name}</span><span className="block font-mono text-micro text-muted-foreground">{c.type}</span></label>
                <div className="flex min-w-0 gap-2">
                  <DatabaseSelect label={`${c.name} ${tx("取值方式", "value mode")}`} value={draft.mode} disabled={busy || locked} onChange={mode => setDraft({ mode: mode as "value" | "null" | "default" })} options={[{value: "value", label: tx("值", "Value")}, ...(c.nullable ? [{value: "null", label: "NULL"}] : []), ...(!editor.row ? [{value: "default", label: tx("默认值", "Default")}] : [])]} />
                  {kind === "bool" ? (
                    <Select id={`db-field-${c.name}`} aria-label={c.name} className={`${field} min-w-0 flex-1`} value={draft.value} disabled={disabled} onChange={e => setDraft({ value: e.target.value })}><option value="">—</option><option value="1">true (1)</option><option value="0">false (0)</option></Select>
                  ) : kind === "number" || kind === "date" ? (
                    <Input id={`db-field-${c.name}`} aria-label={c.name} inputMode={kind === "number" ? "decimal" : undefined} className={`${field} min-w-0 flex-1 font-mono`} value={draft.value} disabled={disabled} placeholder={kind === "date" ? (/^date\b/i.test(c.type) ? "2026-01-31" : /^time\b/i.test(c.type) ? "13:45:00" : "2026-01-31 13:45:00") : ""} onChange={e => setDraft({ value: e.target.value })} />
                  ) : (
                    <Textarea id={`db-field-${c.name}`} aria-label={c.name} rows={kind === "json" ? 5 : 2} className="min-w-0 flex-1 rounded-lg border bg-background px-3 py-2 font-mono text-sm" value={draft.value} disabled={disabled} onChange={e => setDraft({ value: e.target.value })} />
                  )}
                </div>
              </div>
            );
          })}
        </div>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="flex justify-end gap-2"><Button variant="outline" disabled={busy} onClick={() => setEditor(null)}>{tx("取消", "Cancel")}</Button><Button disabled={busy} onClick={save}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button></div>
      </DialogContent>
    </Dialog>
    {confirmation}
    {tool === "create" && <CreateTableDialog target={target} onClose={() => setTool("")} onDone={(name) => { setTool(""); reloadTables(); chooseTable(name); }} />}
    {tool === "alter" && <AlterTableDialog target={target} table={table} columns={columns} onClose={() => setTool("")} onDone={(name) => { setTool(""); if (name !== table) { reloadTables(); chooseTable(name); } else void load(); }} />}
    {tool === "csv" && <CsvImportDialog target={target} table={table} columns={columns} onClose={() => setTool("")} onDone={() => void load()} />}
  </>;
}
