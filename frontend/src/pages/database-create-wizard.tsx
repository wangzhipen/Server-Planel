// Creating a database in three steps: its name, optionally a user who can use
// it, then the daily backup and a last look before anything is created.
import { useState, type ReactNode } from "react";
import { Wizard } from "@/components/wizard";
import { WizardAssist } from "@/components/ai-entry/wizard-assist";
import { fillDatabase } from "@/lib/wizard-fill";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useI18n } from "@/i18n";
import { PG_LEVELS, PRESETS } from "@/pages/database-grants";

export type DatabaseDraft = {
  name: string;
  /** A new user for this database; empty name when none is wanted. */
  user: { name: string; password: string; permission: string };
  backup: boolean;
};

const namePattern = /^[A-Za-z0-9_]{1,64}$/;
const userPattern = /^[A-Za-z0-9_.-]{1,32}$/;

export function databaseNameProblem(name: string, existing: readonly string[], tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  const value = name.trim();
  if (!namePattern.test(value)) return tx("库名只能用字母、数字和下划线，最长 64 个字符", "Use letters, digits and underscores, up to 64 characters");
  if (existing.some((item) => item.toLowerCase() === value.toLowerCase())) return tx("已经有一个叫 {name} 的库", "There is already a database called {name}", { name: value });
  return undefined;
}

export function databaseUserProblem(user: DatabaseDraft["user"], tx: (zh: string, en: string) => string) {
  if (!user.name.trim()) return undefined;
  if (!userPattern.test(user.name.trim())) return tx("用户名只能用字母、数字和 . _ -，最长 32 个字符", "Use letters, digits and . _ - for the user, up to 32 characters");
  if (user.password.length < 6) return tx("密码至少 6 位", "The password needs at least 6 characters");
  return undefined;
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[7rem_1fr] gap-3 border-b py-2 text-sm last:border-b-0">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-all">{children}</dd>
    </div>
  );
}

export function DatabaseCreateWizard({ engine, existing, onCancel, onCreate }: {
  engine: "mysql" | "postgresql";
  existing: readonly string[];
  onCancel: () => void;
  /** Throws when the database was not created; the wizard keeps what was entered. */
  onCreate: (draft: DatabaseDraft) => Promise<void>;
}) {
  const { tx } = useI18n();
  const [draft, setDraft] = useState<DatabaseDraft>({ name: "", user: { name: "", password: "", permission: "ALL PRIVILEGES" }, backup: true });
  const setUser = (patch: Partial<DatabaseDraft["user"]>) => setDraft((value) => ({ ...value, user: { ...value.user, ...patch } }));
  const levels = engine === "mysql"
    ? [{ value: "ALL PRIVILEGES", label: tx("全部权限", "All") }, ...PRESETS.filter((preset) => preset.id !== "all").map((preset) => ({ value: preset.keys.join(","), label: tx(preset.zh, preset.en) }))]
    : PG_LEVELS.map((level) => ({ value: level.id, label: tx(level.zh, level.en) }));
  const levelLabel = levels.find((level) => level.value === draft.user.permission)?.label ?? draft.user.permission;
  const hint = `Engine: ${engine}. Privilege choices: ${levels.map((level) => `${level.value} (${level.label})`).join("; ")}. Existing databases: ${existing.slice(0, 50).join(", ") || "none"}.`;
  return (
    <div className="space-y-3">
    <WizardAssist kind="database" hint={hint} onFill={(fields) => setDraft((value) => fillDatabase(value, fields, levels.map((level) => level.value)))} />
    <Wizard
      onCancel={onCancel}
      onFinish={() => onCreate({ ...draft, name: draft.name.trim(), user: { ...draft.user, name: draft.user.name.trim() } })}
      finishLabel={tx("创建数据库", "Create the database")}
      steps={[
        {
          id: "name", title: tx("库名", "Name"), validate: () => databaseNameProblem(draft.name, existing, tx), content: (
            <label className="block space-y-1.5 text-sm">
              <span className="text-muted-foreground">{tx("数据库名", "Database name")}</span>
              <Input autoFocus value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={tx("例如 blog", "e.g. blog")} className="h-10 font-mono" />
              <span className="block text-xs text-muted-foreground">{engine === "mysql" ? tx("字符集 utf8mb4。", "Character set utf8mb4.") : tx("编码 UTF8。", "Encoding UTF8.")}</span>
            </label>
          ),
        },
        {
          id: "user", title: tx("访问用户", "User"), description: tx("可选：给应用一个只能用这个库的账号", "Optional: an account for an app that can use only this database"), optional: true, onSkip: () => setUser({ name: "", password: "" }), validate: () => databaseUserProblem(draft.user, tx), content: (
            <div className="space-y-3">
              <p className="text-xs text-muted-foreground">{tx("留空或点「跳过」就只创建库；以后也可以在「用户」里添加。", "Leave it empty or skip to create only the database; users can be added later under Users.")}</p>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><Input className="h-10" autoComplete="off" value={draft.user.name} onChange={(event) => setUser({ name: event.target.value })} placeholder={draft.name.trim() || "app"} /></label>
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("密码", "Password")}</span><Input className="h-10" type="password" autoComplete="new-password" value={draft.user.password} onChange={(event) => setUser({ password: event.target.value })} /></label>
              </div>
              <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("在这个库上的权限", "Privileges on this database")}</span>
                <Select className="h-10" value={draft.user.permission} onChange={(event) => setUser({ permission: event.target.value })}>{levels.map((level) => <option key={level.value} value={level.value}>{level.label}</option>)}</Select>
              </label>
            </div>
          ),
        },
        {
          id: "review", title: tx("备份与确认", "Backup and review"), validate: () => databaseNameProblem(draft.name, existing, tx) ?? databaseUserProblem(draft.user, tx), content: (
            <div className="space-y-3">
              <dl className="rounded-lg border px-3">
                <Row label={tx("数据库", "Database")}><code className="font-mono text-xs">{draft.name.trim()}</code></Row>
                <Row label={tx("访问用户", "User")}>{draft.user.name.trim() ? <><code className="font-mono text-xs">{draft.user.name.trim()}</code> · {levelLabel}</> : tx("不创建", "None")}</Row>
              </dl>
              <label className="flex items-start gap-2 text-sm">
                <Checkbox className="mt-0.5" checked={draft.backup} onChange={(event) => setDraft({ ...draft, backup: event.target.checked })} />
                <span>{tx("每天备份这个库（推荐）", "Back up this database daily (recommended)")}<span className="block text-xs text-muted-foreground">{tx("保存到备份中心，保留 7 份；可在备份中心推送到异地。", "Kept in the backup center, 7 copies; it can be pushed off-site from there.")}</span></span>
              </label>
            </div>
          ),
        },
      ]}
    />
    </div>
  );
}
