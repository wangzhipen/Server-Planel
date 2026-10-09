export const MAX_TEXT_BYTES = 256 * 1024;
export function fileNameError(name: string) {
  if (!name.trim()) return "请输入名称";
  if (name !== name.trim()) return "名称首尾不能有空格";
  if (name === "." || name === ".." || /[\\/\x00-\x1f]/.test(name)) return "名称不能包含路径分隔符、控制字符或 . / ..";
  if (new TextEncoder().encode(name).length > 255) return "名称超过 255 字节";
  return "";
}
export function textReadError(content: unknown, size: number | undefined, eof: unknown) {
  if (typeof content !== "string") return "读取响应不是文本";
  if (content.includes("\0")) return "该文件包含二进制数据，请下载后查看";
  if (content.includes("\uFFFD")) return "响应包含替换字符，无法确认原始编码；请下载后查看，不会覆盖原文件";
  if (size !== undefined && size > MAX_TEXT_BYTES || eof === false) return "文件超过完整文本编辑范围（256 KiB），请下载后编辑；不会保存截断内容";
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
