import { storedLanguage } from "@/i18n";
import { currentPreferences } from "@/lib/preferences";

export function formatNumber(value: unknown, digits = 0) {
  if (value === null || value === undefined || value === "") return "—";
  const number = Number(value);
  if (!Number.isFinite(number)) return "—";
  return new Intl.NumberFormat(undefined, { maximumFractionDigits: digits, minimumFractionDigits: digits }).format(number);
}

export function formatPercent(value: unknown, digits = 1) {
  if (value === null || value === undefined || value === "") return "—";
  const number = Number(value);
  if (!Number.isFinite(number)) return "—";
  return `${formatNumber(number, digits)}%`;
}

export function formatBytes(value: unknown) {
  if (value === null || value === undefined || value === "") return "—";
  const number = Number(value);
  if (!Number.isFinite(number) || number < 0) return "—";
  if (number < 1024) return `${formatNumber(number, 0)} B`;
  const units = ["KB", "MB", "GB", "TB", "PB"];
  let size = number;
  let index = -1;
  do { size /= 1024; index += 1; } while (size >= 1024 && index < units.length - 1);
  const digits = size >= 100 ? 0 : size >= 10 ? 1 : 2;
  const formatted = new Intl.NumberFormat(undefined, { maximumFractionDigits: digits }).format(size);
  return `${formatted} ${units[index]}`;
}

export function formatRate(value: unknown) {
  if (value === null || value === undefined || value === "") return "—";
  const number = Number(value);
  if (!Number.isFinite(number) || number < 0) return "—";
  return `${formatBytes(number)}/s`;
}

export function formatDuration(seconds: unknown) {
  const number = Number(seconds);
  if (!Number.isFinite(number) || number < 0) return "—";
  const whole = Math.round(number);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const remaining = whole % 60;
  return hours ? `${hours}h ${minutes}m` : minutes ? `${minutes}m ${remaining}s` : `${remaining}s`;
}

// uiLocale is the locale for dates: the panel's language, not the browser's.
export function uiLocale() {
  return storedLanguage();
}

export function formatTimestamp(value: unknown) {
  if (!value) return "—";
  const date = new Date(String(value));
  if (Number.isNaN(date.getTime())) return "—";
  // Settings → General: 12/24-hour clock and seconds.
  const { hour12, showSeconds } = currentPreferences();
  return new Intl.DateTimeFormat(uiLocale(), { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: showSeconds ? "2-digit" : undefined, hour12 }).format(date);
}

export function validateNumberInput(value: string, bounds: { min?: number; max?: number; nullable?: boolean } = {}) {
  if (value.trim() === "") return bounds.nullable ? { valid: true, value: undefined } : { valid: false, value: undefined };
  const number = Number(value);
  const valid = Number.isFinite(number) && (bounds.min === undefined || number >= bounds.min) && (bounds.max === undefined || number <= bounds.max);
  return { valid, value: valid ? number : undefined };
}
