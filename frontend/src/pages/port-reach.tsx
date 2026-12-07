import { useEffect, useState } from "react";
import { Radar } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { NodePicker, ResultTable, type ProbeNode, type ProbeResult } from "./probe-parts";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/port-reach";

/** Addresses only reachable inside a network: a probe from outside cannot test them. */
export function isPrivateAddress(address: string) {
  const value = address.trim().toLowerCase().replace(/^\[|\]$/g, "");
  if (value === "localhost" || value === "::1" || value.startsWith("fe80:") || /^f[cd][0-9a-f]{2}:/.test(value)) return true;
  const parts = value.split(".").map(Number);
  if (parts.length !== 4 || parts.some((part) => !Number.isInteger(part) || part < 0 || part > 255)) return false;
  const [a, b] = parts;
  return a === 10 || a === 127 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 100 && b >= 64 && b <= 127) || (a === 169 && b === 254);
}

/** Nodes that can test a host from the outside: never the host itself. */
export function outsideNodes(nodes: ProbeNode[], hostId?: string) {
  return nodes.filter((node) => node.online && node.id !== hostId);
}

/** The first choice: the panel and the other own nodes; public ones cost quota and are opt-in. */
export function defaultReachNodes(nodes: ProbeNode[]) {
  return nodes.filter((node) => node.kind !== "public").map((node) => node.id);
}

export type ReachVerdict = "open" | "closed" | "partial" | "none";

export function reachVerdict(results: ProbeResult[]): ReachVerdict {
  const ran = results.filter((result) => !result.skipped);
  if (!ran.length) return "none";
  const ok = ran.filter((result) => result.ok).length;
  return ok === ran.length ? "open" : ok === 0 ? "closed" : "partial";
}

/**
 * Whether a listening port can be reached from outside the host: a TCP
 * connection from the panel and other probe nodes to the host's address.
 */
export function PortReach({ hostId, address, port, localOnly }: { hostId?: string; address: string; port: number; localOnly: boolean }) {
  const { t } = useI18n();
  const nodesQuery = useV8Query((signal) => v8Api.getProbeNodes({ signal }).then((response) => (response.nodes || []) as ProbeNode[]), [], { passSignal: true, dedupKey: "probe-nodes-reach" });
  const nodes = outsideNodes(nodesQuery.data || [], hostId);
  const [target, setTarget] = useState(address);
  const [chosen, setChosen] = useState<string[] | null>(null);
  const [results, setResults] = useState<ProbeResult[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => { setTarget(address); }, [address]);
  useEffect(() => { setResults(null); setError(""); }, [target, port]);
  const selected = (chosen || defaultReachNodes(nodes)).filter((id) => nodes.some((node) => node.id === id));
  const privateTarget = isPrivateAddress(target);
  const run = async () => {
    setBusy(true); setError(""); setResults(null);
    try {
      const response = await v8Api.runProbeTest({ spec: { kind: "tcp", target: target.trim(), port, timeout: 5 }, nodes: selected });
      if (!response.success) throw responseError(response, t);
      setResults((response.results || []) as ProbeResult[]);
    } catch (cause) {
      setError(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  };
  const verdict = results ? reachVerdict(results) : null;
  return (
    <div className="space-y-2 rounded-lg border border-border/70 p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{t("portReach.reachableFromOutsideOn", { port: String(port) })}</span>
        <Input value={target} onChange={(event) => setTarget(event.target.value.trim())} aria-label={t("portReach.publicAddress")} placeholder={t("portReach.publicIpOrDomain")} className="h-8 w-48 rounded-md border bg-background px-2 font-mono text-sm" />
        <Button size="sm" variant="outline" disabled={busy || !target || !selected.length} onClick={() => void run()}><Radar className="mr-1 h-3.5 w-3.5" />{busy ? t("portReach.checking") : t("portReach.checkFromProbeNodes")}</Button>
      </div>
      {localOnly && <p className="text-xs text-warning">{t("portReach.thisPortListensOn")}</p>}
      {privateTarget && <p className="text-xs text-muted-foreground">{t("portReach.isAPrivateAddress", { address: target })}</p>}
      {nodesQuery.data && !nodes.length && <p className="text-xs text-muted-foreground">{t("portReach.noProbeNodesAre")}</p>}
      {nodes.length > 0 && <NodePicker nodes={nodes} value={selected} onChange={setChosen} kind="tcp" />}
      {error && <p className="text-xs text-destructive">{error}</p>}
      {verdict && (
        <p className={verdict === "open" ? "text-success" : verdict === "partial" ? "text-warning" : "text-destructive"}>
          {verdict === "open" ? t("portReach.everyNodeConnected")
            : verdict === "partial" ? t("portReach.someNodesCouldNot")
            : verdict === "closed" ? t("portReach.noNodeConnectedCheck")
            : t("portReach.noNodeRanThe")}
        </p>
      )}
      {results && results.length > 0 && <ResultTable kind="tcp" results={results} />}
    </div>
  );
}
