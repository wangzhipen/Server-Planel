// Database tools: importing an .sql/.sql.gz file (uploaded to the host and
// run there, see internal/web/database_import.go), importing a CSV file into
// a table in batches, and creating or changing MySQL tables. Statements run
// one at a time through the SQL endpoint, which takes one statement per call.
import { useEffect, useMemo, useRef, useState } from "react";
import { Loader2, Plus, Trash2, Upload } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { FileChannel } from "@/lib/file-channel";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/db-tools";

export type DatabaseTarget = { hostId: string; engine: string; port: number; credentialId: string; database: string };
type ColumnInfo = { name: string; type: string; nullable?: boolean };

const field = "h-9 rounded-lg border bg-background px-3 text-sm";
const safeName = /^[A-Za-z0-9_$]{1,64}$/;
export const ident = (name: string) => "`" + name.replace(/`/g, "``") + "`";
export const literal = (value: string) => "'" + value.replace(/\\/g, "\\\\").replace(/'/g, "''") + "'";

async function runStatement(target: DatabaseTarget, sql: string) {
  await v8Api.call("POST", `/api/v8/hosts/${encodeURIComponent(target.hostId)}/database/sql`, {
    engine: target.engine, port: target.port, credentialId: target.credentialId, database: target.database, sql, readOnly: false, confirm: true,
  });
}

// ---------- SQL file import ----------

type ImportState = { stage: "choose" | "upload" | "import" | "done" | "failed"; percent: number; detail: string };

export function DatabaseImportDialog({ target, onClose }: { target: DatabaseTarget; onClose: () => void }) {
  const { t } = useI18n();
  const [file, setFile] = useState<File | null>(null);
  const [agreed, setAgreed] = useState(false);
  const [state, setState] = useState<ImportState>({ stage: "choose", percent: 0, detail: "" });
  const [problem, setProblem] = useState("");
  const [id, setId] = useState("");
  const cancelled = useRef(false);
  const endpoint = `/api/v8/hosts/${encodeURIComponent(target.hostId)}/database/import`;
  useEffect(() => () => { cancelled.current = true; }, []);

  useEffect(() => {
    if (state.stage !== "import" || !id) return;
    const timer = window.setTimeout(() => {
      v8Api.call<{ state: string; detail?: string }>("POST", endpoint, { action: "status", id })
        .then((result) => setState((current) => ({ ...current, stage: result.state === "done" ? "done" : result.state === "failed" ? "failed" : "import", detail: result.detail || current.detail })))
        .catch((error) => setProblem(errorMessage(error, t)));
    }, 3000);
    return () => window.clearTimeout(timer);
  }, [state, id, endpoint, t]);

  function choose(next: File | null) {
    setProblem("");
    if (next && !/\.sql(\.gz)?$/i.test(next.name)) { setProblem(t("dbTools.wrongFile")); setFile(null); return; }
    setFile(next);
  }

  async function start() {
    if (!file) return;
    setProblem("");
    const compressed = /\.gz$/i.test(file.name);
    const channel = new FileChannel(target.hostId);
    try {
      const prepared = await v8Api.call<{ id: string; file: string }>("POST", endpoint, { action: "prepare", compressed });
      setState({ stage: "upload", percent: 0, detail: "" });
      const name = prepared.file.split("/").pop() || "";
      const sent = await channel.upload(new File([file], name), "/var/tmp", (done) => setState((current) => ({ ...current, percent: Math.round(done * 100) })), () => cancelled.current);
      if (!sent) return;
      await v8Api.call("POST", endpoint, { action: "start", id: prepared.id, compressed, engine: target.engine, port: target.port, credentialId: target.credentialId, database: target.database, confirm: true });
      setId(prepared.id);
      setState({ stage: "import", percent: 100, detail: "" });
    } catch (error) {
      setState({ stage: "choose", percent: 0, detail: "" });
      setProblem(errorMessage(error, t));
    } finally {
      channel.close();
    }
  }

  const working = state.stage === "upload";
  return <Dialog open onOpenChange={(open) => { if (!open && !working) onClose(); }}>
    <DialogContent className="max-w-lg">
      <DialogHeader><DialogTitle>{t("dbTools.importTitle", { database: target.database })}</DialogTitle><DialogDescription>{t("dbTools.importDescription")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {state.stage === "choose" ? <>
          <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-dashed p-3 hover:bg-muted/40">
            <Upload className="h-4 w-4 text-muted-foreground" />
            <span className="flex-1 truncate">{file ? t("dbTools.fileHint", { name: file.name, size: formatBytes(file.size) }) : t("dbTools.chooseFile")}</span>
            <Input type="file" className="sr-only" accept=".sql,.gz" onChange={(event) => choose(event.target.files?.[0] || null)} />
          </label>
          <p className="rounded-lg bg-muted/50 p-2 text-xs text-muted-foreground">{t("dbTools.importSafety", { database: target.database })}</p>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />{t("dbTools.importConfirm", { database: target.database })}</label>
        </> : <>
          {state.stage === "upload" && <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("dbTools.uploading", { percent: state.percent })}</p>}
          {state.stage === "import" && <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("dbTools.importing")}</p>}
          {state.stage === "done" && <p className="rounded-lg bg-success/10 p-2">{t("dbTools.importDone")}</p>}
          {state.stage === "failed" && <p className="rounded-lg bg-destructive/10 p-2 text-destructive">{t("dbTools.importFailed")}</p>}
          {state.detail && <div className="space-y-1"><p className="text-xs text-muted-foreground">{t("dbTools.output")}</p><pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{state.detail}</pre></div>}
        </>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={working} onClick={onClose}>{t("dbTools.close")}</Button>
        {state.stage === "choose" && <Button disabled={!file || !agreed} onClick={() => void start()}>{t("dbTools.start")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// ---------- CSV import ----------

/** Reads CSV text: quoted fields, doubled quotes, CRLF; the separator is
 *  whichever of comma, semicolon and tab the first line uses most. */
export function parseCsv(text: string): string[][] {
  text = text.replace(/^﻿/, "");
  const firstLine = text.slice(0, Math.max(text.indexOf("\n"), 0) || text.length);
  const separator = [",", ";", "\t"].map((item) => [item, firstLine.split(item).length] as const).sort((a, b) => b[1] - a[1])[0][0];
  const rows: string[][] = [];
  let row: string[] = [];
  let cell = "";
  let quoted = false;
  for (let index = 0; index < text.length; index++) {
    const char = text[index];
    if (quoted) {
      if (char === '"' && text[index + 1] === '"') { cell += '"'; index++; }
      else if (char === '"') quoted = false;
      else cell += char;
    } else if (char === '"' && cell === "") quoted = true;
    else if (char === separator) { row.push(cell); cell = ""; }
    else if (char === "\n" || char === "\r") {
      if (char === "\r" && text[index + 1] === "\n") index++;
      row.push(cell); cell = "";
      if (row.length > 1 || row[0] !== "") rows.push(row);
      row = [];
    } else cell += char;
  }
  if (cell !== "" || row.length) { row.push(cell); rows.push(row); }
  return rows;
}

/** INSERT statements of at most about 60 KB each; each comes with the index
 *  of its first and last row. */
export function csvStatements(table: string, columns: string[], rows: (string | null)[][], mode: "insert" | "ignore" | "replace") {
  const head = (mode === "replace" ? "REPLACE" : mode === "ignore" ? "INSERT IGNORE" : "INSERT") + " INTO " + ident(table) + " (" + columns.map(ident).join(", ") + ") VALUES ";
  const out: { sql: string; from: number; to: number }[] = [];
  let parts: string[] = [];
  let size = head.length;
  let from = 0;
  rows.forEach((row, index) => {
    const value = "(" + row.map((cell) => (cell === null ? "NULL" : literal(cell))).join(", ") + ")";
    if (parts.length && (size + value.length + 2 > 60_000 || parts.length >= 1000)) {
      out.push({ sql: head + parts.join(", "), from, to: index - 1 });
      parts = []; size = head.length; from = index;
    }
    parts.push(value); size += value.length + 2;
  });
  if (parts.length) out.push({ sql: head + parts.join(", "), from, to: rows.length - 1 });
  return out;
}

export function CsvImportDialog({ target, table, columns, onClose, onDone }: { target: DatabaseTarget; table: string; columns: ColumnInfo[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const [rows, setRows] = useState<string[][] | null>(null);
  const [name, setName] = useState("");
  const [header, setHeader] = useState(true);
  const [emptyNull, setEmptyNull] = useState(false);
  const [mode, setMode] = useState<"insert" | "ignore" | "replace">("insert");
  const [mapping, setMapping] = useState<string[]>([]);
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  const [result, setResult] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const width = rows?.[0]?.length || 0;

  useEffect(() => {
    if (!rows?.length) return;
    const first = rows[0];
    setMapping(first.map((cell, index) => {
      const byName = header ? columns.find((column) => column.name.toLowerCase() === cell.trim().toLowerCase()) : undefined;
      return byName?.name || (!header && columns[index] ? columns[index].name : "");
    }));
  }, [rows, header, columns]);

  async function choose(file: File | undefined) {
    setProblem(""); setResult(""); setProgress(null); setRows(null);
    if (!file) return;
    if (file.size > 50 * 1024 * 1024) { setProblem(t("dbTools.csvTooBig")); return; }
    setName(file.name);
    const parsed = parseCsv(await file.text());
    const bad = parsed.findIndex((row) => row.length !== parsed[0].length);
    if (bad >= 0) { setProblem(t("dbTools.csvBadRow", { row: bad + 1, got: parsed[bad].length, want: parsed[0].length })); return; }
    setRows(parsed);
  }

  const body = useMemo(() => (rows ? (header ? rows.slice(1) : rows) : []), [rows, header]);
  async function start() {
    const used = mapping.map((column, index) => [column, index] as const).filter(([column]) => column);
    if (!used.length) { setProblem(t("dbTools.csvNoColumns")); return; }
    setBusy(true); setProblem(""); setResult("");
    const values = body.map((row) => used.map(([, index]) => (emptyNull && row[index] === "" ? null : row[index])));
    const statements = csvStatements(table, used.map(([column]) => column), values, mode);
    const offset = header ? 2 : 1;
    let done = 0;
    setProgress({ done, total: values.length });
    try {
      for (const statement of statements) {
        try {
          await runStatement(target, statement.sql);
        } catch (error) {
          setProblem(t("dbTools.csvFailed", { from: statement.from + offset, to: statement.to + offset, done, error: errorMessage(error, t) }));
          return;
        }
        done = statement.to + 1;
        setProgress({ done, total: values.length });
      }
      setResult(t("dbTools.csvDone", { total: values.length }));
      onDone();
    } finally {
      setBusy(false);
    }
  }

  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-2xl">
      <DialogHeader><DialogTitle>{t("dbTools.csvTitle", { table })}</DialogTitle><DialogDescription>{t("dbTools.csvDescription")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-dashed p-3 hover:bg-muted/40">
          <Upload className="h-4 w-4 text-muted-foreground" /><span className="flex-1 truncate">{name || t("dbTools.chooseFile")}</span>
          <Input type="file" className="sr-only" accept=".csv,.tsv,.txt" disabled={busy} onChange={(event) => void choose(event.target.files?.[0])} />
        </label>
        {rows && <>
          <div className="flex flex-wrap gap-x-5 gap-y-2">
            <label className="flex items-center gap-2"><Checkbox checked={header} disabled={busy} onChange={(event) => setHeader(event.target.checked)} />{t("dbTools.csvHeader")}</label>
            <label className="flex items-center gap-2"><Checkbox checked={emptyNull} disabled={busy} onChange={(event) => setEmptyNull(event.target.checked)} />{t("dbTools.csvEmptyNull")}</label>
            <label className="flex items-center gap-2"><span className="text-muted-foreground">{t("dbTools.csvMode")}</span>
              <Select className={field} value={mode} disabled={busy} onChange={(event) => setMode(event.target.value as typeof mode)}>
                <option value="insert">{t("dbTools.csvModeInsert")}</option><option value="ignore">{t("dbTools.csvModeIgnore")}</option><option value="replace">{t("dbTools.csvModeReplace")}</option>
              </Select>
            </label>
          </div>
          <p className="font-medium">{t("dbTools.csvMapping")}</p>
          <div className="grid gap-2 sm:grid-cols-2">
            {Array.from({ length: width }, (_, index) => <label key={index} className="flex items-center gap-2">
              <span className="w-32 truncate font-mono text-xs" title={rows[0][index]}>{header ? rows[0][index] : `#${index + 1}`}</span>
              <span className="text-muted-foreground">→</span>
              <Select className={`${field} min-w-0 flex-1`} value={mapping[index] || ""} disabled={busy} onChange={(event) => setMapping((current) => current.map((value, at) => (at === index ? event.target.value : value)))}>
                <option value="">{t("dbTools.csvSkip")}</option>
                {columns.map((column) => <option key={column.name} value={column.name}>{column.name} · {column.type}</option>)}
              </Select>
            </label>)}
          </div>
          <p className="text-xs text-muted-foreground">{t("dbTools.csvPreview", { rows: body.length })}</p>
          <div className="max-h-40 overflow-auto rounded-lg border">
            <table className="w-full text-xs"><tbody>{body.slice(0, 5).map((row, index) => <tr key={index} className="border-b last:border-0">{row.map((cell, at) => <td key={at} className="max-w-[12rem] truncate px-2 py-1 font-mono">{cell}</td>)}</tr>)}</tbody></table>
          </div>
        </>}
        {progress && <p className="flex items-center gap-2">{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dbTools.csvProgress", progress)}</p>}
        {result && <p className="rounded-lg bg-success/10 p-2">{result}</p>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("dbTools.close")}</Button>
        {!result && <Button disabled={busy || !body.length} onClick={() => void start()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dbTools.csvStart")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// ---------- Creating and changing tables (MySQL) ----------

export type ColumnDraft = { name: string; type: string; length: string; nullable: boolean; defaultValue: string; autoIncrement: boolean; primary: boolean };
const types = ["INT", "BIGINT", "TINYINT", "SMALLINT", "DECIMAL", "DOUBLE", "VARCHAR", "CHAR", "TEXT", "MEDIUMTEXT", "LONGTEXT", "DATE", "DATETIME", "TIMESTAMP", "TIME", "JSON", "BLOB", "LONGBLOB", "ENUM"];
const lengthTypes = new Set(["VARCHAR", "CHAR", "DECIMAL", "ENUM", "INT", "BIGINT", "TINYINT", "SMALLINT"]);
const numeric = /^-?\d+(\.\d+)?$/;
const blankColumn = (): ColumnDraft => ({ name: "", type: "VARCHAR", length: "255", nullable: true, defaultValue: "", autoIncrement: false, primary: false });

/** One column's definition, e.g. `name` VARCHAR(255) NOT NULL DEFAULT 'x'. */
export function columnSql(column: ColumnDraft) {
  let type = column.type;
  const length = column.length.trim();
  if (length && lengthTypes.has(type)) type += "(" + (type === "ENUM" ? length.split(",").map((item) => literal(item.trim().replace(/^'|'$/g, ""))).join(",") : length.replace(/[^0-9,]/g, "")) + ")";
  let sql = ident(column.name) + " " + type + (column.nullable && !column.primary ? " NULL" : " NOT NULL");
  const value = column.defaultValue.trim();
  if (value && !column.autoIncrement) {
    if (/^null$/i.test(value)) sql += " DEFAULT NULL";
    else if (/^current_timestamp(\(\))?$/i.test(value)) sql += " DEFAULT CURRENT_TIMESTAMP";
    else sql += " DEFAULT " + (numeric.test(value) && !/CHAR|TEXT|ENUM/.test(column.type) ? value : literal(column.defaultValue));
  }
  if (column.autoIncrement) sql += " AUTO_INCREMENT";
  return sql;
}

export function createTableSql(table: string, columns: ColumnDraft[], comment: string) {
  const keys = columns.filter((column) => column.primary).map((column) => ident(column.name));
  const lines = columns.map(columnSql);
  if (keys.length) lines.push("PRIMARY KEY (" + keys.join(", ") + ")");
  return "CREATE TABLE " + ident(table) + " (\n  " + lines.join(",\n  ") + "\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci" + (comment.trim() ? " COMMENT=" + literal(comment.trim()) : "");
}

function ColumnRow({ value, onChange, onRemove }: { value: ColumnDraft; onChange: (next: ColumnDraft) => void; onRemove?: () => void }) {
  const { t } = useI18n();
  return <div className="grid grid-cols-2 items-center gap-2 rounded-lg border p-2 sm:grid-cols-[1fr_8rem_5rem_1fr_auto]">
    <Input className="h-9 font-mono" aria-label={t("dbTools.columnName")} placeholder={t("dbTools.columnName")} value={value.name} onChange={(event) => onChange({ ...value, name: event.target.value })} />
    <Select className={field} aria-label={t("dbTools.type")} value={value.type} onChange={(event) => onChange({ ...value, type: event.target.value, length: event.target.value === "VARCHAR" ? "255" : event.target.value === "DECIMAL" ? "10,2" : "" })}>{types.map((type) => <option key={type}>{type}</option>)}</Select>
    <Input className="h-9 font-mono" aria-label={t("dbTools.length")} placeholder={t("dbTools.length")} disabled={!lengthTypes.has(value.type)} value={value.length} onChange={(event) => onChange({ ...value, length: event.target.value })} />
    <Input className="h-9 font-mono" aria-label={t("dbTools.defaultValue")} placeholder={t("dbTools.defaultValue")} value={value.defaultValue} onChange={(event) => onChange({ ...value, defaultValue: event.target.value })} />
    <div className="col-span-2 flex flex-wrap items-center gap-3 text-xs sm:col-span-1">
      <label className="flex items-center gap-1"><Checkbox checked={value.nullable} onChange={(event) => onChange({ ...value, nullable: event.target.checked })} />{t("dbTools.nullable")}</label>
      <label className="flex items-center gap-1"><Checkbox checked={value.primary} onChange={(event) => onChange({ ...value, primary: event.target.checked })} />{t("dbTools.primary")}</label>
      <label className="flex items-center gap-1"><Checkbox checked={value.autoIncrement} onChange={(event) => onChange({ ...value, autoIncrement: event.target.checked })} />{t("dbTools.autoIncrement")}</label>
      {onRemove && <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label="remove" onClick={onRemove}><Trash2 className="h-3.5 w-3.5" /></Button>}
    </div>
  </div>;
}

function nameProblem(names: string[], t: (key: string, values?: Record<string, string | number>) => string) {
  const bad = names.find((name) => !safeName.test(name));
  if (bad !== undefined) return t("dbTools.nameInvalid");
  const seen = new Set<string>();
  for (const name of names) {
    if (seen.has(name.toLowerCase())) return t("dbTools.duplicateColumn", { name });
    seen.add(name.toLowerCase());
  }
  return "";
}

export function CreateTableDialog({ target, onClose, onDone }: { target: DatabaseTarget; onClose: () => void; onDone: (table: string) => void }) {
  const { t } = useI18n();
  const [table, setTable] = useState("");
  const [comment, setComment] = useState("");
  const [columns, setColumns] = useState<ColumnDraft[]>([{ name: "id", type: "BIGINT", length: "", nullable: false, defaultValue: "", autoIncrement: true, primary: true }, blankColumn()]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const invalid = nameProblem([table, ...columns.map((column) => column.name)], t);
  const sql = createTableSql(table || "new_table", columns, comment);

  async function create() {
    setBusy(true); setProblem("");
    try { await runStatement(target, sql); onDone(table); } catch (error) { setProblem(errorMessage(error, t)); } finally { setBusy(false); }
  }

  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-3xl">
      <DialogHeader><DialogTitle>{t("dbTools.createTitle", { database: target.database })}</DialogTitle></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.tableName")}</span><Input className="h-9 font-mono" value={table} maxLength={64} onChange={(event) => setTable(event.target.value)} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.comment")}</span><Input className="h-9" value={comment} maxLength={200} onChange={(event) => setComment(event.target.value)} /></label>
        </div>
        <p className="font-medium">{t("dbTools.columns")}</p>
        <div className="space-y-2">{columns.map((column, index) => <ColumnRow key={index} value={column} onChange={(next) => setColumns((current) => current.map((item, at) => (at === index ? next : item)))} onRemove={columns.length > 1 ? () => setColumns((current) => current.filter((_, at) => at !== index)) : undefined} />)}</div>
        <Button size="sm" variant="outline" onClick={() => setColumns((current) => [...current, blankColumn()])}><Plus className="h-4 w-4" />{t("dbTools.addColumn")}</Button>
        <p className="text-xs text-muted-foreground">{t("dbTools.previewSql")}</p>
        <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{sql}</pre>
        {(problem || (table && invalid)) && <p className="text-destructive">{problem || invalid}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("dbTools.close")}</Button>
        <Button disabled={busy || !table || Boolean(invalid)} onClick={() => void create()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dbTools.create")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

type AlterOp = "add" | "change" | "drop" | "addIndex" | "dropIndex" | "rename";

/** Parses a column type as MySQL reports it, e.g. varchar(255) or decimal(10,2) unsigned. */
export function draftFromColumn(column: ColumnInfo): ColumnDraft {
  const match = /^(\w+)(?:\(([^)]*)\))?/.exec(column.type.trim());
  const type = (match?.[1] || "VARCHAR").toUpperCase();
  return { name: column.name, type: types.includes(type) ? type : "VARCHAR", length: match?.[2]?.replace(/'/g, "") || "", nullable: column.nullable !== false, defaultValue: "", autoIncrement: false, primary: false };
}

export function alterTableSql(table: string, op: AlterOp, values: { column: string; draft: ColumnDraft; after: string; indexName: string; indexColumns: string; unique: boolean; newName: string }) {
  const head = "ALTER TABLE " + ident(table) + " ";
  const position = values.after === "" ? "" : values.after === "\u0000first" ? " FIRST" : " AFTER " + ident(values.after);
  switch (op) {
    case "add": return head + "ADD COLUMN " + columnSql({ ...values.draft, primary: false }) + position;
    case "change": return head + "CHANGE COLUMN " + ident(values.column) + " " + columnSql({ ...values.draft, primary: false }) + position;
    case "drop": return head + "DROP COLUMN " + ident(values.column);
    case "addIndex": return head + "ADD " + (values.unique ? "UNIQUE " : "") + "INDEX " + ident(values.indexName) + " (" + values.indexColumns.split(",").map((item) => item.trim()).filter(Boolean).map(ident).join(", ") + ")";
    case "dropIndex": return head + "DROP INDEX " + ident(values.indexName);
    case "rename": return "RENAME TABLE " + ident(table) + " TO " + ident(values.newName);
  }
}

export function AlterTableDialog({ target, table, columns, onClose, onDone }: { target: DatabaseTarget; table: string; columns: ColumnInfo[]; onClose: () => void; onDone: (table: string) => void }) {
  const { t } = useI18n();
  const [op, setOp] = useState<AlterOp>("add");
  const [column, setColumn] = useState(columns[0]?.name || "");
  const [draft, setDraft] = useState<ColumnDraft>(blankColumn());
  const [after, setAfter] = useState("");
  const [indexName, setIndexName] = useState("");
  const [indexColumns, setIndexColumns] = useState("");
  const [unique, setUnique] = useState(false);
  const [newName, setNewName] = useState(table);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  useEffect(() => {
    if (op === "change") {
      const found = columns.find((item) => item.name === column);
      if (found) setDraft(draftFromColumn(found));
    } else if (op === "add") setDraft(blankColumn());
  }, [op, column, columns]);

  const sql = alterTableSql(table, op, { column, draft, after, indexName, indexColumns, unique, newName });
  const names = op === "add" || op === "change" ? [draft.name] : op === "addIndex" ? [indexName, ...indexColumns.split(",").map((item) => item.trim()).filter(Boolean)] : op === "dropIndex" ? [indexName] : op === "rename" ? [newName] : [column];
  const invalid = names.some((name) => !safeName.test(name)) ? t("dbTools.nameInvalid") : "";

  async function run() {
    setBusy(true); setProblem("");
    try { await runStatement(target, sql); onDone(op === "rename" ? newName : table); } catch (error) { setProblem(errorMessage(error, t)); } finally { setBusy(false); }
  }

  const label = { add: t("dbTools.opAdd"), change: t("dbTools.opChange"), drop: t("dbTools.opDrop"), addIndex: t("dbTools.opAddIndex"), dropIndex: t("dbTools.opDropIndex"), rename: t("dbTools.opRename") };
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-3xl">
      <DialogHeader><DialogTitle>{t("dbTools.alterTitle", { table })}</DialogTitle></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.operation")}</span>
            <Select className={`${field} w-full`} value={op} onChange={(event) => setOp(event.target.value as AlterOp)}>{(Object.keys(label) as AlterOp[]).map((key) => <option key={key} value={key}>{label[key]}</option>)}</Select>
          </label>
          {(op === "change" || op === "drop") && <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.column")}</span>
            <Select className={`${field} w-full`} value={column} onChange={(event) => setColumn(event.target.value)}>{columns.map((item) => <option key={item.name} value={item.name}>{item.name} · {item.type}</option>)}</Select>
          </label>}
        </div>
        {(op === "add" || op === "change") && <>
          <ColumnRow value={draft} onChange={setDraft} />
          <label className="block space-y-1"><span className="text-muted-foreground">{t("dbTools.after")}</span>
            <Select className={`${field} w-full`} value={after} onChange={(event) => setAfter(event.target.value)}>
              <option value="">{op === "add" ? t("dbTools.atEnd") : "—"}</option>
              <option value={"\u0000first"}>FIRST</option>
              {columns.filter((item) => item.name !== column || op === "add").map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
            </Select>
          </label>
        </>}
        {op === "drop" && <p className="rounded-lg bg-destructive/10 p-2 text-destructive">{t("dbTools.dropWarning")}</p>}
        {(op === "addIndex" || op === "dropIndex") && <div className="grid gap-3 sm:grid-cols-2">
          <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.indexName")}</span><Input className="h-9 font-mono" value={indexName} onChange={(event) => setIndexName(event.target.value)} /></label>
          {op === "addIndex" && <label className="space-y-1"><span className="text-muted-foreground">{t("dbTools.indexColumns")}</span><Input className="h-9 font-mono" value={indexColumns} placeholder={columns.slice(0, 2).map((item) => item.name).join(",")} onChange={(event) => setIndexColumns(event.target.value)} /></label>}
          {op === "addIndex" && <label className="flex items-center gap-2"><Checkbox checked={unique} onChange={(event) => setUnique(event.target.checked)} />{t("dbTools.unique")}</label>}
        </div>}
        {op === "rename" && <label className="block space-y-1"><span className="text-muted-foreground">{t("dbTools.newName")}</span><Input className="h-9 font-mono" value={newName} onChange={(event) => setNewName(event.target.value)} /></label>}
        <p className="text-xs text-muted-foreground">{t("dbTools.previewSql")}</p>
        <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{sql}</pre>
        {(problem || invalid) && <p className="text-destructive">{problem || invalid}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("dbTools.close")}</Button>
        <Button variant={op === "drop" || op === "dropIndex" ? "destructive" : "default"} disabled={busy || Boolean(invalid)} onClick={() => void run()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dbTools.run")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
