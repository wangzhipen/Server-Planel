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
import "@/i18n/pages/database-create-wizard";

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
  const { t, tx } = useI18n();
  const [draft, setDraft] = useState<DatabaseDraft>({ name: "", user: { name: "", password: "", permission: "ALL PRIVILEGES" }, backup: true });
  const setUser = (patch: Partial<DatabaseDraft["user"]>) => setDraft((value) => ({ ...value, user: { ...value.user, ...patch } }));
  const levels = engine === "mysql"
    ? [{ value: "ALL PRIVILEGES", label: t("databaseCreateWizard.all") }, ...PRESETS.filter((preset) => preset.id !== "all").map((preset) => ({ value: preset.keys.join(","), label: tx(preset.zh, preset.en) }))]
    : PG_LEVELS.map((level) => ({ value: level.id, label: tx(level.zh, level.en) }));
  const levelLabel = levels.find((level) => level.value === draft.user.permission)?.label ?? draft.user.permission;
  const hint = `Engine: ${engine}. Privilege choices: ${levels.map((level) => `${level.value} (${level.label})`).join("; ")}. Existing databases: ${existing.slice(0, 50).join(", ") || "none"}.`;
  return (
    <div className="space-y-3">
    <WizardAssist kind="database" hint={hint} onFill={(fields) => setDraft((value) => fillDatabase(value, fields, levels.map((level) => level.value)))} />
    <Wizard
      onCancel={onCancel}
      onFinish={() => onCreate({ ...draft, name: draft.name.trim(), user: { ...draft.user, name: draft.user.name.trim() } })}
      finishLabel={t("databaseCreateWizard.createTheDatabase")}
      steps={[
        {
          id: "name", title: t("databaseCreateWizard.name"), validate: () => databaseNameProblem(draft.name, existing, tx), content: (
            <label className="block space-y-1.5 text-sm">
              <span className="text-muted-foreground">{t("databaseCreateWizard.databaseName")}</span>
              <Input autoFocus value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={t("databaseCreateWizard.eGBlog")} className="h-10 font-mono" />
              <span className="block text-xs text-muted-foreground">{engine === "mysql" ? t("databaseCreateWizard.characterSetUtf8mb4") : t("databaseCreateWizard.encodingUtf8")}</span>
            </label>
          ),
        },
        {
          id: "user", title: t("databaseCreateWizard.user"), description: t("databaseCreateWizard.optionalAnAccountFor"), optional: true, onSkip: () => setUser({ name: "", password: "" }), validate: () => databaseUserProblem(draft.user, tx), content: (
            <div className="space-y-3">
              <p className="text-xs text-muted-foreground">{t("databaseCreateWizard.leaveItEmptyOr")}</p>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseCreateWizard.username")}</span><Input className="h-10" autoComplete="off" value={draft.user.name} onChange={(event) => setUser({ name: event.target.value })} placeholder={draft.name.trim() || "app"} /></label>
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseCreateWizard.password")}</span><Input className="h-10" type="password" autoComplete="new-password" value={draft.user.password} onChange={(event) => setUser({ password: event.target.value })} /></label>
              </div>
              <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseCreateWizard.privilegesOnThisDatabase")}</span>
                <Select className="h-10" value={draft.user.permission} onChange={(event) => setUser({ permission: event.target.value })}>{levels.map((level) => <option key={level.value} value={level.value}>{level.label}</option>)}</Select>
              </label>
            </div>
          ),
        },
        {
          id: "review", title: t("databaseCreateWizard.backupAndReview"), validate: () => databaseNameProblem(draft.name, existing, tx) ?? databaseUserProblem(draft.user, tx), content: (
            <div className="space-y-3">
              <dl className="rounded-lg border px-3">
                <Row label={t("databaseCreateWizard.database")}><code className="font-mono text-xs">{draft.name.trim()}</code></Row>
                <Row label={t("databaseCreateWizard.user")}>{draft.user.name.trim() ? <><code className="font-mono text-xs">{draft.user.name.trim()}</code> · {levelLabel}</> : t("databaseCreateWizard.none")}</Row>
              </dl>
              <label className="flex items-start gap-2 text-sm">
                <Checkbox className="mt-0.5" checked={draft.backup} onChange={(event) => setDraft({ ...draft, backup: event.target.checked })} />
                <span>{t("databaseCreateWizard.backUpThisDatabase")}<span className="block text-xs text-muted-foreground">{t("databaseCreateWizard.keptInTheBackup")}</span></span>
              </label>
            </div>
          ),
        },
      ]}
    />
    </div>
  );
}
