import { useEffect, useMemo, useState } from "react";
import { Loader2, ShieldCheck } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";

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
        {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : (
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
                <button type="button" onClick={() => setDatabase(grant.database)} className={cn("flex w-full flex-wrap items-center gap-1.5 rounded-lg border px-3 py-2 text-left text-xs hover:bg-muted/40", database === grant.database && "border-primary/50 bg-primary/5")}>
                  <span className="font-mono font-medium">{grant.database}</span>
                  {grant.all ? <Badge variant="success">{localize("全部权限", "All")}</Badge> : grant.privileges.map((item) => <Badge key={item} variant="secondary">{item}</Badge>)}
                  {grant.grantOption && <Badge variant="warning">GRANT OPTION</Badge>}
                </button>
              </li>
            ))}
            {!global?.privileges.length && !perDatabase.length && <li className="text-xs text-muted-foreground">{localize("{user} 还没有任何库的权限，只能登录。", "{user} can sign in but has no database privileges.", { user })}</li>}
          </ul>
        )}
      </div>
      <div className="space-y-3 rounded-xl border p-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm font-medium">{localize("编辑库权限", "Edit privileges on")}</span>
          <select className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-2 text-sm" value={database} onChange={(event) => setDatabase(event.target.value)} aria-label={localize("数据库", "Database")}>
            {databases.map((name) => <option key={name} value={name}>{name}</option>)}
          </select>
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
                    <input type="checkbox" className="h-3.5 w-3.5" checked={chosen.has(item.key)} onChange={() => toggle(item.key)} />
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
