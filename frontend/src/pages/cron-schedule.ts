// Cron helpers for the scheduled-task page: a schedule builder model, a
// readable description, next-run computation and the log wrapper that lets
// the panel show each task's last result.

export type Freq = "minutes" | "hourly" | "daily" | "weekly" | "monthly" | "custom";

export type Plan = { freq: Freq; every: number; minute: number; hour: number; weekdays: number[]; monthDay: number; expr: string };

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

export const DEFAULT_PLAN: Plan = { freq: "daily", every: 5, minute: 0, hour: 2, weekdays: [1], monthDay: 1, expr: "0 2 * * *" };

export function planToExpr(plan: Plan): string {
  const minute = clamp(plan.minute, 0, 59);
  const hour = clamp(plan.hour, 0, 23);
  switch (plan.freq) {
    case "minutes":
      return `*/${clamp(plan.every, 1, 59)} * * * *`;
    case "hourly":
      return `${minute} ${plan.every > 1 ? `*/${clamp(plan.every, 1, 23)}` : "*"} * * *`;
    case "daily":
      return `${minute} ${hour} * * *`;
    case "weekly":
      return `${minute} ${hour} * * ${(plan.weekdays.length ? [...plan.weekdays].sort((a, b) => a - b) : [1]).join(",")}`;
    case "monthly":
      return `${minute} ${hour} ${clamp(plan.monthDay, 1, 31)} * *`;
    default:
      return plan.expr.trim().replace(/\s+/g, " ");
  }
}

function clamp(value: number, min: number, max: number) {
  return Math.min(max, Math.max(min, Math.round(Number(value) || 0)));
}

/** Best-effort reverse of planToExpr; anything else stays a custom expression. */
export function exprToPlan(expr: string): Plan {
  const value = expr.trim().replace(/\s+/g, " ");
  const base = { ...DEFAULT_PLAN, expr: value };
  let match = /^\*\/(\d+) \* \* \* \*$/.exec(value);
  if (match) return { ...base, freq: "minutes", every: Number(match[1]) };
  match = /^(\d+) (\*|\*\/(\d+)) \* \* \*$/.exec(value);
  if (match) return { ...base, freq: "hourly", minute: Number(match[1]), every: match[3] ? Number(match[3]) : 1 };
  match = /^(\d+) (\d+) \* \* \*$/.exec(value);
  if (match) return { ...base, freq: "daily", minute: Number(match[1]), hour: Number(match[2]) };
  match = /^(\d+) (\d+) \* \* ([0-7](,[0-7])*)$/.exec(value);
  if (match) return { ...base, freq: "weekly", minute: Number(match[1]), hour: Number(match[2]), weekdays: [...new Set(match[3].split(",").map((day) => Number(day) % 7))] };
  match = /^(\d+) (\d+) (\d+) \* \*$/.exec(value);
  if (match) return { ...base, freq: "monthly", minute: Number(match[1]), hour: Number(match[2]), monthDay: Number(match[3]) };
  return { ...base, freq: "custom" };
}

const pad = (value: number) => String(value).padStart(2, "0");

export function weekdayName(day: number, tx: Tx) {
  return [tx("周日", "Sun"), tx("周一", "Mon"), tx("周二", "Tue"), tx("周三", "Wed"), tx("周四", "Thu"), tx("周五", "Fri"), tx("周六", "Sat")][day % 7];
}

/** Describes an expression in words: 每天 02:00, 每 5 分钟, 每周一、三 08:30. */
export function describeExpr(expr: string, tx: Tx): string {
  if (!parseExpr(expr)) return tx("无效的表达式", "Invalid expression");
  const plan = exprToPlan(expr);
  const time = `${pad(plan.hour)}:${pad(plan.minute)}`;
  switch (plan.freq) {
    case "minutes":
      return plan.every === 1 ? tx("每分钟", "Every minute") : tx("每 {n} 分钟", "Every {n} minutes", { n: plan.every });
    case "hourly":
      return plan.every > 1 ? tx("每 {n} 小时的第 {m} 分", "Every {n} hours at minute {m}", { n: plan.every, m: plan.minute }) : tx("每小时的第 {m} 分", "Hourly at minute {m}", { m: plan.minute });
    case "daily":
      return tx("每天 {t}", "Daily at {t}", { t: time });
    case "weekly":
      return plan.weekdays.length === 7 ? tx("每天 {t}", "Daily at {t}", { t: time }) : tx("每{d} {t}", "Every {d} at {t}", { d: plan.weekdays.map((day) => weekdayName(day, tx)).join(tx("、", ", ")), t: time });
    case "monthly":
      return tx("每月 {d} 日 {t}", "Monthly on day {d} at {t}", { d: plan.monthDay, t: time });
    default:
      return tx("自定义：{e}", "Custom: {e}", { e: expr.trim() });
  }
}

type Field = Set<number> | null; // null = every value ("*")

function parseField(text: string, min: number, max: number): Field | undefined {
  if (text === "*") return null;
  const values = new Set<number>();
  for (const part of text.split(",")) {
    const match = /^(\*|(\d+)(?:-(\d+))?)(?:\/(\d+))?$/.exec(part);
    if (!match) return undefined;
    const step = match[4] ? Number(match[4]) : 1;
    let from = min;
    let to = max;
    if (match[1] !== "*") {
      from = Number(match[2]);
      to = match[3] !== undefined ? Number(match[3]) : match[4] ? max : from;
    }
    if (step < 1 || from < min || to > max || from > to) return undefined;
    for (let value = from; value <= to; value += step) values.add(value);
  }
  return values;
}

type Parsed = { minute: Field; hour: Field; dom: Field; month: Field; dow: Field };

export function parseExpr(expr: string): Parsed | undefined {
  const fields = expr.trim().split(/\s+/);
  if (fields.length !== 5) return undefined;
  const minute = parseField(fields[0], 0, 59);
  const hour = parseField(fields[1], 0, 23);
  const dom = parseField(fields[2], 1, 31);
  const month = parseField(fields[3], 1, 12);
  let dow = parseField(fields[4], 0, 7);
  if (minute === undefined || hour === undefined || dom === undefined || month === undefined || dow === undefined) return undefined;
  if (dow && dow.has(7)) {
    dow = new Set(dow);
    dow.add(0);
  }
  return { minute, hour, dom, month, dow };
}

const has = (field: Field, value: number) => field === null || field.has(value);

/** The next `count` run times after `from`, in the browser's time zone. */
export function nextRuns(expr: string, count = 3, from = new Date()): Date[] {
  const parsed = parseExpr(expr);
  if (!parsed) return [];
  const runs: Date[] = [];
  const at = new Date(from);
  at.setSeconds(0, 0);
  at.setMinutes(at.getMinutes() + 1);
  for (let guard = 0; guard < 200000 && runs.length < count; guard++) {
    if (!has(parsed.month, at.getMonth() + 1)) {
      at.setMonth(at.getMonth() + 1, 1);
      at.setHours(0, 0, 0, 0);
      continue;
    }
    const domOk = has(parsed.dom, at.getDate());
    const dowOk = has(parsed.dow, at.getDay());
    // Classic cron: when both day fields are restricted, either may match.
    const dayOk = parsed.dom !== null && parsed.dow !== null ? domOk || dowOk : domOk && dowOk;
    if (!dayOk) {
      at.setDate(at.getDate() + 1);
      at.setHours(0, 0, 0, 0);
      continue;
    }
    if (!has(parsed.hour, at.getHours())) {
      at.setHours(at.getHours() + 1, 0, 0, 0);
      continue;
    }
    if (!has(parsed.minute, at.getMinutes())) {
      at.setMinutes(at.getMinutes() + 1, 0, 0);
      continue;
    }
    runs.push(new Date(at));
    at.setMinutes(at.getMinutes() + 1, 0, 0);
  }
  return runs;
}

export type Scope = "user" | "system";

const LOG_DIRS: Record<Scope, string> = { user: "$HOME/.server-panel-cron", system: "/var/log/server-panel-cron" };

/** Run limits kept inside the log wrapper: a time limit in seconds (0 = none),
 * and a lock so a run is skipped while the previous one is still going. */
export type RunGuard = { timeout: number; lock: boolean };

/** The exit code `timeout` returns when it stops a run. */
export const TIMEOUT_EXIT = 124;

/** Wraps a command so each run is logged with its start, exit code and end;
 * the log keeps its last ~3000 lines. A locked task logs "==sp skip" instead
 * of starting a second copy; a time limit stops the run with exit 124. */
export function wrapCommand(name: string, scope: Scope, command: string, guard: RunGuard = { timeout: 0, lock: false }) {
  const inner = guard.timeout > 0 ? `timeout -k 10 ${Math.floor(guard.timeout)} sh -c '${command.trim().replace(/'/g, `'\\''`)}'` : command.trim();
  const lock = guard.lock ? `exec 9>"$D/${name}.lock"; ! command -v flock >/dev/null || flock -n 9 || { echo "==sp skip $(date +%Y-%m-%dT%H:%M:%S)" >> "$f"; exit 0; }; ` : "";
  return `D="${LOG_DIRS[scope]}"; mkdir -p "$D"; f="$D/${name}.log"; ${lock}{ echo "==sp start $(date +%Y-%m-%dT%H:%M:%S)"; ( ${inner} ); echo "==sp exit $? $(date +%Y-%m-%dT%H:%M:%S)"; } >> "$f" 2>&1; [ "$(wc -l < "$f")" -le 5000 ] || { tail -n 3000 "$f" > "$f.t" && mv "$f.t" "$f"; }`;
}

const WRAPPED = /^D="(?:\$HOME\/\.server-panel-cron|\/var\/log\/server-panel-cron)"; mkdir -p "\$D"; f="\$D\/[A-Za-z0-9_.@:-]+\.log"; (exec 9>"\$D\/[A-Za-z0-9_.@:-]+\.lock"; .*?exit 0; \}; )?\{ echo "==sp start \$\(date \+%Y-%m-%dT%H:%M:%S\)"; \( (.*) \); echo "==sp exit \$\? \$\(date \+%Y-%m-%dT%H:%M:%S\)"; \} >> "\$f" 2>&1;/;
const LIMITED = /^timeout -k 10 (\d+) sh -c '(.*)'$/;

/** The user's command inside a wrapper, whether it was wrapped, and its run limits. */
export function unwrapCommand(command: string): { command: string; logged: boolean } & RunGuard {
  const match = WRAPPED.exec(command);
  if (!match) return { command, logged: false, timeout: 0, lock: false };
  const limited = LIMITED.exec(match[2]);
  return limited
    ? { command: limited[2].replace(/'\\''/g, "'"), logged: true, timeout: Number(limited[1]), lock: Boolean(match[1]) }
    : { command: match[2], logged: true, timeout: 0, lock: Boolean(match[1]) };
}

/** One run read from the "==sp" markers of a task log. */
export type CronRun = { started: string; finished?: string; exitCode?: number; skipped?: boolean; seconds?: number };

/** Success rate and duration figures over finished runs. */
export function runStats(runs: CronRun[]) {
  const finished = runs.filter((run) => run.exitCode !== undefined);
  const ok = finished.filter((run) => run.exitCode === 0).length;
  const durations = finished.map((run) => run.seconds ?? 0).sort((a, b) => a - b);
  const pick = (ratio: number) => (durations.length ? durations[Math.min(durations.length - 1, Math.floor(durations.length * ratio))] : 0);
  return { total: finished.length, ok, failed: finished.length - ok, skipped: runs.filter((run) => run.skipped).length, timedOut: finished.filter((run) => run.exitCode === TIMEOUT_EXIT).length, rate: finished.length ? ok / finished.length : 0, median: pick(0.5), p95: pick(0.95), longest: durations[durations.length - 1] ?? 0 };
}

export type CronTask = { name: string; schedule: string; command: string; enabled: boolean };

/** Parses `grep -H '' /etc/cron.d/server-panel-*` output (system scope). */
export function parseSystemCron(output: string): CronTask[] {
  const tasks: CronTask[] = [];
  for (const raw of output.split("\n")) {
    const match = /^\/etc\/cron\.d\/server-panel-[^:]+?(\.disabled)?:(\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+\S+\s+(.*?)\s+# panel:([A-Za-z0-9_.@:-]+)\s*$/.exec(raw.trimEnd());
    if (match) tasks.push({ name: match[4], schedule: match[2], command: match[3].replace(/\\%/g, "%"), enabled: !match[1] });
  }
  return tasks;
}

/** A cron line the panel did not create. */
export type ExternalCron = { schedule: string; command: string; raw: string; user?: string; file?: string; adoptable: boolean };

const numericSchedule = (schedule: string) => schedule.split(/\s+/).length === 5 && schedule.split(/\s+/).every((field) => /^[0-9*/,-]+$/.test(field));

function splitCronLine(line: string, withUser: boolean): { schedule: string; user?: string; command: string } | undefined {
  const trimmed = line.trim();
  if (!trimmed || trimmed.startsWith("#") || /^[A-Za-z_][A-Za-z0-9_]*\s*=/.test(trimmed)) return undefined;
  const parts = trimmed.split(/\s+/);
  const scheduleLength = parts[0].startsWith("@") ? 1 : 5;
  const minimum = scheduleLength + (withUser ? 2 : 1);
  if (parts.length < minimum) return undefined;
  const schedule = parts.slice(0, scheduleLength).join(" ");
  const user = withUser ? parts[scheduleLength] : undefined;
  // Keep the command's own spacing: cut the leading fields off the line.
  let rest = trimmed;
  for (let index = 0; index < scheduleLength + (withUser ? 1 : 0); index += 1) rest = rest.replace(/^\S+\s+/, "");
  return { schedule, user, command: rest.replace(/\%/g, "%") };
}

/** Active lines of the account's crontab that carry no panel tag. */
export function parseExternalCron(lines: string[]): ExternalCron[] {
  return lines.flatMap((raw) => {
    const parsed = splitCronLine(raw, false);
    return parsed ? [{ ...parsed, raw, adoptable: numericSchedule(parsed.schedule) && !/[\r\n]/.test(parsed.command) }] : [];
  });
}

/** Entries of /etc/crontab and /etc/cron.d files the panel does not manage (read-only). */
export function parseSystemExternalCron(output: string): ExternalCron[] {
  return output.split("\n").flatMap((raw) => {
    const match = /^(\/etc\/(?:crontab|cron\.d\/[^:]+)):(.*)$/.exec(raw.trimEnd());
    if (!match || /\/etc\/cron\.d\/server-panel-/.test(match[1])) return [];
    const parsed = splitCronLine(match[2], true);
    return parsed ? [{ ...parsed, raw: match[2], file: match[1], adoptable: false }] : [];
  });
}

/** A free panel task name derived from the command, e.g. "backup-sh". */
export function adoptName(command: string, taken: string[]): string {
  const first = command.trim().split(/\s+/)[0] || "task";
  const base = (first.split("/").pop() || "task").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40) || "task";
  let name = base;
  for (let index = 2; taken.includes(name); index += 1) name = `${base}-${index}`;
  return name;
}
