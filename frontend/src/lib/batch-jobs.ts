/** Helpers for multi-host runs: script placeholders and comparing results. */

const PLACEHOLDER = /\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}/g;

/** The distinct {{name}} placeholders of a command, in order (as the server finds them). */
export function placeholders(body: string) {
  const names: string[] = [];
  for (const match of body.matchAll(PLACEHOLDER)) {
    if (!names.includes(match[1])) names.push(match[1]);
  }
  return names;
}

/** Placeholders still without a usable value; the server refuses multi-line ones too. */
export function missingParams(body: string, values: Record<string, string>) {
  return placeholders(body).filter((name) => !(values[name] || "").trim() || /[\r\n]/.test(values[name] || ""));
}

/** The command as it will run, for the preview. */
export function renderCommand(body: string, values: Record<string, string>) {
  return body.replace(PLACEHOLDER, (whole, name: string) => (values[name] || "").trim() ? values[name] : whole);
}

/** Hosts in one wave at a time: 0 runs them all together. */
export function waveCount(hosts: number, waveSize: number) {
  if (hosts <= 0) return 0;
  return waveSize <= 0 || waveSize >= hosts ? 1 : Math.ceil(hosts / waveSize);
}

type Finished = { hostId: string; hostName: string; state: string; exitCode: number; output?: string; error?: string };

export type OutputGroup = { key: string; state: string; exitCode: number; output: string; hosts: { hostId: string; hostName: string }[] };

/** Output with line-end spaces and blank edges removed, so trivially different outputs match. */
export function normalizeOutput(output: string) {
  return output.replace(/\r\n/g, "\n").split("\n").map((line) => line.replace(/\s+$/, "")).join("\n").trim();
}

/** Finished hosts grouped by identical outcome (state, exit code, output), largest group first. */
export function groupResults(results: Finished[]) {
  const groups = new Map<string, OutputGroup>();
  for (const item of results) {
    if (item.state !== "success" && item.state !== "failed") continue;
    const output = normalizeOutput([item.error || "", item.output || ""].filter(Boolean).join("\n"));
    const key = `${item.state}\u0000${item.exitCode}\u0000${output}`;
    const group = groups.get(key) || { key, state: item.state, exitCode: item.exitCode, output, hosts: [] };
    group.hosts.push({ hostId: item.hostId, hostName: item.hostName });
    groups.set(key, group);
  }
  return [...groups.values()].sort((a, b) => b.hosts.length - a.hosts.length || (a.state === b.state ? 0 : a.state === "success" ? -1 : 1));
}

/** Library scripts offered on a host: those without tags, or sharing one of its tags. */
export function scriptsForHost<T extends { hostTags?: string[] }>(scripts: T[], hostTagIds: string[]) {
  return scripts.filter((script) => !script.hostTags?.length || script.hostTags.some((tag) => hostTagIds.includes(tag)));
}
