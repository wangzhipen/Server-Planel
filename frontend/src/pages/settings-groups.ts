// Settings sections grouped into three: what is yours, what runs the panel,
// and what it connects to. "members" is not a section any more: the Users
// page is in the side navigation, and /settings/members opens it.
import type { SettingsSection } from "./settings-page";

export type SettingsGroup = "mine" | "panel" | "integrations";

// runtime and agent open from Advanced and have no tab of their own.
export const SETTINGS_GROUPS: ReadonlyArray<{ key: SettingsGroup; sections: readonly SettingsSection[]; adminOnly?: readonly SettingsSection[]; inner?: readonly SettingsSection[] }> = [
  { key: "mine", sections: ["account", "general", "appearance", "terminal"] },
  { key: "panel", sections: ["system", "security", "advanced", "about"], adminOnly: ["system", "advanced"], inner: ["runtime", "agent"] },
  { key: "integrations", sections: ["notifications", "credentials", "ai"], adminOnly: ["ai"] },
];

/** The sections of a group this person can open. */
export function groupSections(group: SettingsGroup, isAdmin: boolean): SettingsSection[] {
  const entry = SETTINGS_GROUPS.find((item) => item.key === group);
  if (!entry) return [];
  return entry.sections.filter((section) => isAdmin || !entry.adminOnly?.includes(section));
}

/** The group a section belongs to; the old members section counts as mine. */
export function settingsGroupOf(section: SettingsSection): SettingsGroup {
  return SETTINGS_GROUPS.find((item) => item.sections.includes(section) || item.inner?.includes(section))?.key ?? "mine";
}
