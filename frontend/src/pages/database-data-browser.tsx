import { useEffect, useRef, useState } from "react";
import { Loader2, Plus, RefreshCw, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DatabaseSelect } from "@/pages/database-select";
import { useAccountProfile } from "@/pages/account-settings";

type Column = { name: string; type: string; primary: boolean; nullable: boolean; generated: boolean; autoIncrement: boolean; hasDefault: boolean };
type Data = { columns?: Column[]; tables?: string[]; records?: (string | null)[][]; hasMore?: boolean; insertId?: string };
type Draft = Record<string, { mode: "value" | "null" | "default"; value: string }>;
const field = "h-9 rounded-lg border bg-background px-3 text-sm";
function dataError(error: unknown, tx: ReturnType<typeof useI18n>["tx"]) {
  const message = error instanceof Error ? error.message : String(error);
  if (/row changed|refresh before/i.test(message)) return tx("这条数据已经变化或不存在，请刷新后重新查看。", "The row changed or no longer exists. Refresh before editing again.");
  if (/value rejected/i.test(message)) return tx("数据库拒绝了字段值，请检查类型、必填字段和唯一键。", "The database rejected a value. Check types, required fields and unique keys.");
  if (/upgraded MySQL Agent/i.test(message)) return tx("此主机的 Agent 需要升级后才能管理数据行。", "Upgrade this host's Agent to manage table rows.");
  if (/too large/i.test(message)) return tx("结果过大，请减少每页数量或使用精确筛选。", "The result is too large. Reduce the page size or use an exact filter.");
  return message;
}

/** All cells remain strings/NULL: no JS-number conversion of BIGINT/DECIMAL. */
export function DatabaseDataBrowser({ hostId, database, credentialId, port, engine, onClose }: { hostId: string; database: string; credentialId: string; port: number; engine: string; onClose: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const account = useAccountProfile();
  const writable = account.profile?.role === "admin";
  const [confirm, confirmation] = useConfirm();
  const [tables, setTables] = useState<string[]>([]);
  const [tableSearch, setTableSearch] = useState("");
  const [tableMatch, setTableMatch] = useState("contains");
  const visibleTables = tables.filter(name => tableMatch === "exact" ? name === tableSearch || !tableSearch : name.toLocaleLowerCase().includes(tableSearch.toLocaleLowerCase()));
  const [table, setTable] = useState("");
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
  const alive = useRef(true);
  const request = useRef<AbortController>();
  useEffect(() => { alive.current = true; return () => { alive.current = false; request.current?.abort(); generation.current++; }; }, []);
  const columns = data.columns || [];
  const hasBinary = columns.some(c => /blob|binary|^bit\b|geometry/i.test(c.type));
  const editable = writable && columns.some(c => c.primary) && !hasBinary;
  const base = { hostId, engine, port, credentialId, database };
  async function call(action: string, payload: object, signal?: AbortSignal) {
    const response = await v8Api.call<{ success: boolean; response: Data }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/data/${action}`, { ...base, ...payload }, { signal });
    if (!response.success) throw new Error(tx("数据库请求失败", "Database request failed"));
    return response.response;
  }
  useEffect(() => {
    const controller = new AbortController();
    setBusy(true);
    call("tables", {}, controller.signal).then(result => { if (!controller.signal.aborted) { setTables(result.tables || []); } }).catch(e => { if (!controller.signal.aborted) setError(dataError(e, tx)); }).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [hostId, database, engine, port, credentialId]);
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
    const label = action === "delete" ? tx("删除这条数据", "Delete this row") : action === "update" ? tx("保存这条数据", "Save this row") : tx("新增一条数据", "Insert a row");
    if (!await confirm(action === "insert" ? tx("确认向 {d}.{t} 新增一条数据？", "Insert a row into {d}.{t}?", { d: database, t: table }) : tx("确认{action}？仅操作当前选中记录，主键：{key}", "Confirm {action}? Only the selected row is affected. Key: {key}", { action: label, key: JSON.stringify(primary(row!)) }), { title: label, confirmLabel: tx("确认", "Confirm"), destructive: action === "delete" })) return;
    setBusy(true); setError("");
    try {
      const result = await call(action, { table, values, key: row ? primary(row) : {}, original: row ? snapshot(row) : {}, confirm: true });
      if (!alive.current) return;
      setEditor(null); setDetail(null); toast(tx("操作完成", "Done"), label);
      const keys = columns.filter(c => c.primary);
      const inserted = Object.fromEntries(keys.map(c => [c.name, c.autoIncrement && result.insertId && result.insertId !== "0" ? result.insertId : values[c.name] ?? null]));
      if (action === "insert" && keys.length > 0 && keys.length <= 10 && Object.values(inserted).every(value => value !== null)) {
        setFilters(inserted); setOffset(0); setFilterColumn(keys.length === 1 ? keys[0].name : ""); setFilterValue(keys.length === 1 ? String(inserted[keys[0].name]) : ""); setFilterNull(false);
      } else { await load(); }
    }
    catch (e) { if (alive.current) { setError(dataError(e, tx)); toast(tx("操作失败", "Failed"), dataError(e, tx)); } }
    finally { if (alive.current) setBusy(false); }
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
  function chooseTable(name: string) { request.current?.abort(); generation.current++; setTable(name); setOffset(0); setFilters({}); setFilterColumn(""); setData({}); setDetail(null); setEditor(null); setError(""); setBusy(false); }
  return <>
    <div className="space-y-4">
      <div className="flex flex-wrap items-end justify-between gap-3"><div><div className="mb-2 flex flex-wrap items-center gap-2 text-sm text-muted-foreground"><button type="button" className="hover:text-primary hover:underline" disabled={busy} onClick={onClose}>{tx("数据库", "Databases")}</button><span>/</span><button type="button" className="hover:text-primary hover:underline" disabled={busy} onClick={() => chooseTable("")}>{database}</button>{table && <><span>/</span><span>{table}</span></>}</div><h2 className="text-xl font-semibold tracking-tight">{table || database}</h2></div><Button variant="outline" size="sm" disabled={busy} onClick={() => table ? chooseTable("") : onClose()}>{table ? tx("返回数据表", "Back to tables") : tx("返回数据库", "Back to databases")}</Button></div>
      <Card><CardHeader><CardTitle>{table ? tx("表数据", "Table data") : tx("数据表列表", "Tables")}</CardTitle><CardDescription>{table ? tx("按字段精确筛选；点击记录详情查看完整数据。编辑、删除按主键定位，原数据变化时需刷新。", "Use an exact field filter or open a row's full details. Changes require its primary key and an unchanged original row.") : tx("{d} 共 {n} 张表，点击表名进入查看和编辑。", "{n} tables in {d}. Click a table name to browse and edit its data.", { d: database, n: tables.length })}</CardDescription></CardHeader><CardContent>
      {!table ? <div className="space-y-3">{busy && <Loader2 className="h-4 w-4 animate-spin" />}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}<div className="flex flex-wrap items-center gap-2"><Search className="h-4 w-4 text-muted-foreground" /><input aria-label={tx("搜索数据表", "Search tables")} className={`${field} min-w-0 flex-1`} value={tableSearch} onChange={e => setTableSearch(e.target.value)} placeholder={tx("输入表名搜索", "Search by table name")} /><DatabaseSelect label={tx("表名匹配方式", "Table name match")} value={tableMatch} onChange={setTableMatch} options={[{value: "contains", label: tx("模糊查询", "Contains")}, {value: "exact", label: tx("精确查询", "Exact")}]} /><span className="text-xs text-muted-foreground">{visibleTables.length} / {tables.length}</span></div><Table><TableHeader><TableRow><TableHead>{tx("数据表", "Table")}</TableHead></TableRow></TableHeader><TableBody>{visibleTables.map(name => <TableRow key={name}><TableCell><button type="button" className="cursor-pointer font-mono text-[13px] font-medium text-primary hover:underline" disabled={busy} onClick={() => chooseTable(name)}>{name}</button></TableCell></TableRow>)}{!visibleTables.length && !busy && <TableRow><TableCell className="py-6 text-center text-muted-foreground">{tables.length ? tx("没有匹配的数据表", "No matching tables") : tx("这个数据库没有数据表", "No tables in this database")}</TableCell></TableRow>}</TableBody></Table></div> : <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <DatabaseSelect label={tx("数据表", "Table")} value={table} disabled={busy} onChange={chooseTable} options={tables.map(name => ({value: name, label: name}))} />
            <DatabaseSelect label={tx("每页数量", "Page size")} value={String(limit)} disabled={busy} onChange={value => { setLimit(Number(value)); setOffset(0); }} options={[10, 25, 50, 100].map(n => ({value: String(n), label: `${n} ${tx("条 / 页", "rows / page")}`}))} />
            <Button size="sm" variant="outline" disabled={busy || !table} onClick={() => void load()}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
            <Button size="sm" className="ml-auto" disabled={busy || !columns.length || !writable || hasBinary} onClick={() => edit(null)}><Plus className="h-4 w-4" />{tx("新增数据", "Insert row")}</Button>
          </div>
          <form className="flex flex-wrap items-center gap-2" onSubmit={e => { e.preventDefault(); setOffset(0); setFilters(filterColumn ? { [filterColumn]: filterNull ? null : filterValue } : {}); }}>
            <DatabaseSelect label={tx("筛选字段", "Filter field")} value={filterColumn} disabled={busy} onChange={setFilterColumn} options={[{value: "", label: tx("全部记录", "All rows")}, ...columns.map(c => ({value: c.name, label: c.name}))]} />
            <span className="text-sm text-muted-foreground">=</span><input aria-label={tx("精确值", "Exact value")} className={`${field} min-w-0 flex-1`} value={filterValue} disabled={busy || !filterColumn || filterNull} onChange={e => setFilterValue(e.target.value)} placeholder={tx("精确匹配，保留大小写与空格", "Exact match, including case and spaces")} />
            <label className="flex items-center gap-1 text-xs"><input type="checkbox" checked={filterNull} disabled={busy || !filterColumn} onChange={e => setFilterNull(e.target.checked)} />NULL</label>
            <Button size="sm" variant="outline" disabled={busy || !table}><Search className="h-4 w-4" />{tx("查询", "Query")}</Button>
          </form>
          {!editable && columns.length > 0 && <p className="rounded-lg bg-muted/50 p-2 text-xs text-muted-foreground">{!writable ? tx("只有管理员可以修改表数据。", "Only administrators may change table data.") : hasBinary ? tx("此表含二进制字段，暂只支持查询；二进制内容显示为十六进制。", "This table contains binary fields and is read-only in this view. Binary values appear as hex.") : tx("此表没有主键，可查询和新增，编辑、删除已禁用。", "This table has no primary key. You may read and insert rows; editing and deletion are disabled.")}</p>}
          {error && <p role="alert" className="rounded-lg border border-destructive/30 p-3 text-sm text-destructive">{error}</p>}
          {busy && <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{tx("处理中…", "Working…")}</div>}
          {!tables.length && !busy && !error && <p className="py-4 text-sm text-muted-foreground">{tx("这个数据库没有数据表", "No tables in this database")}</p>}
          <div className="max-h-[50vh] overflow-auto rounded-xl border">
            <Table><TableHeader><TableRow>{columns.map(c => <TableHead key={c.name}><span className="whitespace-nowrap">{c.name}{c.primary ? " · PK" : ""}</span><span className="block text-[11px] font-normal text-muted-foreground">{c.type}</span></TableHead>)}<TableHead>{tx("操作", "Actions")}</TableHead></TableRow></TableHeader>
              <TableBody>{(data.records || []).map((row, index) => <TableRow key={JSON.stringify(primary(row)) + index}>{row.map((value, i) => <TableCell key={i}><span className="block max-w-64 truncate font-mono text-xs" title={value === null ? "NULL" : value}>{value === null ? <span className="italic text-muted-foreground">NULL</span> : value === "" ? tx("（空字符串）", "(empty string)") : value}</span></TableCell>)}<TableCell><div className="flex gap-1"><Button size="sm" variant="ghost" disabled={busy} onClick={() => void showDetail(row)}>{tx("详情", "Details")}</Button><Button size="sm" variant="ghost" disabled={busy || !editable} onClick={() => edit(row)}>{tx("编辑", "Edit")}</Button><Button size="sm" variant="ghost" className="text-destructive" disabled={busy || !editable} onClick={() => void mutate("delete", row)}>{tx("删除", "Delete")}</Button></div></TableCell></TableRow>)}{columns.length > 0 && !busy && !data.records?.length && <TableRow><TableCell colSpan={columns.length + 1} className="py-6 text-center text-muted-foreground">{tx("没有符合条件的数据", "No matching rows")}</TableCell></TableRow>}</TableBody>
            </Table>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground"><span>{tx("第 {p} 页 · 本页 {n} 条", "Page {p} · {n} rows", { p: offset / limit + 1, n: data.records?.length || 0 })}</span><div className="flex gap-2"><Button size="sm" variant="outline" disabled={busy || !offset} onClick={() => setOffset(Math.max(0, offset - limit))}>{tx("上一页", "Previous")}</Button><Button size="sm" variant="outline" disabled={busy || !data.hasMore} onClick={() => setOffset(offset + limit)}>{tx("下一页", "Next")}</Button></div></div>
        </div>}
      </CardContent></Card>
    </div>
    <Dialog open={Boolean(detail)} onOpenChange={open => { if (!open) setDetail(null); }}><DialogContent className="max-w-3xl"><DialogHeader><DialogTitle>{tx("记录详情", "Row details")} · {table}</DialogTitle><DialogDescription>{tx("以下值来自当前查询返回的这条记录，NULL 与空字符串分别展示。", "Full values for this queried row. NULL and empty strings are distinct.")}</DialogDescription></DialogHeader><dl className="max-h-[65vh] space-y-3 overflow-auto">{columns.map((c, i) => <div key={c.name} className="rounded-lg border p-3"><dt className="mb-1 text-xs text-muted-foreground">{c.name} · {c.type}</dt><dd className="whitespace-pre-wrap break-all font-mono text-sm">{detail?.[i] === null ? "NULL" : detail?.[i] === "" ? tx("（空字符串）", "(empty string)") : detail?.[i]}</dd></div>)}</dl></DialogContent></Dialog>
    <Dialog open={Boolean(editor)} onOpenChange={open => { if (!open && !busy) setEditor(null); }}><DialogContent className="max-w-2xl"><DialogHeader><DialogTitle>{editor?.row ? tx("编辑数据", "Edit row") : tx("新增数据", "Insert row")} · {table}</DialogTitle><DialogDescription>{tx("默认值表示不提交这个字段；NULL 表示空值；字段值保留原始文本。主键与生成字段不能编辑。", "Default omits the field. NULL is distinct from an empty string. Primary keys and generated columns cannot be edited.")}</DialogDescription></DialogHeader><div className="max-h-[55vh] space-y-3 overflow-auto">{editor && columns.map(c => { const draft = editor.draft[c.name]; const locked = c.generated || Boolean(editor.row && c.primary) || /blob|binary|^bit\b|geometry/i.test(c.type); return <div key={c.name} className="space-y-1.5"><label className="text-sm" htmlFor={`db-field-${c.name}`}>{c.name} <span className="text-xs text-muted-foreground">{c.type}{c.primary ? " · PK" : ""}</span></label><div className="flex gap-2"><DatabaseSelect label={`${c.name} ${tx("取值方式", "value mode")}`} value={draft.mode} disabled={busy || locked} onChange={mode => setEditor({ ...editor, draft: { ...editor.draft, [c.name]: { ...draft, mode: mode as "value" | "null" | "default" } } })} options={[{value: "value", label: tx("字段值", "Value")}, ...(c.nullable ? [{value: "null", label: "NULL"}] : []), ...(!editor.row ? [{value: "default", label: tx("默认值", "Default")}] : [])]} /><textarea id={`db-field-${c.name}`} aria-label={c.name} rows={2} className="min-w-0 flex-1 rounded-lg border bg-background px-3 py-2 font-mono text-sm" value={draft.value} disabled={busy || locked || draft.mode !== "value"} onChange={e => setEditor({ ...editor, draft: { ...editor.draft, [c.name]: { ...draft, value: e.target.value } } })} /></div></div>; })}</div>{error && <p role="alert" className="text-sm text-destructive">{error}</p>}<div className="flex justify-end gap-2"><Button variant="outline" disabled={busy} onClick={() => setEditor(null)}>{tx("取消", "Cancel")}</Button><Button disabled={busy} onClick={save}>{tx("保存", "Save")}</Button></div></DialogContent></Dialog>
    {confirmation}
  </>;
}
