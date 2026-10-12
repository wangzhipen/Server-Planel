
import { localize } from "@/i18n";export const MAX_TEXT_BYTES = 256 * 1024;
export function fileNameError(name: string) {
  if (!name.trim()) return localize("请输入名称", "Enter a name");
  if (name !== name.trim()) return localize("名称首尾不能有空格", "The name cannot start or end with spaces");
  if (name === "." || name === ".." || /[\\/\x00-\x1f]/.test(name)) return localize("名称不能包含路径分隔符、控制字符或 . / ..", "The name cannot contain path separators, control characters, or be . / ..");
  if (new TextEncoder().encode(name).length > 255) return localize("名称超过 255 字节", "The name exceeds 255 bytes");
  return "";
}
export function textReadError(content: unknown, size: number | undefined, eof: unknown) {
  if (typeof content !== "string") return localize("读取响应不是文本", "The response is not text");
  if (content.includes("\0")) return localize("该文件包含二进制数据，请下载后查看", "This file contains binary data; download it to view");
  if (content.includes("\uFFFD")) return localize("响应包含替换字符，无法确认原始编码；请下载后查看，不会覆盖原文件", "The response contains replacement characters, so the original encoding is unknown; download it to view. The original file will not be overwritten");
  if (size !== undefined && size > MAX_TEXT_BYTES || eof === false) return localize("文件超过完整文本编辑范围（256 KiB），请下载后编辑；不会保存截断内容", "The file exceeds the full-text editing limit (256 KiB); download it to edit. Truncated content is never saved");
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
