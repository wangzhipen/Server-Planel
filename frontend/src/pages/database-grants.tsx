import { LoadingState } from "@/components/ui/states";
import { useEffect, useMemo, useState } from "react";
import { Loader2, ShieldCheck } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

/** MySQL database-level privileges in the order the editor shows them. */
export const PRIVILEGE_GROUPS: Array<{ zh: string; en: string; items: Array<{ key: string; zh: string; en: string }> }> = [
  { zh: "数据读写", en: "Data", items: [
    { key: "SELECT", zh: "查询", en: "Read" }, { key: "INSERT", zh: "新增", en: "Insert" },
    { key: "UPDATE", zh: "修改", en: "Update" }, { key: "DELETE", zh: "删除", en: "Delete" },
  ] },
  { zh: "表结构", en: "Structure", items: [
    { key: "CREATE", zh: "建表", en: "Create" }, { key: "ALTER", zh: "改表", en: "Alter" },
    { key: "DROP", zh: "删表", en: "Drop" }, { key: "INDEX", zh: "索引", en: "Index" },
    { key: "REFERENCES", zh: "外键", en: "References" },
  ] },
  { zh: "视图与程序", en: "Views and routines", items: [
    { key: "CREATE VIEW", zh: "建视图", en: "Create view" }, { key: "SHOW VIEW", zh: "看视图", en: "Show view" },
    { key: "TRIGGER", zh: "触发器", en: "Trigger" }, { key: "EVENT", zh: "事件", en: "Event" },
    { key: "EXECUTE", zh: "执行过程", en: "Execute" }, { key: "CREATE ROUTINE", zh: "建过程", en: "Create routine" },
    { key: "ALTER ROUTINE", zh: "改过程", en: "Alter routine" },
  ] },
  { zh: "其他", en: "Other", items: [
    { key: "LOCK TABLES", zh: "锁表", en: "Lock tables" }, { key: "CREATE TEMPORARY TABLES", zh: "临时表", en: "Temporary tables" },
  ] },
];
export const ALL_PRIVILEGES = PRIVILEGE_GROUPS.flatMap((group) => group.items.map((item) => item.key));

export const PRESETS: Array<{ id: string; zh: string; en: string; keys: string[] }> = [
  { id: "read", zh: "只读", en: "Read only", keys: ["SELECT", "SHOW VIEW"] },
  { id: "readwrite", zh: "读写", en: "Read / write", keys: ["SELECT", "INSERT", "UPDATE", "DELETE", "SHOW VIEW", "LOCK TABLES", "CREATE TEMPORARY TABLES"] },
  { id: "app", zh: "应用账号（读写 + 建表改表）", en: "Application (read/write + schema)", keys: ["SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "INDEX", "REFERENCES", "CREATE VIEW", "SHOW VIEW", "LOCK TABLES", "CREATE TEMPORARY TABLES", "TRIGGER", "EXECUTE"] },
  { id: "all", zh: "全部权限", en: "All", keys: ALL_PRIVILEGES },
];

export type Grant = { scope: string; database: string; privileges: string[]; all: boolean; grantOption: boolean; raw: string };

/** Reads MySQL "SHOW GRANTS" lines into one entry per database. */
export function parseGrants(lines: string[]): Grant[] {
  const out: Grant[] = [];
  for (const raw of lines) {
    const match = /^GRANT\s+(.+?)\s+ON\s+(\S+)\s+TO\s+/i.exec(raw.trim());
    if (!match) continue;
    const scope = match[2];
    const db = /^[`"]?([^`".]+)[`"]?\.\*$/.exec(scope);
    const database = scope === "*.*" ? "*" : db ? db[1].replace(/\\_/g, "_") : scope;
    const text = match[1].toUpperCase();
    const all = /\bALL( PRIVILEGES)?\b/.test(text);
    const privileges = all ? ALL_PRIVILEGES : text.split(",").map((item) => item.replace(/\(.*\)/, "").trim()).filter((item) => item && item !== "USAGE");
    out.push({ scope, database, privileges, all, grantOption: /WITH GRANT OPTION/i.test(raw), raw });
  }
  return out;
}

/** Per-database privilege editor for one MySQL user: pick privileges by
 * group or preset, then save the difference as one grant and one revoke. */
export function GrantsEditor({ user, lines, loading, databases, busy, onApply }: {
  user: string;
  lines: string[];
  loading: boolean;
  databases: string[];
  busy: boolean;
  onApply: (database: string, grant: string[], revoke: string[]) => Promise<void>;
}) {
  const grants = useMemo(() => parseGrants(lines), [lines]);
  const global = grants.find((item) => item.database === "*");
  const perDatabase = grants.filter((item) => item.database !== "*");
  const [database, setDatabase] = useState("");
  const current = useMemo(() => new Set(perDatabase.find((item) => item.database === database)?.privileges || []), [perDatabase, database]);
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  useEffect(() => { if (!database && databases.length) setDatabase(perDatabase[0]?.database || databases[0]); }, [databases, perDatabase, database]);
  useEffect(() => { setChosen(new Set(current)); }, [current]);
  const add = [...chosen].filter((key) => !current.has(key));
  const remove = [...current].filter((key) => !chosen.has(key));
  const toggle = (key: string) => setChosen((value) => { const next = new Set(value); if (next.has(key)) next.delete(key); else next.add(key); return next; });
  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <p className="text-xs font-medium text-muted-foreground">{localize("当前授权", "Current grants")}</p>
        {loading ? <LoadingState className="py-4" /> : (
          <ul className="space-y-1.5">
            {global && global.privileges.length > 0 && (
              <li className="flex flex-wrap items-center gap-1.5 rounded-lg border border-warning/40 bg-warning/5 px-3 py-2 text-xs">
                <ShieldCheck className="h-3.5 w-3.5 text-warning" /><span className="font-medium">{localize("全局（所有库）", "Global (every database)")}</span>
                {global.all ? <Badge variant="warning">ALL</Badge> : global.privileges.slice(0, 8).map((item) => <Badge key={item} variant="secondary">{item}</Badge>)}
                {global.privileges.length > 8 && !global.all && <span className="text-muted-foreground">+{global.privileges.length - 8}</span>}
              </li>
            )}
            {perDatabase.map((grant) => (
              <li key={grant.scope}>
                <PlainButton type="button" onClick={() => setDatabase(grant.database)} className={cn("flex w-full flex-wrap items-center gap-1.5 rounded-lg border px-3 py-2 text-left text-xs hover:bg-muted/40", database === grant.database && "border-primary/50 bg-primary/5")}>
                  <span className="font-mono font-medium">{grant.database}</span>
                  {grant.all ? <Badge variant="success">{localize("全部权限", "All")}</Badge> : grant.privileges.map((item) => <Badge key={item} variant="secondary">{item}</Badge>)}
                  {grant.grantOption && <Badge variant="warning">GRANT OPTION</Badge>}
                </PlainButton>
              </li>
            ))}
            {!global?.privileges.length && !perDatabase.length && <li className="text-xs text-muted-foreground">{localize("{user} 还没有任何库的权限，只能登录。", "{user} can sign in but has no database privileges.", { user })}</li>}
          </ul>
        )}
      </div>
      <div className="space-y-3 rounded-xl border p-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm font-medium">{localize("编辑库权限", "Edit privileges on")}</span>
          <Select className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-2 text-sm" value={database} onChange={(event) => setDatabase(event.target.value)} aria-label={localize("数据库", "Database")}>
            {databases.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {PRESETS.map((preset) => (
            <Button key={preset.id} type="button" size="sm" variant="outline" className="h-7 text-xs" onClick={() => setChosen(new Set(preset.keys))}>{localize(preset.zh, preset.en)}</Button>
          ))}
          <Button type="button" size="sm" variant="ghost" className="h-7 text-xs" onClick={() => setChosen(new Set())}>{localize("清空", "None")}</Button>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          {PRIVILEGE_GROUPS.map((group) => (
            <fieldset key={group.en} className="space-y-1.5">
              <legend className="mb-1 text-xs font-medium text-muted-foreground">{localize(group.zh, group.en)}</legend>
              <div className="flex flex-wrap gap-1.5">
                {group.items.map((item) => (
                  <label key={item.key} title={item.key} className={cn("flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1 text-xs", chosen.has(item.key) ? "border-primary/50 bg-primary/10 text-primary" : "text-muted-foreground")}>
                    <Checkbox className="h-3.5 w-3.5" checked={chosen.has(item.key)} onChange={() => toggle(item.key)} />
                    {localize(item.zh, item.en)}
                  </label>
                ))}
              </div>
            </fieldset>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-2 border-t pt-3 text-xs">
          <span className="text-muted-foreground">
            {add.length || remove.length ? localize("将授予 {a} 项、撤销 {r} 项", "Grants {a}, revokes {r}", { a: add.length, r: remove.length }) : localize("没有改动", "No changes")}
          </span>
          <Button size="sm" className="ml-auto" disabled={busy || !database || (!add.length && !remove.length)} onClick={() => void onApply(database, add, remove)}>
            {busy && <Loader2 className="h-4 w-4 animate-spin" />}{localize("保存权限", "Save privileges")}
          </Button>
        </div>
      </div>
    </div>
  );
}

/** PostgreSQL privilege levels the panel sets on one database. */
export const PG_LEVELS: Array<{ id: string; zh: string; en: string; desc: { zh: string; en: string } }> = [
  { id: "READ", zh: "只读", en: "Read only", desc: { zh: "查询所有表（含以后新建的表），不能修改。适合报表、备份账号。", en: "Query every table, including future ones; no changes. For reports and backups." } },
  { id: "READWRITE", zh: "读写", en: "Read/write", desc: { zh: "增删改查所有表的数据，不能建表或改表结构。适合业务程序。", en: "Read and change data in every table; no schema changes. For applications." } },
  { id: "ALL PRIVILEGES", zh: "全部（所有者）", en: "All (owner)", desc: { zh: "成为库的所有者：建表、改结构、授权给别人。适合给应用独占一个库。", en: "Owns the database: create tables, change schema, grant others. For an app's own database." } },
  { id: "CONNECT", zh: "只连接", en: "Connect only", desc: { zh: "只能连接这个库，看不到表数据。用于先开通、再单独授权。", en: "May connect but read no table data; grant more separately." } },
];

function pgLevelLabel(id: string) {
  const level = PG_LEVELS.find((item) => item.id === id);
  return level ? localize(level.zh, level.en) : id;
}

/** PostgreSQL grants: what the user has now and one level to set per database. */
export function PgGrantsEditor({ lines, loading, error, databases, busy, onApply }: {
  lines: string[]; loading: boolean; error?: string; databases: string[]; busy: boolean;
  onApply(database: string, action: "grant" | "revoke", level: string): Promise<void>;
}) {
  const current = useMemo(() => lines.map((line) => { const [kind, ...rest] = line.trim().split(/\s+/); return { kind, database: rest.join(" ") }; }).filter((item) => item.database), [lines]);
  const [database, setDatabase] = useState(databases[0] || "");
  const [level, setLevel] = useState("READWRITE");
  useEffect(() => { if (!databases.includes(database)) setDatabase(databases[0] || ""); }, [databases, database]);
  const owned = current.some((item) => item.kind === "OWNER" && item.database === database);
  return (
    <div className="space-y-4">
      <div className="space-y-1.5">
        <p className="text-xs font-medium text-muted-foreground">{localize("当前授权", "Current grants")}</p>
        <div className="flex min-h-9 flex-wrap items-center gap-1.5 rounded-lg border bg-muted/30 p-2">
          {loading ? <span className="text-xs text-muted-foreground">{localize("加载中…", "Loading…")}</span>
            : error ? <span className="text-xs text-destructive">{error}</span>
            : current.length === 0 ? <span className="text-xs text-muted-foreground">{localize("还没有任何库的授权", "No database grants yet")}</span>
            : current.map((item) => <Badge key={item.kind + item.database} variant={item.kind === "OWNER" ? "success" : "secondary"} className="font-mono">{item.database}<span className="ml-1 font-sans text-micro opacity-75">{item.kind === "OWNER" ? localize("所有者", "owner") : localize("已授权", "granted")}</span></Badge>)}
        </div>
      </div>
      <label className="block space-y-1.5 text-sm">
        <span className="text-muted-foreground">{localize("数据库", "Database")}</span>
        <Select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={database} onChange={(event) => setDatabase(event.target.value)}>{databases.map((name) => <option key={name}>{name}</option>)}</Select>
      </label>
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup">
        {PG_LEVELS.map((item) => (
          <PlainButton key={item.id} type="button" role="radio" aria-checked={level === item.id} onClick={() => setLevel(item.id)}
            className={cn("rounded-lg border p-3 text-left transition-colors", level === item.id ? "border-primary bg-primary/5 ring-1 ring-primary/40" : "hover:bg-muted/50")}>
            <p className="flex items-center gap-1.5 text-sm font-medium">{level === item.id && <ShieldCheck className="h-3.5 w-3.5 text-primary" />}{localize(item.zh, item.en)}</p>
            <p className="mt-1 text-xs leading-5 text-muted-foreground">{localize(item.desc.zh, item.desc.en)}</p>
          </PlainButton>
        ))}
      </div>
      {owned && <p className="rounded-md bg-warning/10 px-3 py-2 text-xs text-warning">{localize("该用户是这个库的所有者，所有者始终拥有全部权限；要降级请先把库转给其他用户。", "This user owns the database and always has every privilege; transfer ownership first to lower it.")}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="outline" disabled={busy || !database} onClick={() => void onApply(database, "revoke", "ALL PRIVILEGES")}>{localize("撤销这个库的权限", "Revoke this database")}</Button>
        <Button disabled={busy || !database} onClick={() => void onApply(database, "grant", level)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{localize("设为「{level}」", "Set to {level}", { level: pgLevelLabel(level) })}</Button>
      </div>
    </div>
  );
}
