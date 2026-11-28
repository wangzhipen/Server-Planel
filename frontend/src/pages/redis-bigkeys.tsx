import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useRef, useState } from "react";
import { Loader2, Play, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { Input } from "@/components/ui/input";

export type BigKey = { name: string; type: string; length: number; bytes: number };
type TypeTotal = { keys: number; bytes: number };
type Page = { cursor: string; scanned: number; keys: BigKey[]; types: Record<string, TypeTotal> };

const KEEP = 100;
/** Steps per run; at 500 keys a step that is 100 000 keys before asking to go on. */
const STEPS_PER_RUN = 200;

/** Merges a step into the running top list, biggest first. */
export function mergeBigKeys(current: BigKey[], next: BigKey[], keep = KEEP): BigKey[] {
  const byName = new Map(current.map((key) => [key.name, key]));
  for (const key of next) byName.set(key.name, key);
  return [...byName.values()].sort((a, b) => b.bytes - a.bytes || b.length - a.length).slice(0, keep);
}

/** Walks the whole keyspace a step at a time and keeps the biggest keys. */
export function RedisBigKeys({ call, scopeKey, onOpen }: { call: <T>(action: string, extra?: Record<string, unknown>) => Promise<T>; scopeKey: string; onOpen: (name: string) => void }) {
  const { t, tx } = useI18n();
  const [pattern, setPattern] = useState("*");
  const [keys, setKeys] = useState<BigKey[]>([]);
  const [types, setTypes] = useState<Record<string, TypeTotal>>({});
  const [scanned, setScanned] = useState(0);
  const [cursor, setCursor] = useState("0");
  const [running, setRunning] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState("");
  const run = useRef(0);

  useEffect(() => {
    run.current++;
    setKeys([]); setTypes({}); setScanned(0); setCursor("0"); setRunning(false); setDone(false); setError("");
  }, [scopeKey]);
  useEffect(() => () => { run.current++; }, []);

  async function start(fresh: boolean) {
    const id = ++run.current;
    let next = fresh ? "0" : cursor;
    if (fresh) { setKeys([]); setTypes({}); setScanned(0); setDone(false); }
    setRunning(true);
    setError("");
    try {
      for (let step = 0; step < STEPS_PER_RUN; step++) {
        const page = await call<Page>("bigkeys", { cursor: next, pattern: pattern.trim() || "*", count: 500 });
        if (id !== run.current) return;
        setKeys((current) => mergeBigKeys(current, page.keys || []));
        setTypes((current) => {
          const merged = { ...current };
          for (const [type, total] of Object.entries(page.types || {})) {
            merged[type] = { keys: (merged[type]?.keys || 0) + total.keys, bytes: (merged[type]?.bytes || 0) + total.bytes };
          }
          return merged;
        });
        setScanned((current) => current + (page.scanned || 0));
        next = page.cursor;
        setCursor(next);
        if (next === "0") { setDone(true); break; }
      }
    } catch (failure) {
      if (id === run.current) setError(errorMessage(failure, t));
    } finally {
      if (id === run.current) setRunning(false);
    }
  }

  const typeRows = Object.entries(types).sort((a, b) => b[1].bytes - a[1].bytes);
  const totalBytes = typeRows.reduce((sum, [, total]) => sum + total.bytes, 0);
  const paused = !running && !done && cursor !== "0";

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Input value={pattern} onChange={(event) => setPattern(event.target.value)} disabled={running} className="h-8 w-48 rounded-md border bg-background px-2 font-mono text-xs" aria-label={tx("键名匹配", "Key pattern")} placeholder="user:*" />
        {running
          ? <Button size="sm" variant="outline" onClick={() => { run.current++; setRunning(false); }}><Square className="h-4 w-4" />{tx("停止", "Stop")}</Button>
          : <Button size="sm" onClick={() => void start(true)}><Play className="h-4 w-4" />{tx("开始扫描", "Scan")}</Button>}
        {paused && <Button size="sm" variant="outline" onClick={() => void start(false)}>{tx("继续扫描", "Continue")}</Button>}
        <span className="text-xs text-muted-foreground">
          {running && <Loader2 className="mr-1 inline h-3.5 w-3.5 animate-spin" />}
          {tx("已扫描 {n} 个键", "{n} keys scanned", { n: scanned.toLocaleString() })}{done ? tx("，已完成", ", done") : ""}
        </span>
      </div>
      <p className="text-xs text-muted-foreground">{tx("每次取 500 个键，用 MEMORY USAGE 估算占用（Redis 4 以上），对线上影响很小；键很多时可以随时停止。", "500 keys a step, sized with MEMORY USAGE (Redis 4+); light on a live server, and you can stop at any time.")}</p>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      {typeRows.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {typeRows.map(([type, total]) => (
            <div key={type} className="rounded-lg border px-3 py-2 text-xs">
              <div className="font-medium">{type}</div>
              <div className="text-muted-foreground">{tx("{n} 个", "{n} keys", { n: total.keys.toLocaleString() })} · {formatBytes(total.bytes)}{totalBytes ? ` · ${Math.round((total.bytes / totalBytes) * 100)}%` : ""}</div>
            </div>
          ))}
        </div>
      )}
      {keys.length > 0 && (
        <div className="overflow-x-auto">
          <Table dense>
            <TableHeader><TableRow><TableHead>{tx("键", "Key")}</TableHead><TableHead>{tx("类型", "Type")}</TableHead><TableHead className="text-right">{tx("长度 / 成员", "Length / members")}</TableHead><TableHead className="text-right">{tx("占用", "Memory")}</TableHead></TableRow></TableHeader>
            <TableBody>
              {keys.map((key) => (
                <TableRow key={key.name} className="cursor-pointer" onClick={() => onOpen(key.name)} title={tx("打开这个键", "Open this key")}>
                  <TableCell className="max-w-md truncate font-mono">{key.name}</TableCell>
                  <TableCell>{key.type}</TableCell>
                  <TableCell className="text-right font-mono">{key.length.toLocaleString()}</TableCell>
                  <TableCell className="text-right font-mono">{key.bytes ? formatBytes(key.bytes) : "—"}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {!running && scanned > 0 && keys.length === 0 && <p className="text-sm text-muted-foreground">{tx("没有匹配的键", "No matching keys")}</p>}
    </div>
  );
}
