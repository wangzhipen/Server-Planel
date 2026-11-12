// What the network views share: the network data and how to load it.
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import type { K8sCluster } from "@/pages/k8s/k8s-format";

export const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Controller = { name: string; namespace: string; class: string; type: string; httpNodePort?: number; httpsNodePort?: number; external?: string[] };

type Route = { domain: string; namespace: string; ingress: string; target: string; https: boolean; cert?: string };

export type Addon = { id: string; name: string; version: string; namespace: string; zh: string; en: string; state: "missing" | "installing" | "ready" | "degraded" | "foreign"; ready?: string; task?: string; installed?: string; upgradable?: boolean };

type Exposed = { namespace: string; name: string; type: string; ports: Array<{ name?: string; port: number; nodePort?: number; protocol: string }>; external?: string[] };

export type Network = {
  path: "A" | "B" | "C"; controllers: Controller[]; classes: string[]; defaultClass?: string; addons: Addon[];
  issuers: Array<{ name: string; ready: boolean; message?: string }>;
  panel?: { hostId: string; installed: boolean; owns80: boolean; routes: Route[] };
  exposed: Exposed[]; nodes: string[];
};

export const ISSUER = "sp-letsencrypt";

export const networkKey = (clusterId: string) => `k8s-network:${clusterId}`;

export function useNetwork(cluster: K8sCluster) {
  return useV8Query(networkKey(cluster.id), async (signal) => (await v8Api.getK8sNetwork(cluster.id, { signal })).network as Network, [cluster.id], { timeoutMs: 60_000, staleWhileRevalidate: true });
}
