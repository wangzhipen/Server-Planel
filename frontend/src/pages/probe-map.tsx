import { useEffect, useMemo, useRef, useState } from "react";
import { geoGraticule10, geoNaturalEarth1, geoPath, type GeoPermissibleObjects } from "d3-geo";
import { feature } from "topojson-client";
import type { Topology } from "topojson-specification";
import { CheckCircle2, Crosshair, Locate, MapPin, Minus, Plus, Radar, RefreshCw, Server, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage, responseError } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { NodePicker, PANEL_ONLY, ONE_OFF, SpecFields, fmtMs, kindLabel, type ProbeNode, type ProbeResult, type ProbeSpec } from "./probe-parts";
import { PlainButton } from "@/components/ui/plain-button";

type GeoPoint = { lat: number; lon: number; place?: string; ip?: string; source: string };
type MapNode = ProbeNode & { address?: string; geo?: GeoPoint };
type MapLink = { node: string; ok: boolean; skipped?: boolean; latencyMs: number; error?: string; at: string };
type MapCheck = { id: string; name: string; kind: string; target: string; state: string; enabled: boolean; geo?: GeoPoint; links: MapLink[] };
type MapView = { nodes: MapNode[]; checks: MapCheck[]; located?: GeoPoint };

// One target on the map: a saved check or the ad-hoc test.
type Target = { id: string; name: string; kind: string; target: string; geo?: GeoPoint; links: MapLink[]; state: string; adhoc?: boolean };

const WIDTH = 960;
const HEIGHT = 500;
const REGIONS: Array<{ id: string; zh: string; en: string; box?: [[number, number], [number, number]] }> = [
  { id: "world", zh: "全球", en: "World" },
  { id: "china", zh: "中国", en: "China", box: [[73, 17], [135, 54]] },
  { id: "asia", zh: "亚太", en: "Asia-Pacific", box: [[60, -12], [155, 55]] },
  { id: "europe", zh: "欧洲", en: "Europe", box: [[-12, 34], [42, 66]] },
  { id: "america", zh: "北美", en: "N. America", box: [[-128, 18], [-60, 55]] },
];

type Tone = "ok" | "fail" | "slow" | "skip" | "idle";
const TONE: Record<Tone, string> = { ok: "hsl(var(--success))", fail: "hsl(var(--destructive))", slow: "hsl(var(--warning))", skip: "hsl(var(--muted-foreground))", idle: "hsl(var(--muted-foreground))" };

function linkTone(link: MapLink): Tone {
  return link.skipped ? "skip" : link.ok ? "ok" : "fail";
}

function targetTone(target: Target): Tone {
  if (target.adhoc || target.state === "unknown" || !target.state) {
    const run = target.links.filter((link) => !link.skipped);
    if (!run.length) return "idle";
    return run.every((link) => link.ok) ? "ok" : run.some((link) => link.ok) ? "slow" : "fail";
  }
  return target.state === "up" ? "ok" : target.state === "down" ? "fail" : target.state === "slow" ? "slow" : "idle";
}

let worldCache: GeoPermissibleObjects | null = null;

async function loadWorld() {
  if (worldCache) return worldCache;
  const topology = (await import("world-atlas/countries-110m.json")).default as unknown as Topology;
  worldCache = feature(topology, topology.objects.countries) as unknown as GeoPermissibleObjects;
  return worldCache;
}

export function ProbeMap({ nodes: pickerNodes, tick, onRefresh }: { nodes: ProbeNode[]; tick: number; onRefresh: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [world, setWorld] = useState<GeoPermissibleObjects | null>(worldCache);
  const [data, setData] = useState<MapView | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [focusNode, setFocusNode] = useState("");
  const [selected, setSelected] = useState<{ type: "node" | "target"; id: string } | null>(null);
  const [view, setView] = useState({ k: 1, x: 0, y: 0 });
  const [placing, setPlacing] = useState("");
  // Ad-hoc test from chosen nodes.
  const [spec, setSpec] = useState<ProbeSpec>({ kind: "http", target: "" });
  const [sources, setSources] = useState<string[]>(["panel"]);
  const [testing, setTesting] = useState(false);
  const [adhoc, setAdhoc] = useState<Target | null>(null);
  const [adhocResults, setAdhocResults] = useState<ProbeResult[]>([]);
  const svgRef = useRef<SVGSVGElement | null>(null);
  // Markers and labels keep a readable on-screen size when the map is drawn
  // narrower than its 960-unit view box (phones, side panes).
  const [screenRatio, setScreenRatio] = useState(1);
  useEffect(() => {
    const svg = svgRef.current;
    if (!svg || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => { const width = svg.getBoundingClientRect().width; if (width > 0) setScreenRatio(Math.min(2.2, Math.max(1, WIDTH / width))); });
    observer.observe(svg);
    return () => observer.disconnect();
  }, []);
  const drag = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean } | null>(null);

  useEffect(() => { if (!world) void loadWorld().then(setWorld).catch(() => setError(tx("世界地图数据加载失败", "Could not load the world map"))); }, [world, tx]);

  const load = async (locate = "") => {
    setLoading(true);
    try {
      const response = await v8Api.call<{ success: boolean; map: MapView }>("GET", "/api/v8/probe/map" + (locate ? `?locate=${encodeURIComponent(locate)}` : ""));
      setData(response.map);
      setError("");
      return response.map;
    } catch (err) {
      setError(errorMessage(err, t));
      return null;
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => { void load(); }, [tick]); // eslint-disable-line react-hooks/exhaustive-deps

  const projection = useMemo(() => geoNaturalEarth1().fitExtent([[8, 8], [WIDTH - 8, HEIGHT - 8]], { type: "Sphere" }), []);
  const path = useMemo(() => geoPath(projection), [projection]);
  const project = (geo?: GeoPoint) => (geo ? projection([geo.lon, geo.lat]) : null);

  const nodes = data?.nodes || [];
  const nodeById = useMemo(() => Object.fromEntries(nodes.map((node) => [node.id, node])), [nodes]);
  const targets: Target[] = useMemo(() => {
    const list: Target[] = (data?.checks || []).filter((check) => check.enabled).map((check) => ({ ...check, links: check.links }));
    if (adhoc) list.push(adhoc);
    return list.map((target) => ({ ...target, links: focusNode ? target.links.filter((link) => link.node === focusNode) : target.links })).filter((target) => !focusNode || target.links.length || target.adhoc);
  }, [data, adhoc, focusNode]);

  const zoomTo = (regionId: string) => {
    const region = REGIONS.find((item) => item.id === regionId);
    if (!region?.box) { setView({ k: 1, x: 0, y: 0 }); return; }
    const [[west, south], [east, north]] = region.box;
    const a = projection([west, north])!;
    const b = projection([east, south])!;
    const k = Math.min(8, 0.92 * Math.min(WIDTH / Math.abs(b[0] - a[0]), HEIGHT / Math.abs(b[1] - a[1])));
    setView({ k, x: WIDTH / 2 - k * (a[0] + b[0]) / 2, y: HEIGHT / 2 - k * (a[1] + b[1]) / 2 });
  };
  const zoomBy = (factor: number, cx = WIDTH / 2, cy = HEIGHT / 2) => setView((current) => {
    const k = Math.max(1, Math.min(12, current.k * factor));
    if (k === 1) return { k: 1, x: 0, y: 0 };
    const ratio = k / current.k;
    return { k, x: cx - (cx - current.x) * ratio, y: cy - (cy - current.y) * ratio };
  });
  // Fit everything that is placed, once data first arrives.
  const fitted = useRef(false);
  useEffect(() => {
    if (fitted.current || !data) return;
    const points = [...nodes.map((node) => node.geo), ...(data.checks || []).map((check) => check.geo)].filter(Boolean) as GeoPoint[];
    if (!points.length) return;
    fitted.current = true;
    const lons = points.map((point) => point.lon);
    const lats = points.map((point) => point.lat);
    const pad = 8;
    const west = Math.max(-180, Math.min(...lons) - pad), east = Math.min(180, Math.max(...lons) + pad);
    const south = Math.max(-60, Math.min(...lats) - pad), north = Math.min(80, Math.max(...lats) + pad);
    if (east - west > 200) return; // spread over the world: keep the world view
    const a = projection([west, north])!;
    const b = projection([east, south])!;
    const k = Math.max(1, Math.min(6, 0.9 * Math.min(WIDTH / Math.abs(b[0] - a[0]), HEIGHT / Math.abs(b[1] - a[1]))));
    setView({ k, x: WIDTH / 2 - k * (a[0] + b[0]) / 2, y: HEIGHT / 2 - k * (a[1] + b[1]) / 2 });
  }, [data]); // eslint-disable-line react-hooks/exhaustive-deps

  const svgPoint = (event: { clientX: number; clientY: number }) => {
    const rect = svgRef.current!.getBoundingClientRect();
    return [((event.clientX - rect.left) / rect.width) * WIDTH, ((event.clientY - rect.top) / rect.height) * HEIGHT] as const;
  };
  // The wheel scrolls the page; Ctrl / Cmd + wheel (and trackpad pinch,
  // which browsers report as Ctrl + wheel) zooms the map.
  useEffect(() => {
    const svg = svgRef.current;
    if (!svg) return;
    const wheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return;
      event.preventDefault();
      const [x, y] = svgPoint(event);
      zoomBy(event.deltaY < 0 ? 1.25 : 0.8, x, y);
    };
    svg.addEventListener("wheel", wheel, { passive: false });
    return () => svg.removeEventListener("wheel", wheel);
  }); // eslint-disable-line react-hooks/exhaustive-deps
  const onPointerDown = (event: React.PointerEvent) => {
    drag.current = { x: event.clientX, y: event.clientY, vx: view.x, vy: view.y, moved: false };
  };
  const onPointerMove = (event: React.PointerEvent) => {
    const state = drag.current;
    if (!state || view.k === 1) return;
    const rect = svgRef.current!.getBoundingClientRect();
    const dx = ((event.clientX - state.x) / rect.width) * WIDTH, dy = ((event.clientY - state.y) / rect.height) * HEIGHT;
    if (Math.abs(dx) + Math.abs(dy) > 3) state.moved = true;
    if (state.moved) setView((current) => ({ ...current, x: state.vx + dx, y: state.vy + dy }));
  };
  const onPointerUp = async (event: React.PointerEvent) => {
    const state = drag.current;
    drag.current = null;
    if (state?.moved || !placing) return;
    const [x, y] = svgPoint(event);
    const lonLat = projection.invert?.([(x - view.x) / view.k, (y - view.y) / view.k]);
    if (!lonLat || Number.isNaN(lonLat[0])) return;
    const nodeId = placing;
    setPlacing("");
    try {
      await v8Api.call("PUT", `/api/v8/probe/map/locations/${encodeURIComponent(nodeId)}`, { lat: lonLat[1], lon: lonLat[0], place: tx("手动标注", "Pinned") });
      toast(tx("已标注节点位置", "Node placed"));
      await load(adhoc?.target || "");
    } catch (err) {
      toast(tx("标注失败", "Could not place the node"), errorMessage(err, t));
    }
  };
  const clearPin = async (nodeId: string) => {
    try {
      await v8Api.call("PUT", `/api/v8/probe/map/locations/${encodeURIComponent(nodeId)}`, { clear: true });
      toast(tx("已改回自动定位", "Back to automatic location"));
      await load(adhoc?.target || "");
    } catch (err) {
      toast(tx("操作失败", "Action failed"), errorMessage(err, t));
    }
  };

  const runTest = async () => {
    if (!spec.target.trim()) return;
    setTesting(true);
    try {
      const chosen = PANEL_ONLY.includes(spec.kind) ? ["panel"] : sources;
      const response = await v8Api.runProbeTest({ spec: { ...spec, headers: (spec.headers || []).filter((line) => line.trim()) }, nodes: chosen });
      if (!response.success) throw responseError(response, t);
      const results = (response.results || []) as ProbeResult[];
      setAdhocResults(results);
      const map = await load(spec.target.trim());
      const links = results.map((result) => ({ node: result.node, ok: result.ok, skipped: result.skipped, latencyMs: result.latencyMs, error: result.error, at: result.at }));
      setAdhoc({ id: "adhoc", name: tx("本次检测", "This test"), kind: spec.kind, target: spec.target.trim(), geo: map?.located, links, state: "", adhoc: true });
      setSelected({ type: "target", id: "adhoc" });
    } catch (err) {
      toast(tx("检测失败", "Probe failed"), errorMessage(err, t));
    } finally {
      setTesting(false);
    }
  };

  const unplaced = nodes.filter((node) => !node.geo && node.kind !== "public");
  const unplacedTargets = targets.filter((target) => !target.geo);
  const totals = targets.reduce((sum, target) => { for (const link of target.links) sum[linkTone(link)] = (sum[linkTone(link)] || 0) + 1; return sum; }, {} as Record<string, number>);
  const scale = screenRatio / view.k;
  // Nodes in the same place (one city, one NAT) fan out instead of covering
  // each other.
  const nodeOffset = useMemo(() => {
    const seen: Record<string, number> = {};
    const offsets: Record<string, number> = {};
    for (const node of nodes) {
      if (!node.geo) continue;
      const key = `${node.geo.lat.toFixed(2)},${node.geo.lon.toFixed(2)}`;
      offsets[node.id] = seen[key] || 0;
      seen[key] = (seen[key] || 0) + 1;
    }
    return offsets;
  }, [nodes]);
  const selectedNode = selected?.type === "node" ? nodeById[selected.id] : undefined;
  const selectedTarget = selected?.type === "target" ? targets.find((target) => target.id === selected.id) : undefined;
  const nodeHealth = (nodeId: string) => {
    let ok = 0, fail = 0;
    for (const target of data?.checks || []) for (const link of target.links) if (link.node === nodeId && !link.skipped) link.ok ? ok++ : fail++;
    if (adhoc) for (const link of adhoc.links) if (link.node === nodeId && !link.skipped) link.ok ? ok++ : fail++;
    return { ok, fail };
  };

  return (
    <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_340px]">
      <Card className="min-w-0">
        <CardHeader className="pb-3">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="mr-auto flex items-center gap-2"><MapPin className="h-4 w-4 text-primary" />{tx("全局拨测地图", "Global probe map")}</CardTitle>
            <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
              {REGIONS.map((region) => <PlainButton key={region.id} type="button" onClick={() => zoomTo(region.id)} className="h-7 rounded-md px-2.5 text-xs text-muted-foreground hover:bg-card hover:text-foreground">{tx(region.zh, region.en)}</PlainButton>)}
            </div>
            <Button variant="outline" size="sm" onClick={() => { void load(adhoc?.target || ""); onRefresh(); }}><RefreshCw className={cn("h-4 w-4", loading && "animate-spin")} />{t("common.refresh")}</Button>
          </div>
          <CardDescription>{tx("方块是拨测节点，圆点是拨测目标；连线表示该节点对该目标最近一次的结果：绿色成功、红色虚线失败、灰色无法执行。Ctrl / ⌘ + 滚轮或双指缩放，放大后可拖动平移。", "Squares are probe nodes, dots are targets; each line is a node's latest result for a target: green succeeded, dashed red failed, grey could not run. Ctrl / Cmd + scroll or pinch to zoom; drag to pan when zoomed.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <span className="text-muted-foreground">{tx("按节点查看：", "Nodes:")}</span>
            <PlainButton type="button" onClick={() => setFocusNode("")} className={cn("rounded-full border px-2.5 py-0.5", !focusNode ? "border-primary bg-primary/10 text-foreground" : "text-muted-foreground hover:text-foreground")}>{tx("全部", "All")}</PlainButton>
            {nodes.filter((node) => node.kind !== "public").map((node) => {
              const health = nodeHealth(node.id);
              return (
                <PlainButton key={node.id} type="button" onClick={() => { setFocusNode(focusNode === node.id ? "" : node.id); setSelected({ type: "node", id: node.id }); }} className={cn("inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5", focusNode === node.id ? "border-primary bg-primary/10 text-foreground" : "text-muted-foreground hover:text-foreground")}>
                  <span className="h-1.5 w-1.5 rounded-full" style={{ background: health.fail ? TONE.fail : health.ok ? TONE.ok : TONE.idle }} />
                  {node.name}
                </PlainButton>
              );
            })}
          </div>
          <div className={cn("relative overflow-hidden rounded-xl border bg-[hsl(var(--muted)/0.35)]", placing && "ring-2 ring-primary")}>
            {error && <p className="absolute left-3 top-3 z-10 rounded bg-card px-2 py-1 text-xs text-destructive shadow">{error}</p>}
            {placing && <p className="absolute left-1/2 top-3 z-10 -translate-x-1/2 rounded-full bg-primary px-3 py-1 text-xs text-primary-foreground shadow">{tx("在地图上点击 {name} 所在的位置", "Click where {name} is", { name: nodeById[placing]?.name || placing })} · <PlainButton type="button" className="underline" onClick={() => setPlacing("")}>{tx("取消", "Cancel")}</PlainButton></p>}
            <svg
              ref={svgRef}
              viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
              className={cn("block h-auto w-full touch-none select-none", placing ? "cursor-crosshair" : view.k > 1 ? "cursor-grab" : "")}
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={(event) => void onPointerUp(event)}
              onPointerLeave={() => { drag.current = null; }}
              role="img"
              aria-label={tx("拨测地图", "Probe map")}
            >
              <style>{`@keyframes spdash{to{stroke-dashoffset:-24}}@keyframes sppulse{0%{opacity:.7;transform:scale(1)}100%{opacity:0;transform:scale(2.6)}}.sp-fail-line{animation:spdash 1.2s linear infinite}.sp-ok-line{animation:spdash 2.4s linear infinite}.sp-pulse{transform-box:fill-box;transform-origin:center;animation:sppulse 1.6s ease-out infinite}`}</style>
              <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>
                <path d={path({ type: "Sphere" }) || ""} fill="hsl(var(--card))" stroke="hsl(var(--border))" strokeWidth={scale} />
                <path d={path(geoGraticule10()) || ""} fill="none" stroke="hsl(var(--border))" strokeWidth={0.5 * scale} strokeOpacity={0.6} />
                {world && <path d={path(world) || ""} fill="hsl(var(--muted))" stroke="hsl(var(--border))" strokeWidth={0.6 * scale} />}
                {/* Links: great-circle arcs from each node to each target. */}
                {targets.map((target) => target.geo && target.links.map((link) => {
                  const node = nodeById[link.node];
                  if (!node?.geo) return null;
                  const d = path({ type: "LineString", coordinates: [[node.geo.lon, node.geo.lat], [target.geo!.lon, target.geo!.lat]] });
                  const tone = linkTone(link);
                  const active = !selected || (selected.type === "target" ? selected.id === target.id : selected.id === link.node);
                  return d ? (
                    <path key={`${target.id}-${link.node}`} d={d} fill="none" stroke={TONE[tone]} strokeWidth={(active ? 1.8 : 1) * scale} strokeOpacity={active ? 0.9 : 0.25}
                      strokeDasharray={tone === "fail" ? `${6 * scale} ${6 * scale}` : tone === "skip" ? `${2 * scale} ${4 * scale}` : `${10 * scale} ${2 * scale}`}
                      className={tone === "fail" ? "sp-fail-line" : tone === "ok" ? "sp-ok-line" : undefined}>
                      <title>{`${node.name} → ${target.name}: ${link.skipped ? tx("无法执行", "could not run") : link.ok ? `${tx("成功", "OK")} ${fmtMs(link.latencyMs)}` : `${tx("失败", "failed")} ${link.error || ""}`}`}</title>
                    </path>
                  ) : null;
                }))}
                {/* Targets. */}
                {targets.map((target) => {
                  const point = project(target.geo);
                  if (!point) return null;
                  const tone = targetTone(target);
                  const isSelected = selected?.type === "target" && selected.id === target.id;
                  return (
                    <g key={target.id} transform={`translate(${point[0]},${point[1]}) scale(${scale})`} className="cursor-pointer" onPointerUp={(event) => { if (!placing && !drag.current?.moved) { event.stopPropagation(); setSelected({ type: "target", id: target.id }); } }}>
                      {tone === "fail" && <circle r={7} fill={TONE.fail} className="sp-pulse" />}
                      <circle r={isSelected ? 7.5 : 6} fill={TONE[tone]} stroke="hsl(var(--card))" strokeWidth={2} />
                      {tone === "ok" && <path d="M-2.6 0.2 L-0.6 2.2 L2.8 -1.8" fill="none" stroke="white" strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" />}
                      {tone === "fail" && <path d="M-2.2 -2.2 L2.2 2.2 M2.2 -2.2 L-2.2 2.2" stroke="white" strokeWidth={1.6} strokeLinecap="round" />}
                      {tone === "slow" && <path d="M0 -2.6 L0 0.6 M0 2.4 L0 2.5" stroke="white" strokeWidth={1.6} strokeLinecap="round" />}
                      {(isSelected || view.k >= 2.5) && <text x={9} y={3.5} fontSize={10} fill="hsl(var(--foreground))" stroke="hsl(var(--card))" strokeWidth={3} paintOrder="stroke">{target.name}</text>}
                      <title>{`${target.name} (${target.target})`}</title>
                    </g>
                  );
                })}
                {/* Nodes. */}
                {nodes.map((node) => {
                  const point = project(node.geo);
                  if (!point) return null;
                  const health = nodeHealth(node.id);
                  const isSelected = selected?.type === "node" && selected.id === node.id;
                  const color = health.fail ? TONE.fail : health.ok ? TONE.ok : "hsl(var(--primary))";
                  const offset = nodeOffset[node.id] || 0;
                  return (
                    <g key={node.id} transform={`translate(${point[0]},${point[1]}) scale(${scale}) translate(${offset * 6},${offset * 16})`} className="cursor-pointer" onPointerUp={(event) => { if (!placing && !drag.current?.moved) { event.stopPropagation(); setSelected({ type: "node", id: node.id }); } }}>
                      <rect x={-7} y={-7} width={14} height={14} rx={3} fill="hsl(var(--card))" stroke={color} strokeWidth={isSelected ? 3 : 2} />
                      <rect x={-3.5} y={-3.5} width={7} height={7} rx={1.5} fill={color} />
                      <text x={10} y={4} fontSize={10.5} fontWeight={600} fill="hsl(var(--foreground))" stroke="hsl(var(--card))" strokeWidth={3} paintOrder="stroke">{node.name}</text>
                      <title>{`${node.name}${node.geo?.place ? ` · ${node.geo.place}` : ""}`}</title>
                    </g>
                  );
                })}
              </g>
            </svg>
            <div className="absolute bottom-3 right-3 flex flex-col gap-1">
              <Button variant="outline" size="icon" className="h-7 w-7 bg-card" onClick={() => zoomBy(1.5)} aria-label={tx("放大", "Zoom in")}><Plus className="h-3.5 w-3.5" /></Button>
              <Button variant="outline" size="icon" className="h-7 w-7 bg-card" onClick={() => zoomBy(1 / 1.5)} aria-label={tx("缩小", "Zoom out")}><Minus className="h-3.5 w-3.5" /></Button>
              <Button variant="outline" size="icon" className="h-7 w-7 bg-card" onClick={() => setView({ k: 1, x: 0, y: 0 })} aria-label={tx("全图", "Whole map")}><Locate className="h-3.5 w-3.5" /></Button>
            </div>
            <div className="absolute bottom-3 left-3 flex flex-wrap items-center gap-3 rounded-lg bg-card/90 px-3 py-1.5 text-micro text-muted-foreground shadow-sm">
              <span className="inline-flex items-center gap-1"><span className="h-2.5 w-2.5 rounded-sm border-2 border-primary" />{tx("节点", "Node")}</span>
              <span className="inline-flex items-center gap-1"><CheckCircle2 className="h-3 w-3 text-success" />{tx("成功 {n}", "OK {n}", { n: totals.ok || 0 })}</span>
              <span className="inline-flex items-center gap-1"><XCircle className="h-3 w-3 text-destructive" />{tx("失败 {n}", "Failed {n}", { n: totals.fail || 0 })}</span>
              {Boolean(totals.skip) && <span>{tx("无法执行 {n}", "Could not run {n}", { n: totals.skip })}</span>}
            </div>
          </div>
          {(unplaced.length > 0 || unplacedTargets.length > 0) && (
            <div className="space-y-1 rounded-lg border border-dashed p-3 text-xs text-muted-foreground">
              {unplaced.length > 0 && <p className="flex flex-wrap items-center gap-1.5">{tx("未能自动定位的节点（内网或无公网地址）：", "Nodes without a known place (private network):")}{unplaced.map((node) => <Button key={node.id} variant="outline" size="sm" className="h-6 px-2 text-xs" onClick={() => setPlacing(node.id)}><Crosshair className="h-3 w-3" />{node.name}</Button>)}</p>}
              {unplacedTargets.length > 0 && <p>{tx("未能定位的目标（内网地址或无法解析）：", "Targets without a place (private or unresolved):")}{unplacedTargets.map((target) => target.name).join("、")}</p>}
            </div>
          )}
        </CardContent>
      </Card>

      <div className="space-y-4">
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-base"><Radar className="h-4 w-4 text-primary" />{tx("选择节点发起拨测", "Probe from chosen nodes")}</CardTitle>
            <CardDescription>{tx("选中不同主机，各自向目标发起同一项检测，结果直接画在地图上。", "Each chosen host probes the target; the results are drawn on the map.")}</CardDescription>
          </CardHeader>
          <CardContent>
            <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); void runTest(); }}>
              <SpecFields spec={spec} setSpec={setSpec} />
              <NodePicker nodes={pickerNodes} value={sources} onChange={setSources} kind={spec.kind} />
              <Button type="submit" className="w-full" disabled={testing || !spec.target.trim() || !sources.length || ONE_OFF.includes(spec.kind) && spec.kind !== "trace"}>{testing ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Radar className="h-4 w-4" />}{testing ? tx("检测中…", "Probing…") : tx("从选中节点检测", "Probe")}</Button>
            </form>
            {adhocResults.length > 0 && (
              <ul className="mt-3 space-y-1 text-xs">
                {adhocResults.map((result) => (
                  <li key={result.node} className="flex items-center gap-2">
                    {result.skipped ? <span className="h-3.5 w-3.5 rounded-full bg-muted-foreground/40" /> : result.ok ? <CheckCircle2 className="h-3.5 w-3.5 text-success" /> : <XCircle className="h-3.5 w-3.5 text-destructive" />}
                    <span className="min-w-0 flex-1 truncate">{result.nodeName || nodeById[result.node]?.name || result.node}</span>
                    <span className={cn("shrink-0 tabular-nums", !result.ok && !result.skipped && "text-destructive")}>{result.skipped ? tx("无法执行", "n/a") : result.ok ? fmtMs(result.latencyMs) : tx("失败", "failed")}</span>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>

        {selectedNode && (
          <Card>
            <CardHeader className="pb-2"><CardTitle className="flex items-center gap-2 text-base"><Server className="h-4 w-4" />{selectedNode.name}</CardTitle></CardHeader>
            <CardContent className="space-y-2 text-xs">
              <p className="text-muted-foreground">{selectedNode.geo ? `${selectedNode.geo.place || ""}${selectedNode.address ? ` · ${selectedNode.address}` : ""}` : tx("位置未知", "Place unknown")}{selectedNode.geo?.source === "manual" && <Badge variant="secondary" className="ml-1">{tx("手动标注", "Pinned")}</Badge>}</p>
              <div className="flex flex-wrap gap-1.5">
                <Button variant="outline" size="sm" className="h-7 text-xs" onClick={() => setPlacing(selectedNode.id)}><Crosshair className="h-3 w-3" />{tx("在地图上标注位置", "Place on the map")}</Button>
                {selectedNode.geo?.source === "manual" && <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={() => void clearPin(selectedNode.id)}>{tx("改回自动定位", "Use automatic place")}</Button>}
                <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={() => setSources([selectedNode.id])}>{tx("用它发起拨测", "Probe from it")}</Button>
              </div>
              <ul className="space-y-1">
                {[...(data?.checks || []), ...(adhoc ? [adhoc] : [])].flatMap((target) => target.links.filter((link) => link.node === selectedNode.id).map((link) => (
                  <li key={target.id} className="flex items-center gap-2">
                    {link.skipped ? <span className="h-3.5 w-3.5 rounded-full bg-muted-foreground/40" /> : link.ok ? <CheckCircle2 className="h-3.5 w-3.5 text-success" /> : <XCircle className="h-3.5 w-3.5 text-destructive" />}
                    <span className="min-w-0 flex-1 truncate">{target.name}</span>
                    <span className="shrink-0 tabular-nums text-muted-foreground">{link.skipped ? "—" : link.ok ? fmtMs(link.latencyMs) : tx("失败", "failed")}</span>
                  </li>
                )))}
              </ul>
            </CardContent>
          </Card>
        )}

        {selectedTarget && (
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-base">{selectedTarget.name}</CardTitle>
              <CardDescription className="break-all">{kindLabel(selectedTarget.kind as ProbeSpec["kind"], tx)} · {selectedTarget.target}{selectedTarget.geo?.place ? ` · ${selectedTarget.geo.place}` : ""}</CardDescription>
            </CardHeader>
            <CardContent>
              <ul className="space-y-1 text-xs">
                {selectedTarget.links.map((link) => (
                  <li key={link.node} className="flex items-start gap-2">
                    {link.skipped ? <span className="mt-0.5 h-3.5 w-3.5 rounded-full bg-muted-foreground/40" /> : link.ok ? <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 text-success" /> : <XCircle className="mt-0.5 h-3.5 w-3.5 text-destructive" />}
                    <span className="min-w-0 flex-1"><span className="block truncate">{nodeById[link.node]?.name || link.node}</span>{!link.ok && link.error && <span className="block break-all text-muted-foreground">{link.error}</span>}</span>
                    <span className="shrink-0 tabular-nums text-muted-foreground">{link.skipped ? "—" : link.ok ? fmtMs(link.latencyMs) : tx("失败", "failed")}</span>
                  </li>
                ))}
                {!selectedTarget.links.length && <li className="text-muted-foreground">{tx("还没有结果", "No results yet")}</li>}
              </ul>
            </CardContent>
          </Card>
        )}
      </div>
    </div>
  );
}
