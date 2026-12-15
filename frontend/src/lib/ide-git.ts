// Source control in the code editor: the project's git status as the server
// reports it, and what the tree and the changes list show for it.

export type GitFileStatus = "modified" | "added" | "deleted" | "renamed" | "untracked" | "conflict";
export type GitFile = { path: string; index: string; work: string; status: GitFileStatus };
export type GitStatus = {
  git: boolean;
  repo: boolean;
  branch?: string;
  head?: string;
  upstream?: string;
  ahead?: number;
  behind?: number;
  identity?: boolean;
  files: GitFile[];
  truncated?: boolean;
  /** A merge, rebase or cherry-pick that stopped on conflicts. */
  operation?: "merge" | "rebase" | "cherry-pick";
  /** How many sets of changes are stashed. */
  stashes?: number;
  /** Git is missing because this Windows computer has no Git for Windows. */
  windowsGit?: boolean;
};

/** The client's answer when Git for Windows is not installed. */
export function gitMissing(error: unknown): boolean {
  const text = error instanceof Error ? error.message : String(error ?? "");
  return /Git for Windows|git-scm\.com/i.test(text);
}
export type GitStash = { ref: string; when: string; message: string };
export type GitBranches = { current: string; local: string[]; remote: string[] };
export type GitMarks = { files: Map<string, GitFileStatus>; dirs: Map<string, GitFileStatus> };

const STATUSES: GitFileStatus[] = ["modified", "added", "deleted", "renamed", "untracked", "conflict"];
/** Which mark wins on a folder holding files in several states. */
const RANK: Record<GitFileStatus, number> = { conflict: 5, modified: 4, deleted: 3, renamed: 2, added: 1, untracked: 0 };

export function parseGitStatus(value: unknown): GitStatus {
  const item = (value && typeof value === "object" ? value : {}) as Record<string, unknown>;
  const files = Array.isArray(item.files) ? item.files : [];
  const number = (key: string) => (typeof item[key] === "number" ? (item[key] as number) : undefined);
  const text = (key: string) => (typeof item[key] === "string" ? (item[key] as string) : undefined);
  return {
    git: item.git !== false,
    repo: item.repo === true,
    windowsGit: item.windowsGit === true || undefined,
    branch: text("branch"),
    head: text("head"),
    upstream: text("upstream") || undefined,
    ahead: number("ahead"),
    behind: number("behind"),
    identity: typeof item.identity === "boolean" ? item.identity : undefined,
    truncated: item.truncated === true,
    operation: item.operation === "merge" || item.operation === "rebase" || item.operation === "cherry-pick" ? item.operation : undefined,
    stashes: number("stashes"),
    files: files.flatMap((raw) => {
      const file = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>;
      const path = typeof file.path === "string" ? file.path : "";
      const status = STATUSES.includes(file.status as GitFileStatus) ? (file.status as GitFileStatus) : "modified";
      return path ? [{ path, index: String(file.index || " "), work: String(file.work || " "), status }] : [];
    }),
  };
}

/** The files' marks, and each folder's mark from the files under it. */
export function gitMarks(files: GitFile[]): GitMarks {
  const marks: GitMarks = { files: new Map(), dirs: new Map() };
  for (const file of files) {
    marks.files.set(file.path, file.status);
    const parts = file.path.split("/");
    for (let index = 1; index < parts.length; index++) {
      const dir = parts.slice(0, index).join("/");
      const current = marks.dirs.get(dir);
      if (!current || RANK[file.status] > RANK[current]) marks.dirs.set(dir, file.status);
    }
  }
  return marks;
}

/** The letter the tree and the list show, as in other editors. */
export const GIT_LETTER: Record<GitFileStatus, string> = { modified: "M", added: "A", deleted: "D", renamed: "R", untracked: "U", conflict: "!" };
export const GIT_TONE: Record<GitFileStatus, string> = {
  modified: "text-warning",
  added: "text-success",
  untracked: "text-success",
  deleted: "text-destructive",
  renamed: "text-primary",
  conflict: "text-destructive",
};

/** Whether a file has a version in HEAD that discarding would go back to. */
export const gitCanDiscard = (file: GitFile) => file.status !== "untracked" && file.index !== "A";

/** A branch name git would take: no spaces, no .., no special characters. */
export function validBranch(name: string): boolean {
  const value = name.trim();
  return Boolean(value) && !value.startsWith("-") && !value.startsWith("/") && !value.endsWith("/") && !value.endsWith(".lock") && !value.includes("..") && !/[\s~^:?*[\\]|@\{/.test(value) && !/[\x00-\x1f\x7f]/.test(value);
}
