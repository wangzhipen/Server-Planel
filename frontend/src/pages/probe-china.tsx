import { useEffect, useMemo, useState } from "react";
import { geoArea, geoContains, geoMercator, geoPath } from "d3-geo";
import type { Feature, FeatureCollection, Geometry } from "geojson";
import { CheckCircle2, Gauge, Loader2, Play, RefreshCw, Server, Zap } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { fmtMs, kindLabel, type ProbeSpec } from "./probe-parts";

type GeoPoint = { lat: number; lon: number; place?: string };
type MapNode = { id: string; name: string; kind: string; online: boolean; geo?: GeoPoint };
type MapLink = { node: string; ok: boolean; skipped?: boolean; latencyMs: number; error?: string; at: string };
type MapCheck = { id: string; name: string; kind: string; target: string; state: string; enabled: boolean; links: MapLink[] };
type MapView = { nodes: MapNode[]; checks: MapCheck[] };
type Province = Feature<Geometry, { name: string; adcode?: number; center?: [number, number] }>;

const WIDTH = 640;
const HEIGHT = 480;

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

type NodeResult = { node: MapNode; ok: boolean; skipped?: boolean; ms: number; error?: string; province?: Province };

/** ChinaQuality: one target seen from every node, drawn over China like a speed test result. */
export function ChinaQuality({ tick, onRefresh }: { tick: number; onRefresh: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [china, setChina] = useState<Province[] | null>(chinaCache);
  const [data, setData] = useState<MapView | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [checkId, setCheckId] = useState("");
  const [running, setRunning] = useState(false);
  const [hover, setHover] = useState<{ province: Province; x: number; y: number } | null>(null);
  const [scope, setScope] = useState<"china" | "abroad">("china");

  useEffect(() => { if (!china) void loadChina().then(setChina).catch(() => setError(tx("中国地图数据加载失败", "Could not load the map of China"))); }, [china, tx]);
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

  const checks = useMemo(() => (data?.checks || []).filter((check) => check.enabled), [data]);
  const check = checks.find((item) => item.id === checkId) || checks.find((item) => item.links.some((link) => !link.skipped)) || checks[0];
  const nodes = data?.nodes || [];

  const projection = useMemo(() => {
    const land = (china || []).filter((province) => province.geometry.type !== "MultiLineString");
    return geoMercator().fitExtent([[12, 12], [WIDTH - 12, HEIGHT - 12]], { type: "FeatureCollection", features: land.length ? land : [] } as FeatureCollection);
  }, [china]);
  const path = useMemo(() => geoPath(projection), [projection]);

  const results: NodeResult[] = useMemo(() => {
    if (!check) return [];
    return check.links.map((link) => {
      const node = nodes.find((item) => item.id === link.node) || { id: link.node, name: link.node, kind: "", online: false };
      const province = node.geo && china ? china.find((item) => item.geometry.type !== "MultiLineString" && geoContains(item, [node.geo!.lon, node.geo!.lat])) : undefined;
      return { node, ok: link.ok, skipped: link.skipped, ms: link.latencyMs, error: link.error, province };
    });
  }, [check, nodes, china]);

  const ran = results.filter((result) => !result.skipped);
  const ok = ran.filter((result) => result.ok);
  const average = ok.length ? ok.reduce((sum, result) => sum + result.ms, 0) / ok.length : undefined;
  const fastest = ok.length ? ok.reduce((best, result) => (result.ms < best.ms ? result : best)) : undefined;
  const successRate = ran.length ? (ok.length / ran.length) * 100 : undefined;
  const online = nodes.filter((node) => node.online && node.kind !== "public").length;

  // Each province's colour: its best result, or red when every node there failed.
  const byProvince = useMemo(() => {
    const out = new Map<string, NodeResult[]>();
    for (const result of ran) if (result.province) out.set(result.province.properties.name, [...(out.get(result.province.properties.name) || []), result]);
    return out;
  }, [ran]);
  const fill = (province: Province) => {
    const list = byProvince.get(province.properties.name);
    if (!list?.length) return "hsl(var(--muted))";
    const good = list.filter((result) => result.ok);
    return good.length ? shade(Math.min(...good.map((result) => result.ms))) : FAIL;
  };

  const regionRows = REGIONS.map((region) => {
    const list = ran.filter((result) => regionOf(result.province?.properties.adcode)?.id === region.id);
    const good = list.filter((result) => result.ok);
    return { region, count: list.length, failed: list.length - good.length, fastest: good.length ? Math.min(...good.map((result) => result.ms)) : undefined, average: good.length ? good.reduce((sum, result) => sum + result.ms, 0) / good.length : undefined };
  });
  const abroad = ran.filter((result) => !result.province);

  const runNow = async () => {
    if (!check) return;
    setRunning(true);
    try {
      await v8Api.runProbeCheck(check.id);
      await load();
      onRefresh();
    } catch (err) {
      toast(tx("检测失败", "Probe failed"), errorMessage(err, t));
    } finally {
      setRunning(false);
    }
  };

  const seconds = (ms?: number) => (ms === undefined ? "—" : `${(ms / 1000).toFixed(3)}s`);
  const stats: Array<{ label: string; value: string; unit?: string; note: string; icon: typeof Gauge; tone?: string }> = [
    { label: tx("平均响应时间", "Average response"), value: average === undefined ? "—" : String(Math.round(average)), unit: average === undefined ? undefined : "ms", note: tx("多节点均值", "All nodes"), icon: Gauge },
    { label: tx("最快节点", "Fastest node"), value: fastest ? String(Math.round(fastest.ms)) : "—", unit: fastest ? "ms" : undefined, note: fastest?.node.name || tx("暂无", "None yet"), icon: Zap },
    { label: tx("成功率", "Success rate"), value: successRate === undefined ? "—" : successRate.toFixed(successRate === 100 || successRate === 0 ? 0 : 1), unit: successRate === undefined ? undefined : "%", note: ran.length ? tx("{ok}/{n} 个节点成功", "{ok} of {n} nodes OK", { ok: ok.length, n: ran.length }) : tx("暂无结果", "No results"), icon: CheckCircle2, tone: successRate !== undefined && successRate < 100 ? "text-destructive" : undefined },
    { label: tx("在线节点", "Nodes online"), value: String(online), note: tx("参与 {n} 个", "{n} took part", { n: ran.length }), icon: Server },
  ];

  return (
    <section className="overflow-hidden rounded-2xl border bg-card shadow-sm">
      <div className="flex flex-wrap items-center gap-3 border-b bg-gradient-to-r from-success/[0.06] to-transparent px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 className="text-lg font-semibold">{tx("网站访问质量", "Site reachability")}</h2>
          <p className="text-xs text-muted-foreground">{check ? `${kindLabel(check.kind as ProbeSpec["kind"], tx)} · ${check.target}` : tx("多节点、多地区的拨测结果", "Probe results from every node and region")}</p>
        </div>
        {checks.length > 0 && (
          <select aria-label={tx("选择拨测目标", "Choose a probe")} className="h-9 max-w-[16rem] rounded-md border bg-background px-2 text-sm" value={check?.id || ""} onChange={(event) => setCheckId(event.target.value)}>
            {checks.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
        )}
        <Button size="sm" variant="outline" disabled={!check || running} onClick={() => void runNow()}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("立即检测", "Run now")}</Button>
        <Button size="icon" variant="ghost" className="h-9 w-9" aria-label={t("common.refresh")} onClick={() => { void load(); onRefresh(); }}><RefreshCw className={cn("h-4 w-4", loading && "animate-spin")} /></Button>
        {check && <span className={cn("inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs", ran.length && ok.length === ran.length ? "bg-success/10 text-success" : ran.length ? "bg-destructive/10 text-destructive" : "bg-muted text-muted-foreground")}><span className="h-1.5 w-1.5 rounded-full bg-current" />{!ran.length ? tx("等待检测", "Waiting") : ok.length === ran.length ? tx("检测完成", "All good") : tx("部分失败", "Some failed")}</span>}
      </div>

      {error && <p role="alert" className="px-5 pt-3 text-sm text-destructive">{error}</p>}
      {!checks.length && data ? (
        <p className="px-5 py-12 text-center text-sm text-muted-foreground">{tx("还没有定时拨测。新建一个后，这里会按地区显示访问质量。", "No probes yet. Once you add one, its reachability shows here by region.")}</p>
      ) : (
        <>
          <div className="grid grid-cols-2 border-b lg:grid-cols-4">
            {stats.map((stat, index) => (
              <div key={stat.label} className={cn("px-5 py-4", index % 2 === 1 && "border-l", index >= 2 && "border-t lg:border-t-0", index >= 1 && "lg:border-l")}>
                <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><stat.icon className="h-3.5 w-3.5" />{stat.label}</p>
                <p className={cn("mt-1 flex items-baseline gap-1 text-2xl font-semibold tabular-nums", stat.tone)}>{stat.value}{stat.unit && <span className="text-xs font-normal text-muted-foreground">{stat.unit}</span>}</p>
                <p className="truncate text-[11px] text-success">{stat.note}</p>
              </div>
            ))}
          </div>

          <div className="grid gap-0 lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
            <div className="relative border-b p-4 lg:border-b-0 lg:border-r">
              <p className="mb-1 text-sm font-medium">{tx("中国地区", "China")}</p>
              {!china ? <div className="flex h-64 items-center justify-center"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : (
                <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} className="block h-auto w-full" role="img" aria-label={tx("中国地区访问质量", "Reachability across China")} onPointerLeave={() => setHover(null)}>
                  {china.map((province) => province.geometry.type === "MultiLineString"
                    ? <path key="jd" d={path(province) || ""} fill="none" stroke="hsl(var(--muted-foreground))" strokeWidth={1} strokeOpacity={0.6} />
                    : (
                      <path key={province.properties.name} d={path(province) || ""} fill={fill(province)} stroke="hsl(var(--card))" strokeWidth={0.8} className="transition-opacity hover:opacity-80"
                        onPointerMove={(event) => { const box = (event.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect(); setHover({ province, x: event.clientX - box.left, y: event.clientY - box.top }); }} />
                    ))}
                  {ran.map((result) => {
                    const point = result.node.geo && result.province ? projection([result.node.geo.lon, result.node.geo.lat]) : null;
                    return point ? <circle key={result.node.id} cx={point[0]} cy={point[1]} r={4} fill="hsl(var(--card))" stroke={result.ok ? "hsl(142 64% 28%)" : FAIL} strokeWidth={2}><title>{`${result.node.name}: ${result.ok ? fmtMs(result.ms) : tx("失败", "failed")}`}</title></circle> : null;
                  })}
                </svg>
              )}
              {hover && (() => {
                const list = byProvince.get(hover.province.properties.name) || [];
                return (
                  <div className="pointer-events-none absolute z-10 min-w-[9rem] rounded-lg border bg-card px-3 py-2 text-xs shadow-lg" style={{ left: Math.min(hover.x + 24, 9999), top: hover.y + 20 }}>
                    <p className="font-medium">{hover.province.properties.name}</p>
                    {list.length ? list.map((result) => <p key={result.node.id} className="flex justify-between gap-3"><span className="truncate">{result.node.name}</span><span className={cn("tabular-nums", !result.ok && "text-destructive")}>{result.ok ? fmtMs(result.ms) : tx("失败", "failed")}</span></p>) : <p className="text-muted-foreground">{tx("这里没有拨测节点", "No probe node here")}</p>}
                  </div>
                );
              })()}
              <div className="mt-2 flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
                {[[shade(50), "< 60 ms"], [shade(120), "< 150 ms"], [shade(300), "< 400 ms"], [shade(800), tx("较慢", "Slow")], [FAIL, tx("失败", "Failed")], ["hsl(var(--muted))", tx("无节点", "No node")]].map(([color, label]) => <span key={label} className="inline-flex items-center gap-1"><span className="h-2.5 w-2.5 rounded-sm" style={{ background: color }} />{label}</span>)}
              </div>
            </div>

            <div className="p-4">
              <div className="mb-2 flex items-center justify-between gap-2">
                <p className="text-sm font-medium">{tx("地区响应", "By region")}</p>
                <div className="inline-flex rounded-md bg-muted p-0.5 text-xs">
                  {(["china", "abroad"] as const).map((value) => <button key={value} type="button" aria-pressed={scope === value} onClick={() => setScope(value)} className={cn("rounded px-2 py-0.5", scope === value ? "bg-card font-medium shadow-sm" : "text-muted-foreground")}>{value === "china" ? tx("中国地区", "China") : tx("海外 / 未定位", "Abroad / unplaced")}</button>)}
                </div>
              </div>
              <table className="w-full text-sm">
                <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-1.5 font-normal">{scope === "china" ? tx("区域", "Region") : tx("节点", "Node")}</th><th className="text-right font-normal">{scope === "china" ? tx("最快响应", "Fastest") : tx("响应", "Response")}</th><th className="text-right font-normal">{scope === "china" ? tx("平均响应", "Average") : tx("位置", "Place")}</th></tr></thead>
                <tbody className="divide-y">
                  {scope === "china" ? regionRows.map((row) => (
                    <tr key={row.region.id} className={cn(!row.count && "text-muted-foreground/60")}>
                      <td className="py-2">{tx(row.region.zh, row.region.en)}{row.count > 0 && <span className="ml-1.5 text-[11px] text-muted-foreground">{tx("{n} 个节点", "{n} nodes", { n: row.count })}</span>}</td>
                      <td className={cn("text-right tabular-nums", row.fastest !== undefined && "text-success")}>{row.failed && row.fastest === undefined ? <span className="text-destructive">{tx("失败", "failed")}</span> : seconds(row.fastest)}</td>
                      <td className={cn("text-right tabular-nums", row.average !== undefined && "text-success")}>{seconds(row.average)}</td>
                    </tr>
                  )) : abroad.length ? abroad.map((result) => (
                    <tr key={result.node.id}>
                      <td className="py-2">{result.node.name}</td>
                      <td className={cn("text-right tabular-nums", result.ok ? "text-success" : "text-destructive")}>{result.ok ? seconds(result.ms) : tx("失败", "failed")}</td>
                      <td className="max-w-[10rem] truncate text-right text-xs text-muted-foreground">{result.node.geo?.place || tx("未定位", "Unplaced")}</td>
                    </tr>
                  )) : <tr><td colSpan={3} className="py-6 text-center text-xs text-muted-foreground">{tx("所有参与的节点都在国内", "Every node that took part is in China")}</td></tr>}
                </tbody>
              </table>
              {ran.some((result) => !result.ok) && (
                <div className="mt-3 space-y-1 rounded-lg bg-destructive/5 p-2 text-xs">
                  {ran.filter((result) => !result.ok).map((result) => <p key={result.node.id} className="break-all"><span className="font-medium">{result.node.name}</span>{result.error ? `: ${result.error}` : ""}</p>)}
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </section>
  );
}
