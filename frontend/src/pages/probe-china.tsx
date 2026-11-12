import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { geoArea, geoContains, geoDistance, geoMercator, geoPath } from "d3-geo";
import type { Feature, FeatureCollection, Geometry } from "geojson";
import { CheckCircle2, ChevronDown, Crosshair, Gauge, History, Loader2, Play, RefreshCw, Save, Search, Server, Square, X, Zap } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { NodePicker, fmtMs, kindLabel, type Kind, type ProbeNode, type ProbeResult, type ProbeSpec } from "./probe-parts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

type GeoPoint = { lat: number; lon: number; place?: string };
type MapNode = { id: string; name: string; kind: string; online: boolean; geo?: GeoPoint };
type MapLink = { node: string; ok: boolean; skipped?: boolean; latencyMs: number; error?: string; at: string };
type MapCheck = { id: string; name: string; kind: string; target: string; state: string; enabled: boolean; links: MapLink[] };
type MapView = { nodes: MapNode[]; checks: MapCheck[] };
type Province = Feature<Geometry, { name: string; adcode?: number; center?: [number, number] }>;
// One answer as the view draws it: a node's latest result for a saved probe,
// or its answer to the test just run (public probes carry their own place).
type Answer = { key: string; nodeId: string; name: string; ok: boolean; skipped?: boolean; pending?: boolean; ms: number; error?: string; geo?: GeoPoint; province?: Province };
type Test = { spec: ProbeSpec; nodeIds: string[]; answers: Answer[]; pending: string[]; startedAt: number; finishedAt?: number };

const WIDTH = 640;
const HEIGHT = 480;
// The mainland fills the map; the South China Sea islands sit in the usual
// inset at the bottom right.
const MAINLAND: [number, number][] = [[73.5, 18.1], [135, 53.6]];
const INSET = { x: WIDTH - 104, y: HEIGHT - 144, width: 96, height: 136 };
const SOUTH_SEA: [number, number][] = [[107.5, 3.5], [122.5, 23.5]];
const KINDS: Array<{ kind: Kind; zh: string; en: string; placeholder: string }> = [
  { kind: "http", zh: "网站测速", en: "Website", placeholder: "https://www.example.com" },
  { kind: "ping", zh: "PING", en: "Ping", placeholder: "www.example.com / 1.2.3.4" },
  { kind: "tcp", zh: "TCP 端口", en: "TCP port", placeholder: "www.example.com" },
  { kind: "dns", zh: "DNS 解析", en: "DNS", placeholder: "www.example.com" },
  { kind: "ssl", zh: "SSL 证书", en: "Certificate", placeholder: "www.example.com" },
];

// The panel's regions of China, by the first two digits of the province code.
const REGIONS: Array<{ id: string; zh: string; en: string; codes: number[] }> = [
  { id: "east", zh: "华东地区", en: "East China", codes: [31, 32, 33, 34, 35, 36, 37] },
  { id: "south", zh: "华南地区", en: "South China", codes: [44, 45, 46] },
  { id: "central", zh: "华中地区", en: "Central China", codes: [41, 42, 43] },
  { id: "north", zh: "华北地区", en: "North China", codes: [11, 12, 13, 14, 15] },
  { id: "southwest", zh: "西南地区", en: "Southwest", codes: [50, 51, 52, 53, 54] },
  { id: "northwest", zh: "西北地区", en: "Northwest", codes: [61, 62, 63, 64, 65] },
  { id: "northeast", zh: "东北地区", en: "Northeast", codes: [21, 22, 23] },
  { id: "hmt", zh: "港澳台", en: "HK, Macau, Taiwan", codes: [71, 81, 82] },
];
const regionOf = (adcode?: number) => (adcode ? REGIONS.find((region) => region.codes.includes(Math.floor(adcode / 10000))) : undefined);

let chinaCache: Province[] | null = null;

// The provinces, wound the way d3 expects (a ring whose area covers most of
// the sphere is the wrong way round).
async function loadChina() {
  if (chinaCache) return chinaCache;
  const data = (await import("@/assets/geo/china-provinces.json")).default as unknown as FeatureCollection<Geometry, Province["properties"]>;
  chinaCache = data.features.map((feature) => {
    const geometry = feature.geometry;
    if ((geometry.type === "MultiPolygon" || geometry.type === "Polygon") && geoArea(feature) > 2 * Math.PI) {
      const flip = (rings: number[][][]) => rings.map((ring) => [...ring].reverse());
      const coordinates = geometry.type === "Polygon" ? flip(geometry.coordinates) : geometry.coordinates.map(flip);
      return { ...feature, geometry: { ...geometry, coordinates } as Geometry } as Province;
    }
    return feature as Province;
  });
  return chinaCache;
}

/** Shade for a latency: the faster, the deeper the green. */
function shade(ms: number) {
  if (ms < 60) return "hsl(142 64% 32%)";
  if (ms < 150) return "hsl(142 56% 42%)";
  if (ms < 400) return "hsl(142 46% 56%)";
  if (ms < 1000) return "hsl(38 92% 55%)";
  return "hsl(25 90% 52%)";
}
const FAIL = "hsl(var(--destructive))";
const PENDING = "hsl(var(--primary) / 0.35)";

// Small per-viewer conveniences: the last targets and the chosen nodes.
const HISTORY_KEY = "probe-quality-history";
const NODES_KEY = "probe-quality-nodes";
function readStored<T>(key: string, fallback: T): T {
  try {
    const value = window.localStorage.getItem(key);
    return value ? (JSON.parse(value) as T) : fallback;
  } catch {
    return fallback;
  }
}
function writeStored(key: string, value: unknown) {
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Storage off (private window): the view still works, it just forgets.
  }
}

/** What the user typed, as the target the kind expects. */
function cleanTarget(kind: Kind, raw: string) {
  const value = raw.trim();
  if (kind === "http") return /^https?:\/\//i.test(value) ? value : value ? `https://${value}` : "";
  return value.replace(/^[a-z]+:\/\//i, "").replace(/[/?#].*$/, "").replace(/:\d+$/, "");
}

/** ChinaQuality: test a site from every node at once, or look at a saved probe, drawn over China like a speed test. */
export function ChinaQuality({ tick, nodes: pickerNodes, onRefresh, onSave, onPlaceNodes }: { tick: number; nodes: ProbeNode[]; onRefresh: () => void; onSave: (spec: ProbeSpec, nodeIds: string[]) => void; onPlaceNodes?: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [china, setChina] = useState<Province[] | null>(chinaCache);
  const [data, setData] = useState<MapView | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  // What the view shows: the test just run, or a saved probe.
  const [source, setSource] = useState<string>("");
  const [kind, setKind] = useState<Kind>("http");
  const [input, setInput] = useState("");
  const [port, setPort] = useState(443);
  const [history, setHistory] = useState<Array<{ kind: Kind; target: string; port?: number }>>(() => readStored(HISTORY_KEY, []));
  const [chosen, setChosen] = useState<string[] | null>(() => readStored<string[] | null>(NODES_KEY, null));
  const [picking, setPicking] = useState(false);
  const [test, setTest] = useState<Test | null>(null);
  const [running, setRunning] = useState(false);
  const [rerunning, setRerunning] = useState(false);
  const [hover, setHover] = useState<{ province: Province; x: number; y: number } | null>(null);
  const [table, setTable] = useState<"regions" | "nodes" | "abroad">("regions");
  const abort = useRef<AbortController | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => { if (!china) void loadChina().then(setChina).catch(() => setError(tx("中国地图数据加载失败", "Could not load the map of China"))); }, [china, tx]);
  useEffect(() => () => abort.current?.abort(), []);
  const load = async () => {
    setLoading(true);
    try {
      const response = await v8Api.call<{ map: MapView }>("GET", "/api/v8/probe/map");
      setData(response.map);
      setError("");
    } catch (err) {
      setError(errorMessage(err, t));
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => { void load(); }, [tick]); // eslint-disable-line react-hooks/exhaustive-deps

  const mapNodes = useMemo(() => data?.nodes || [], [data]);
  const checks = useMemo(() => (data?.checks || []).filter((check) => check.enabled), [data]);
  // Every online node of the user's own, plus the public groups when they are on.
  const defaultNodes = useMemo(() => pickerNodes.filter((node) => node.online !== false).map((node) => node.id), [pickerNodes]);
  const nodeIds = useMemo(() => {
    const known = new Set(pickerNodes.map((node) => node.id));
    const list = (chosen || defaultNodes).filter((id) => known.has(id));
    return list.length ? list : defaultNodes;
  }, [chosen, defaultNodes, pickerNodes]);
  const showingTest = test && (source === "test" || !source);
  const check = showingTest ? undefined : checks.find((item) => item.id === source) || checks.find((item) => item.links.some((link) => !link.skipped)) || checks[0];

  const projection = useMemo(() => geoMercator().fitExtent([[10, 10], [WIDTH - 10, HEIGHT - 10]], { type: "MultiPoint", coordinates: MAINLAND }), []);
  const path = useMemo(() => geoPath(projection), [projection]);
  const insetPath = useMemo(() => geoPath(geoMercator().fitExtent([[INSET.x + 4, INSET.y + 4], [INSET.x + INSET.width - 4, INSET.y + INSET.height - 4]], { type: "MultiPoint", coordinates: SOUTH_SEA }).clipExtent([[INSET.x, INSET.y], [INSET.x + INSET.width, INSET.y + INSET.height]])), []);
  // A node on the coast can fall just outside the simplified outline: it
  // then belongs to the nearest province within about 150 km.
  const provinceAt = (geo?: GeoPoint) => {
    if (!geo || !china) return undefined;
    const point: [number, number] = [geo.lon, geo.lat];
    const land = china.filter((item) => item.geometry.type !== "MultiLineString");
    const inside = land.find((item) => geoContains(item, point));
    if (inside) return inside;
    let best: Province | undefined;
    let distance = 0.025;
    for (const item of land) {
      const center = item.properties.center;
      if (!center) continue;
      const away = geoDistance(point, center);
      if (away < distance) { best = item; distance = away; }
    }
    return best;
  };

  const answers: Answer[] = useMemo(() => {
    const place = (answer: Answer) => ({ ...answer, province: provinceAt(answer.geo) });
    if (showingTest && test) return test.answers.map(place);
    if (!check) return [];
    return check.links.map((link) => {
      const node = mapNodes.find((item) => item.id === link.node);
      return place({ key: link.node, nodeId: link.node, name: node?.name || link.node, ok: link.ok, skipped: link.skipped, ms: link.latencyMs, error: link.error, geo: node?.geo });
    });
  }, [showingTest, test, check, mapNodes, china]); // eslint-disable-line react-hooks/exhaustive-deps

  const done = answers.filter((answer) => !answer.pending && !answer.skipped);
  const ok = done.filter((answer) => answer.ok);
  const pending = answers.filter((answer) => answer.pending);
  const average = ok.length ? ok.reduce((sum, answer) => sum + answer.ms, 0) / ok.length : undefined;
  const fastest = ok.length ? ok.reduce((best, answer) => (answer.ms < best.ms ? answer : best)) : undefined;
  const successRate = done.length ? (ok.length / done.length) * 100 : undefined;
  const online = pickerNodes.filter((node) => node.online !== false && node.kind !== "public").length;

  const byProvince = useMemo(() => {
    const out = new Map<string, Answer[]>();
    for (const answer of answers) if (answer.province && !answer.skipped) out.set(answer.province.properties.name, [...(out.get(answer.province.properties.name) || []), answer]);
    return out;
  }, [answers]);
  const fill = (province: Province) => {
    const list = byProvince.get(province.properties.name);
    if (!list?.length) return "hsl(var(--muted))";
    const good = list.filter((answer) => answer.ok && !answer.pending);
    if (good.length) return shade(Math.min(...good.map((answer) => answer.ms)));
    return list.some((answer) => answer.pending) ? PENDING : FAIL;
  };
  const regionRows = REGIONS.map((region) => {
    const list = done.filter((answer) => regionOf(answer.province?.properties.adcode)?.id === region.id);
    const good = list.filter((answer) => answer.ok);
    const waiting = pending.some((answer) => regionOf(answer.province?.properties.adcode)?.id === region.id);
    return { region, count: list.length, waiting, failed: list.length - good.length, fastest: good.length ? Math.min(...good.map((answer) => answer.ms)) : undefined, average: good.length ? good.reduce((sum, answer) => sum + answer.ms, 0) / good.length : undefined };
  });
  const abroad = answers.filter((answer) => !answer.province);

  async function run(event?: FormEvent, again?: Test) {
    event?.preventDefault();
    const spec: ProbeSpec = again?.spec || { kind, target: cleanTarget(kind, input), ...(kind === "tcp" ? { port } : {}) };
    if (!spec.target) { inputRef.current?.focus(); return; }
    const ids = again?.nodeIds || nodeIds;
    if (!ids.length) { toast(tx("没有可用的节点", "No node to probe from"), tx("至少选一个在线节点", "Pick at least one online node")); return; }
    abort.current?.abort();
    const controller = new AbortController();
    abort.current = controller;
    // Own nodes answer one by one, so the map fills in as they do; the public
    // groups go in one request (they share one quota and one measurement).
    const own = ids.filter((id) => !id.startsWith("public:"));
    const shared = ids.filter((id) => id.startsWith("public:"));
    const nameOf = (id: string) => pickerNodes.find((node) => node.id === id)?.name || id;
    const geoOf = (id: string) => mapNodes.find((node) => node.id === id)?.geo;
    const placeholder = (id: string): Answer => ({ key: id, nodeId: id, name: nameOf(id), ok: false, pending: true, ms: 0, geo: geoOf(id) });
    setTest({ spec, nodeIds: ids, answers: ids.map(placeholder), pending: ids, startedAt: Date.now() });
    setSource("test");
    setRunning(true);
    if (!again) {
      const entry = { kind: spec.kind, target: spec.target, port: spec.port };
      const next = [entry, ...history.filter((item) => item.kind !== entry.kind || item.target !== entry.target)].slice(0, 6);
      setHistory(next);
      writeStored(HISTORY_KEY, next);
    }
    const settle = (ids: string[], results: ProbeResult[] | null, failure?: string) => {
      if (controller.signal.aborted) return;
      setTest((current) => {
        if (!current || abort.current !== controller) return current;
        const rest = current.answers.filter((answer) => !ids.includes(answer.nodeId));
        const fresh: Answer[] = results
          ? results.map((result, index) => ({ key: `${result.node}-${index}`, nodeId: ids.length === 1 ? ids[0] : result.node, name: result.nodeName || nameOf(result.node), ok: result.ok, skipped: result.skipped, ms: result.latencyMs, error: result.error, geo: (result as ProbeResult & { geo?: GeoPoint }).geo || geoOf(result.node) }))
          : ids.map((id) => ({ ...placeholder(id), pending: false, skipped: true, error: failure }));
        const left = current.pending.filter((id) => !ids.includes(id));
        return { ...current, answers: [...rest, ...fresh], pending: left, finishedAt: left.length ? undefined : Date.now() };
      });
    };
    const send = async (group: string[]) => {
      try {
        const response = await v8Api.runProbeTest({ spec, nodes: group }, { signal: controller.signal });
        settle(group, (response.results || []) as ProbeResult[]);
      } catch (err) {
        settle(group, null, errorMessage(err, t));
      }
    };
    await Promise.all([...own.map((id) => send([id])), ...(shared.length ? [send(shared)] : [])]);
    if (abort.current === controller) setRunning(false);
  }
  const stop = () => {
    abort.current?.abort();
    abort.current = null;
    setRunning(false);
    setTest((current) => current && { ...current, answers: current.answers.filter((answer) => !answer.pending), pending: [], finishedAt: Date.now() });
  };
  const rerunCheck = async () => {
    if (!check) return;
    setRerunning(true);
    try {
      await v8Api.runProbeCheck(check.id);
      await load();
      onRefresh();
    } catch (err) {
      toast(tx("检测失败", "Probe failed"), errorMessage(err, t));
    } finally {
      setRerunning(false);
    }
  };
  const pickNodes = (value: string[]) => { setChosen(value); writeStored(NODES_KEY, value); };

  const seconds = (ms?: number) => (ms === undefined ? "—" : `${(ms / 1000).toFixed(3)}s`);
  const subject = showingTest && test ? `${kindLabel(test.spec.kind, tx)} · ${test.spec.target}${test.spec.port ? `:${test.spec.port}` : ""}` : check ? `${kindLabel(check.kind as ProbeSpec["kind"], tx)} · ${check.target}` : "";
  const state = !answers.length ? "idle" : pending.length ? "running" : done.length && ok.length === done.length ? "ok" : done.length ? "failed" : "idle";
  const stats: Array<{ label: string; value: string; unit?: string; note: string; icon: typeof Gauge; tone?: string }> = [
    { label: tx("平均响应时间", "Average response"), value: average === undefined ? "—" : String(Math.round(average)), unit: average === undefined ? undefined : "ms", note: tx("多节点均值", "All nodes"), icon: Gauge },
    { label: tx("最快节点", "Fastest node"), value: fastest ? String(Math.round(fastest.ms)) : "—", unit: fastest ? "ms" : undefined, note: fastest?.name || tx("暂无", "None yet"), icon: Zap },
    { label: tx("成功率", "Success rate"), value: successRate === undefined ? "—" : successRate.toFixed(successRate === 100 || successRate === 0 ? 0 : 1), unit: successRate === undefined ? undefined : "%", note: done.length ? tx("{ok}/{n} 个节点成功", "{ok} of {n} nodes OK", { ok: ok.length, n: done.length }) : tx("暂无结果", "No results"), icon: CheckCircle2, tone: successRate !== undefined && successRate < 100 ? "text-destructive" : undefined },
    { label: tx("在线节点", "Nodes online"), value: String(online), note: answers.length ? tx("参与 {n} 个", "{n} took part", { n: answers.length }) : tx("我的节点", "Your nodes"), icon: Server },
  ];
  const progress = test && showingTest && test.nodeIds.length ? (test.nodeIds.length - test.pending.length) / test.nodeIds.length : 1;
  const current = KINDS.find((item) => item.kind === kind) || KINDS[0];

  return (
    <section className="overflow-hidden rounded-2xl border bg-card shadow-sm">
      {/* The test bar: what to probe and from where. */}
      <form onSubmit={(event) => void run(event)} className="space-y-3 border-b bg-gradient-to-br from-success/[0.08] via-success/[0.02] to-transparent px-4 py-4 sm:px-5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <div className="min-w-0 flex-1">
            <h2 className="text-lg font-semibold">{tx("网站访问质量", "Site reachability")}</h2>
            <p className="truncate text-xs text-muted-foreground">{subject || tx("输入网址或域名，从你的所有节点同时检测一次", "Enter a site or a domain to probe it from all your nodes at once")}</p>
          </div>
          {state !== "idle" && (
            <span role="status" className={cn("inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs", state === "ok" ? "bg-success/10 text-success" : state === "failed" ? "bg-destructive/10 text-destructive" : "bg-primary/10 text-primary")}>
              {state === "running" ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className="h-1.5 w-1.5 rounded-full bg-current" />}
              {state === "running" ? tx("检测中 {d}/{n}", "Probing {d}/{n}", { d: answers.length - pending.length, n: answers.length }) : state === "ok" ? tx("检测完成", "All good") : tx("部分失败", "Some failed")}
            </span>
          )}
        </div>
        <div className="flex gap-1 overflow-x-auto" role="tablist" aria-label={tx("检测类型", "Probe type")}>
          {KINDS.map((item) => (
            <PlainButton key={item.kind} type="button" role="tab" aria-selected={kind === item.kind} onClick={() => { setKind(item.kind); if (item.kind === "tcp" && !port) setPort(443); inputRef.current?.focus(); }} className={cn("h-8 shrink-0 rounded-full px-3 text-xs transition-colors", kind === item.kind ? "bg-success text-white shadow-sm" : "bg-background/70 text-muted-foreground hover:text-foreground")}>{tx(item.zh, item.en)}</PlainButton>
          ))}
        </div>
        <div className="flex flex-wrap gap-2">
          <label className="relative min-w-[12rem] flex-1">
            <span className="sr-only">{tx("检测目标", "Target")}</span>
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input ref={inputRef} value={input} onChange={(event) => setInput(event.target.value)} placeholder={current.placeholder} inputMode="url" autoComplete="off" spellCheck={false} className="h-10 w-full rounded-lg border bg-background pl-9 pr-8 text-sm outline-none ring-success/30 focus:border-success focus:ring-2" />
            {input && <PlainButton type="button" aria-label={tx("清空", "Clear")} onClick={() => { setInput(""); inputRef.current?.focus(); }} className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground hover:text-foreground"><X className="h-3.5 w-3.5" /></PlainButton>}
          </label>
          {kind === "tcp" && <Input aria-label={tx("端口", "Port")} type="number" min={1} max={65535} value={port} onChange={(event) => setPort(Number(event.target.value) || 0)} className="h-10 w-24 rounded-lg border bg-background px-3 text-sm tabular-nums" />}
          <PlainButton type="button" onClick={() => setPicking((value) => !value)} aria-expanded={picking} className="inline-flex h-10 items-center gap-1.5 rounded-lg border bg-background px-3 text-sm text-muted-foreground hover:text-foreground">
            <Server className="h-4 w-4" />{tx("{n} 个节点", "{n} nodes", { n: nodeIds.length })}<ChevronDown className={cn("h-3.5 w-3.5 transition-transform", picking && "rotate-180")} />
          </PlainButton>
          {running
            ? <Button type="button" variant="outline" className="h-10" onClick={stop}><Square className="h-3.5 w-3.5" />{tx("停止", "Stop")}</Button>
            : <Button type="submit" className="h-10 bg-success px-5 text-white hover:bg-success/90" disabled={!input.trim()}><Play className="h-4 w-4" />{tx("检测", "Probe")}</Button>}
        </div>
        {picking && (
          <div className="rounded-lg border bg-background p-3">
            <NodePicker nodes={pickerNodes} value={nodeIds} onChange={pickNodes} kind={kind} />
            {!pickerNodes.some((node) => node.kind === "public") && <p className="mt-2 text-xs text-muted-foreground">{tx("想看全国各地的访问情况？在「拨测设置」里开启公共节点，全国各省的电信、联通、移动线路都能参与检测。", "Want to see the whole country? Turn on public nodes under Probe settings to add carriers across China.")}</p>}
          </div>
        )}
        <div className="flex flex-wrap items-center gap-1.5 text-xs">
          {history.length > 0 && <History className="h-3.5 w-3.5 text-muted-foreground" aria-hidden />}
          {history.map((item) => (
            <PlainButton key={`${item.kind}-${item.target}`} type="button" onClick={() => { setKind(item.kind); setInput(item.target); if (item.port) setPort(item.port); }} className="max-w-[14rem] truncate rounded-full border bg-background/70 px-2.5 py-0.5 text-muted-foreground hover:text-foreground">{item.target}</PlainButton>
          ))}
          {checks.length > 0 && (
            <label className="ml-auto inline-flex items-center gap-1.5 text-muted-foreground">
              {tx("查看", "Show")}
              <Select aria-label={tx("查看哪次结果", "Which result to show")} className="h-7 max-w-[12rem] rounded-md border bg-background px-1.5 text-xs text-foreground" value={showingTest ? "test" : check?.id || ""} onChange={(event) => setSource(event.target.value)}>
                {test && <option value="test">{tx("本次检测", "This test")}</option>}
                <optgroup label={tx("定时拨测", "Scheduled probes")}>{checks.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</optgroup>
              </Select>
            </label>
          )}
        </div>
      </form>
      <div className="h-0.5 bg-muted" aria-hidden><div className={cn("h-full bg-success transition-[width] duration-500", progress >= 1 && "opacity-0")} style={{ width: `${Math.max(4, progress * 100)}%` }} /></div>

      {error && <p role="alert" className="px-5 pt-3 text-sm text-destructive">{error}</p>}
      <div className="grid grid-cols-2 border-b lg:grid-cols-4">
        {stats.map((stat, index) => (
          <div key={stat.label} className={cn("px-4 py-3.5 sm:px-5", index % 2 === 1 && "border-l", index >= 2 && "border-t lg:border-t-0", index >= 1 && "lg:border-l")}>
            <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><stat.icon className="h-3.5 w-3.5" />{stat.label}</p>
            <p className={cn("mt-1 flex items-baseline gap-1 text-2xl font-semibold tabular-nums transition-colors", stat.tone)}>{stat.value}{stat.unit && <span className="text-xs font-normal text-muted-foreground">{stat.unit}</span>}</p>
            <p className="truncate text-micro text-success">{stat.note}</p>
          </div>
        ))}
      </div>

      <div className="grid lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
        <div className="relative border-b p-4 lg:border-b-0 lg:border-r">
          <div className="mb-1 flex items-center justify-between gap-2">
            <p className="text-sm font-medium">{tx("中国地区", "China")}</p>
            <div className="flex items-center gap-1">
              {!showingTest && check && <Button size="sm" variant="ghost" className="h-7 text-xs" disabled={rerunning} onClick={() => void rerunCheck()}>{rerunning ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{tx("重新检测", "Run again")}</Button>}
              {showingTest && test && !running && <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => void run(undefined, test)}><RefreshCw className="h-3.5 w-3.5" />{tx("再测一次", "Again")}</Button>}
              {showingTest && test && !running && <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => onSave(test.spec, test.nodeIds)}><Save className="h-3.5 w-3.5" />{tx("设为定时拨测", "Make it scheduled")}</Button>}
              <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("common.refresh")} onClick={() => { void load(); onRefresh(); }}><RefreshCw className={cn("h-3.5 w-3.5", loading && "animate-spin")} /></Button>
            </div>
          </div>
          {!china ? <div className="flex aspect-[4/3] items-center justify-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : (
            <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} className="block h-auto w-full" role="img" aria-label={tx("中国地区访问质量", "Reachability across China")} onPointerLeave={() => setHover(null)}>
              <style>{"@keyframes cqpulse{0%,100%{opacity:1}50%{opacity:.45}}.cq-pending{animation:cqpulse 1.1s ease-in-out infinite}@keyframes cqping{0%{r:4;opacity:.8}100%{r:14;opacity:0}}.cq-ping{animation:cqping 1.4s ease-out infinite}"}</style>
              <g aria-hidden>
                <rect x={INSET.x} y={INSET.y} width={INSET.width} height={INSET.height} rx={4} fill="hsl(var(--card))" stroke="hsl(var(--border))" />
                {china.map((province) => <path key={`inset-${province.properties.name || "jd"}`} d={insetPath(province) || ""} fill={province.geometry.type === "MultiLineString" ? "none" : fill(province)} stroke={province.geometry.type === "MultiLineString" ? "hsl(var(--muted-foreground))" : "hsl(var(--card))"} strokeWidth={province.geometry.type === "MultiLineString" ? 0.8 : 0.5} />)}
                <text x={INSET.x + INSET.width - 6} y={INSET.y + INSET.height - 6} textAnchor="end" fontSize={9} fill="hsl(var(--muted-foreground))">{tx("南海诸岛", "South China Sea")}</text>
              </g>
              {china.map((province) => province.geometry.type === "MultiLineString"
                ? null
                : (
                  <path key={province.properties.name} d={path(province) || ""} fill={fill(province)} stroke="hsl(var(--card))" strokeWidth={0.8}
                    className={cn("cursor-default transition-[fill,opacity] duration-500 hover:opacity-80", byProvince.get(province.properties.name)?.some((answer) => answer.pending) && "cq-pending")}
                    onPointerMove={(event) => { const box = (event.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect(); setHover({ province, x: event.clientX - box.left, y: event.clientY - box.top }); }} />
                ))}
              {answers.map((answer) => {
                const point = answer.geo && answer.province ? projection([answer.geo.lon, answer.geo.lat]) : null;
                if (!point) return null;
                const color = answer.pending ? "hsl(var(--primary))" : answer.ok ? "hsl(142 64% 28%)" : FAIL;
                return (
                  <g key={answer.key}>
                    {answer.pending && <circle cx={point[0]} cy={point[1]} r={4} fill="none" stroke={color} strokeWidth={2} className="cq-ping" />}
                    <circle cx={point[0]} cy={point[1]} r={4} fill="hsl(var(--card))" stroke={color} strokeWidth={2}><title>{`${answer.name}: ${answer.pending ? tx("检测中", "probing") : answer.ok ? fmtMs(answer.ms) : tx("失败", "failed")}`}</title></circle>
                  </g>
                );
              })}
            </svg>
          )}
          {hover && (() => {
            const list = byProvince.get(hover.province.properties.name) || [];
            return (
              <div className="pointer-events-none absolute z-10 min-w-[9rem] rounded-lg border bg-card px-3 py-2 text-xs shadow-lg" style={{ left: hover.x + 24, top: hover.y + 28 }}>
                <p className="font-medium">{hover.province.properties.name}</p>
                {list.length ? list.map((answer) => <p key={answer.key} className="flex justify-between gap-3"><span className="truncate">{answer.name}</span><span className={cn("tabular-nums", !answer.ok && !answer.pending && "text-destructive")}>{answer.pending ? tx("检测中", "probing") : answer.ok ? fmtMs(answer.ms) : tx("失败", "failed")}</span></p>) : <p className="text-muted-foreground">{tx("这里没有拨测节点", "No probe node here")}</p>}
              </div>
            );
          })()}
          <div className="mt-2 flex flex-wrap items-center gap-3 text-micro text-muted-foreground">
            {[[shade(50), "< 60 ms"], [shade(120), "< 150 ms"], [shade(300), "< 400 ms"], [shade(800), tx("较慢", "Slow")], [FAIL, tx("失败", "Failed")], ["hsl(var(--muted))", tx("无节点", "No node")]].map(([color, label]) => <span key={label} className="inline-flex items-center gap-1"><span className="h-2.5 w-2.5 rounded-sm" style={{ background: color }} />{label}</span>)}
          </div>
        </div>

        <div className="p-4">
          <div className="mb-2 flex items-center justify-between gap-2">
            <p className="text-sm font-medium">{tx("地区响应", "By region")}</p>
            <div className="inline-flex rounded-md bg-muted p-0.5 text-xs" role="tablist">
              {([["regions", tx("中国地区", "China")], ["nodes", tx("全部节点", "All nodes")], ["abroad", tx("海外 / 未定位", "Abroad")]] as const).map(([value, label]) => <PlainButton key={value} type="button" role="tab" aria-selected={table === value} onClick={() => setTable(value)} className={cn("rounded px-2 py-0.5", table === value ? "bg-card font-medium shadow-sm" : "text-muted-foreground")}>{label}{value === "abroad" && abroad.length ? ` ${abroad.length}` : ""}</PlainButton>)}
            </div>
          </div>
          {!answers.length ? (
            <div className="flex flex-col items-center gap-2 py-10 text-center text-sm text-muted-foreground">
              <Search className="h-6 w-6 opacity-40" />
              <p>{tx("在上方输入网址开始检测，结果会按地区显示在这里。", "Enter a site above; the results show here by region.")}</p>
            </div>
          ) : table === "regions" ? (
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-1.5 font-normal">{tx("区域", "Region")}</th><th className="text-right font-normal">{tx("最快响应", "Fastest")}</th><th className="text-right font-normal">{tx("平均响应", "Average")}</th></tr></thead>
              <tbody className="divide-y">
                {regionRows.map((row) => (
                  <tr key={row.region.id} className={cn(!row.count && !row.waiting && "text-muted-foreground/60")}>
                    <td className="py-2">{tx(row.region.zh, row.region.en)}{row.count > 0 && <span className="ml-1.5 text-micro text-muted-foreground">{tx("{n} 个节点", "{n} nodes", { n: row.count })}</span>}</td>
                    <td className={cn("text-right tabular-nums", row.fastest !== undefined && "text-success")}>{row.waiting && row.fastest === undefined ? <Loader2 className="ml-auto h-3.5 w-3.5 animate-spin text-primary" /> : row.failed && row.fastest === undefined ? <span className="text-destructive">{tx("失败", "failed")}</span> : seconds(row.fastest)}</td>
                    <td className={cn("text-right tabular-nums", row.average !== undefined && "text-success")}>{seconds(row.average)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : (
            <>
            <ul className="divide-y text-sm">
              {(table === "nodes" ? [...answers].sort((a, b) => Number(Boolean(a.pending)) - Number(Boolean(b.pending)) || Number(!a.ok) - Number(!b.ok) || a.ms - b.ms) : abroad).map((answer) => (
                <li key={answer.key} className="flex items-start gap-2 py-2">
                  {answer.pending ? <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <span className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", answer.skipped ? "bg-muted-foreground/40" : answer.ok ? "bg-success" : "bg-destructive")} />}
                  <span className="min-w-0 flex-1"><span className="block truncate">{answer.name}</span><span className="block truncate text-xs text-muted-foreground">{answer.province?.properties.name || answer.geo?.place || tx("未定位", "Unplaced")}{!answer.ok && !answer.pending && answer.error ? ` · ${answer.error}` : ""}</span></span>
                  <span className={cn("shrink-0 tabular-nums", answer.ok ? "text-success" : answer.pending || answer.skipped ? "text-muted-foreground" : "text-destructive")}>{answer.pending ? "…" : answer.skipped ? tx("未执行", "n/a") : answer.ok ? seconds(answer.ms) : tx("失败", "failed")}</span>
                </li>
              ))}
                {table === "abroad" && !abroad.length && <li className="py-6 text-center text-xs text-muted-foreground">{tx("所有参与的节点都在国内", "Every node that took part is in China")}</li>}
              </ul>
              {table === "abroad" && abroad.some((answer) => !answer.geo) && (
                <p className="mt-2 flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 p-2 text-xs text-muted-foreground">
                  {tx("内网里的主机没有公网地址，面板没法自动知道它们在哪。标注一次位置，它们就会出现在地图上。", "Hosts on a private network have no public address to locate. Place them once and they appear on the map.")}
                  {onPlaceNodes && <Button size="sm" variant="outline" className="h-7 text-xs" onClick={onPlaceNodes}><Crosshair className="h-3.5 w-3.5" />{tx("去标注位置", "Place them")}</Button>}
                </p>
              )}
            </>
          )}
          {table === "regions" && done.some((answer) => !answer.ok) && (
            <div className="mt-3 space-y-1 rounded-lg bg-destructive/5 p-2 text-xs">
              {done.filter((answer) => !answer.ok).map((answer) => <p key={answer.key} className="break-all"><span className="font-medium">{answer.name}</span>{answer.error ? `: ${answer.error}` : ""}</p>)}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
