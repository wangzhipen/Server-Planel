// Spots an error in the last lines of terminal output, in the browser only
// (plan I8): the sidebar then offers to ask the assistant. Nothing is sent
// until the user asks.

const PATTERNS = [
  /command not found/i,
  /no such file or directory/i,
  /permission denied/i,
  /\b(?:error|fatal|failed|failure|panic|traceback|exception|segmentation fault)\b[:!]?/i,
  /\bE:\s/,
  /cannot\s+\w+/i,
  /unable to\s+\w+/i,
  /exit (?:status|code) [1-9]/i,
  /\bnot (?:running|found|permitted)\b/i,
  /错误|失败|拒绝访问|没有那个文件|未找到命令|权限不够/,
];

// Lines that only mention errors without being one.
const QUIET = [/\b0 errors?\b/i, /errors?:\s*0\b/i, /\bno errors?\b/i, /--?\w*error\w*/i];

/** The last line of the output's tail that reads as an error, if any. */
export function lastErrorLine(output: string, lines = 12): string | undefined {
  const tail = output.split(/\r?\n/).map((line) => line.trimEnd()).filter(Boolean).slice(-lines);
  for (let index = tail.length - 1; index >= 0; index--) {
    const line = tail[index];
    if (QUIET.some((pattern) => pattern.test(line))) continue;
    if (PATTERNS.some((pattern) => pattern.test(line))) return line.length > 200 ? `${line.slice(0, 200)}…` : line;
  }
  return undefined;
}
