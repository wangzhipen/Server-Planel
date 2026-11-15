// Scheduled jobs (cron): parsing the list and checking expressions.
import { createInlineTranslator } from "@/i18n";
export type CronEntry = { name: string; schedule: string; command: string; enabled: boolean };

/** Splits `crontab -l` output into panel-managed tasks (tagged
 * "# panel:<name>", optionally disabled) and every other line. */
export function parseCronList(output: string) {
  const tasks: CronEntry[] = [];
  const other: string[] = [];
  for (const raw of output.split("\n")) {
    const line = raw.trimEnd();
    if (!line.trim()) continue;
    const match = /^(#\s)?(\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+(.*?)\s+# panel:([A-Za-z0-9_.@:-]+)( disabled)?$/.exec(line);
    if (match) {
      tasks.push({ name: match[4], schedule: match[2], command: match[3].replace(/\\%/g, "%"), enabled: !match[1] && !match[5] });
    } else {
      other.push(line);
    }
  }
  return { tasks, other };
}

export function cronExpressionValid(value: string) {
  const fields = value.trim().split(/\s+/);
  return (
    fields.length === 5 &&
    fields.every((field) => /^[0-9A-Za-z*/?,\-]+$/.test(field))
  );
}

export function cronSummary(
  value: string,
  language: "zh-CN" | "en-US" = "zh-CN",
) {
  const tx = createInlineTranslator(language);
  const fields = value.trim().split(/\s+/);
  if (!cronExpressionValid(value)) return tx("无法解析，仍可编辑", "Cannot parse; you can still edit it");
  if (fields[0] === "0" && /^\d{1,2}$/.test(fields[1]) && fields[2] === "*" && fields[3] === "*" && fields[4] === "*")
    return tx("每天 {time}", "Daily at {time}", { time: `${fields[1].padStart(2, "0")}:00` });
  if (fields.every((field) => field === "*")) return tx("每分钟", "Every minute");
  return tx("Cron：{value}", "Cron: {value}", { value });
}
