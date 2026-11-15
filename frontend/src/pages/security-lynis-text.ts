// Lynis warnings in the reader's language. The fix list showed Lynis's
// English in the Chinese page ("All jails in Fail2ban are disabled"; found in
// acceptance, r390). Known warnings are put into words; the raw text stays in
// the detail, and unknown ones show as they came.
import { LYNIS_TITLE_PREFIX as PREFIX } from "@/i18n/pages/lynis-text";

const KNOWN: Array<[RegExp, string]> = [
  [/^All jails in Fail2ban are disabled/i, "lynisText.fail2banJails"],
  [/^Found some information disclosure in SMTP banner/i, "lynisText.smtpBanner"],
  [/^Found one or more vulnerable packages/i, "lynisText.vulnerablePackages"],
  [/^Reboot of system is most likely needed/i, "lynisText.reboot"],
  [/^iptables module\(s\) loaded, but no rules active/i, "lynisText.iptablesNoRules"],
  [/^Couldn't find 2 responsive nameservers/i, "lynisText.nameservers"],
  [/^Found promiscuous interface/i, "lynisText.promiscuous"],
];

/** A security event's title; a known Lynis warning is put into words. */
export function securityEventTitle(event: { rule?: string; title: string }, t: (key: string, values?: Record<string, string>) => string) {
  if (!String(event.rule || "").startsWith("lynis.") || !event.title.startsWith(PREFIX)) return event.title;
  const raw = event.title.slice(PREFIX.length);
  const known = KNOWN.find(([pattern]) => pattern.test(raw));
  return t("lynisText.prefix", { text: known ? t(known[1]) : raw });
}
