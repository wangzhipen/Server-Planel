
import { localize } from "@/i18n";export const MAX_TEXT_BYTES = 256 * 1024;
import "@/i18n/pages/file-experience";
import { translate } from "@/i18n";
export function fileNameError(name: string) {
  if (!name.trim()) return translate("fileExperience.enterAName");
  if (name !== name.trim()) return translate("fileExperience.theNameCannotStart");
  if (name === "." || name === ".." || /[\\/\x00-\x1f]/.test(name)) return translate("fileExperience.theNameCannotContain");
  if (new TextEncoder().encode(name).length > 255) return translate("fileExperience.theNameExceeds255");
  return "";
}
export function textReadError(content: unknown, size: number | undefined, eof: unknown) {
  if (typeof content !== "string") return translate("fileExperience.theResponseIsNot");
  if (content.includes("\0")) return translate("fileExperience.thisFileContainsBinary");
  if (content.includes("\uFFFD")) return translate("fileExperience.theResponseContainsReplacement");
  if (size !== undefined && size > MAX_TEXT_BYTES || eof === false) return translate("fileExperience.theFileExceedsThe");
  return "";
}
export async function runFileBatch<T>(items: T[], execute: (item: T) => Promise<void>) {
  const results: { item: T; success: boolean; error?: string }[] = [];
  for (const item of items) {
    try { await execute(item); results.push({ item, success: true }); }
    catch (e) { results.push({ item, success: false, error: e instanceof Error ? e.message : String(e) }); }
  }
  return results;
}
