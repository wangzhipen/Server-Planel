/**
 * Terminal safety helpers: spotting high-risk commands before Enter sends
 * them, and spotting Zmodem (rz/sz) transfers in the output.
 */

type Rule = { pattern: RegExp; zh: string; en: string };

// A command word starts the line, follows a prompt ("# ", "$ ", "> ", "% "),
// or follows ; & | ` $( — optionally after sudo and its options.
const start = String.raw`(?:^|[#$>%]\s+|[;&|\`(]\s*|\$\(\s*)(?:sudo\s+(?:-\S+\s+)*)?`;

const rules: Rule[] = [
  { pattern: new RegExp(start + String.raw`rm\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*[rR][a-zA-Z]*\s+(?:-[a-zA-Z-]+\s+)*(?:--no-preserve-root\s+)?(?:/|/\*|~/?|\$HOME/?|/(?:etc|usr|var|boot|bin|lib|lib64|sbin|home|root|opt)/?)(?:\s|$)`), zh: "递归删除根目录、家目录或系统目录", en: "recursively deletes the root, home or a system directory" },
  { pattern: /--no-preserve-root/, zh: "关闭了根目录保护", en: "turns off root protection" },
  { pattern: new RegExp(start + String.raw`mkfs(?:\.\w+)?\s`), zh: "格式化磁盘分区", en: "formats a partition" },
  { pattern: new RegExp(start + String.raw`dd\s[^\n]*\bof=/dev/(?:sd|hd|vd|xvd|nvme|mmcblk|disk|md|dm-|mapper/)`), zh: "直接写入磁盘设备", en: "writes straight to a disk device" },
  { pattern: />\s*\/dev\/(?:sd|hd|vd|xvd|nvme|mmcblk)[a-z0-9]*(?:\s|$)/, zh: "覆盖磁盘设备", en: "overwrites a disk device" },
  { pattern: new RegExp(start + String.raw`(?:wipefs|shred)\s[^\n]*/dev/`), zh: "擦除磁盘", en: "wipes a disk" },
  { pattern: new RegExp(start + String.raw`(?:fdisk|parted|sgdisk)\s[^\n]*/dev/`), zh: "修改磁盘分区表", en: "changes a partition table" },
  { pattern: new RegExp(start + String.raw`(?:reboot|poweroff|halt)(?:\s|$)`), zh: "重启或关闭主机", en: "reboots or powers off the host" },
  { pattern: new RegExp(start + String.raw`shutdown(?:\s|$)`), zh: "关闭主机", en: "shuts the host down" },
  { pattern: new RegExp(start + String.raw`init\s+[06](?:\s|$)`), zh: "重启或关闭主机", en: "reboots or powers off the host" },
  { pattern: new RegExp(start + String.raw`systemctl\s+(?:\S+\s+)*(?:reboot|poweroff|halt|kexec)(?:\s|$)`), zh: "重启或关闭主机", en: "reboots or powers off the host" },
  { pattern: /:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;\s*:/, zh: "fork 炸弹，会耗尽系统资源", en: "a fork bomb that exhausts the system" },
  { pattern: new RegExp(start + String.raw`(?:chmod|chown|chgrp)\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*R[a-zA-Z]*\s+\S+\s+/(?:\s|$)`), zh: "递归修改整个根目录的权限或属主", en: "recursively changes permissions or owners of the whole root" },
  { pattern: new RegExp(start + String.raw`(?:iptables|ip6tables)\s+(?:-t\s+\w+\s+)?-F(?:\s|$)`), zh: "清空防火墙规则", en: "flushes the firewall rules" },
  { pattern: /\bdrop\s+(?:database|schema)\b/i, zh: "删除整个数据库", en: "drops a whole database" },
  { pattern: new RegExp(start + String.raw`(?:Stop-Computer|Restart-Computer|Format-Volume|Clear-Disk)\b`, "i"), zh: "关机、重启或格式化（Windows）", en: "shuts down, restarts or formats (Windows)" },
];

export type Risk = { zh: string; en: string };

/** Why a command line is high-risk, or null. */
export function riskOf(line: string): Risk | null {
  const text = line.replace(/\s+/g, " ").trim();
  if (!text) return null;
  for (const rule of rules) {
    if (rule.pattern.test(text)) return { zh: rule.zh, en: rule.en };
  }
  return null;
}

/** The first high-risk line of pasted or typed text, with its reason. */
export function riskInText(text: string): { line: string; risk: Risk } | null {
  for (const line of text.split(/\r\n|\r|\n/)) {
    const risk = riskOf(line);
    if (risk) return { line: line.trim(), risk };
  }
  return null;
}

/** Does this input submit a line (Enter, or a paste with line breaks)? */
export function submitsLine(data: string) {
  return /[\r\n]/.test(data);
}

// Zmodem headers: "rz" waits for us to send (ZRINIT), "sz" offers a file (ZRQINIT).
const ZRINIT = "**\x18B01";
const ZRQINIT = "**\x18B00";

/** "upload" when the host runs rz, "download" when it runs sz. */
export function zmodemStart(output: string): "upload" | "download" | null {
  if (output.includes(ZRINIT)) return "upload";
  if (output.includes(ZRQINIT)) return "download";
  return null;
}

/** Bytes that make rz/sz give up: five CANs, then backspaces over them. */
export const ZMODEM_CANCEL = "\x18\x18\x18\x18\x18\x08\x08\x08\x08\x08";

/** File names given to `sz` on a command line, quotes removed. */
export function szFiles(line: string) {
  const match = /(?:^|[\s;&|])(?:sudo\s+)?sz\s+(.+)$/.exec(line.trim());
  if (!match) return [];
  const words = match[1].match(/"[^"]*"|'[^']*'|\S+/g) || [];
  return words.map((word) => word.replace(/^["']|["']$/g, "")).filter((word) => word && !word.startsWith("-"));
}

/** An sz file as an absolute path, given the shell's directory ("" when unknown). */
export function resolveRemotePath(dir: string, file: string) {
  if (file.startsWith("/")) return file;
  if (!dir.startsWith("/")) return "";
  const parts = `${dir}/${file}`.split("/");
  const out: string[] = [];
  for (const part of parts) {
    if (!part || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return `/${out.join("/")}`;
}
