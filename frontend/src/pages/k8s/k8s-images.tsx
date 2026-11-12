import { useMemo, useState } from "react";
import { Search } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { useK8sLive } from "./k8s-data";
import type { K8sCluster, K8sObject } from "./k8s-format";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";
const HISTORY_KEY = "k8s-image-history";

type Mirrors = { known: boolean; registries: Record<string, string>; suggested: string };
type Found = { name: string; description?: string; source: string; official?: boolean };

function readHistory(): string[] {
  try {
    const value = JSON.parse(window.localStorage.getItem(HISTORY_KEY) || "[]");
    return Array.isArray(value) ? value.filter((item) => typeof item === "string") : [];
  } catch {
    return [];
  }
}

/** Keeps the images of a submitted change at the top of the suggestions. */
export function rememberImages(images: string[]) {
  try {
    const next = [...images.filter(Boolean), ...readHistory()].filter((item, index, all) => all.indexOf(item) === index).slice(0, 30);
    window.localStorage.setItem(HISTORY_KEY, JSON.stringify(next));
  } catch {
    // Suggestions only; nothing to do without storage.
  }
}

/** The registry an image is pulled from ("" for Docker Hub without a prefix). */
export function imageRegistry(image: string) {
  const first = image.split("/")[0];
  return image.includes("/") && (first.includes(".") || first.includes(":") || first === "localhost") ? first : "";
}

/** The image without its tag or digest (a registry port stays). */
export function withoutTag(image: string) {
  const name = image.split("@")[0];
  const colon = name.lastIndexOf(":");
  return colon > name.lastIndexOf("/") ? name.slice(0, colon) : name;
}

/** A Docker Hub image written with a mirror's prefix (nginx → mirror/library/nginx). */
export function withMirror(image: string, mirror: string) {
  return `${mirror}/${image.includes("/") ? image : `library/${image}`}`;
}

/**
 * The image field: suggestions from images running in the cluster and the
 * ones used before, a search of the pull secret's registries and Docker Hub
 * (with their tags), and the cluster's mirror for Docker Hub images: when
 * the cluster has none configured, an image without a registry is completed
 * with a mirror (and can be put back).
 */
export function ImageInput({ cluster, namespace, pullSecret, value, onChange }: {
  cluster: K8sCluster; namespace: string; pullSecret: string; value: string; onChange: (value: string) => void;
}) {
  const pods = useK8sLive(cluster.id, "pods", "");
  const mirrors = useV8Query(`k8s-mirrors:${cluster.id}`, async (signal) => (await v8Api.getK8sMirrors(cluster.id, { signal })).mirrors as Mirrors, [cluster.id], { staleWhileRevalidate: true });
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<{ images: Found[]; notes: string[] } | null>(null);
  const [tags, setTags] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [completedFrom, setCompletedFrom] = useState("");
  const suggestions = useMemo(() => {
    const running = pods.items.flatMap((pod: K8sObject) => (pod.spec?.containers || []).map((container: K8sObject) => String(container.image || "")));
    return [...readHistory(), ...running].filter((item, index, all) => item && all.indexOf(item) === index).slice(0, 60);
  }, [pods.items]);
  const listID = `k8s-images-${cluster.id}`;
  const image = value.trim();
  const hubMirror = mirrors.data?.registries?.["docker.io"];
  const fromHub = image !== "" && imageRegistry(image) === "";
  const search = async () => {
    setBusy(true);
    setTags(null);
    try {
      const response = await v8Api.searchK8sImages(cluster.id, { query: { q: query.trim() || withoutTag(image), namespace, secret: pullSecret } });
      setFound({ images: (response.images || []) as Found[], notes: response.notes || [] });
    } catch (reason) {
      setFound({ images: [], notes: [String(reason)] });
    } finally {
      setBusy(false);
    }
  };
  const pick = async (name: string) => {
    onChange(name);
    setFound(null);
    try {
      const response = await v8Api.listK8sImageTags(cluster.id, { query: { image: name, namespace, secret: pullSecret } });
      setTags(response.tags || []);
    } catch {
      setTags([]);
    }
  };
  // No Docker Hub mirror in the cluster: complete the image with one.
  const complete = () => {
    const data = mirrors.data;
    if (!fromHub || !data || hubMirror || image.startsWith(data.suggested)) return;
    setCompletedFrom(image);
    onChange(withMirror(image, data.suggested));
  };
  return (
    <div className="block space-y-1 text-sm">
      <span className="font-medium">{localize("镜像", "Image")}</span>
      <div className="flex gap-1">
        <Input className={`w-auto ${field}`} list={listID} value={value} placeholder="nginx:1.27" onBlur={complete} onChange={(event) => { setCompletedFrom(""); onChange(event.target.value); }} />
        <Button type="button" size="sm" variant="outline" className="h-9 shrink-0" onClick={() => { setSearching(!searching); setQuery(withoutTag(image)); }} aria-label={localize("搜索镜像", "Search images")}><Search className="h-4 w-4" /></Button>
      </div>
      <datalist id={listID}>{suggestions.map((item) => <option key={item} value={item} />)}</datalist>
      {completedFrom && (
        <span className="block text-xs text-muted-foreground">
          {localize("集群没有为 Docker Hub 配置加速，已补全为加速地址。", "The cluster has no Docker Hub mirror; the image now uses one.")}{" "}
          <PlainButton type="button" className="text-primary" onClick={() => { onChange(completedFrom); setCompletedFrom(""); }}>{localize("改回原样", "Undo")}</PlainButton>
        </span>
      )}
      {!completedFrom && fromHub && hubMirror && <span className="block text-xs text-muted-foreground">{localize("从 Docker Hub 拉取，集群已配置加速（{mirror}）。", "From Docker Hub through the cluster's mirror ({mirror}).", { mirror: hubMirror })}</span>}
      {!completedFrom && !fromHub && <span className="block text-xs text-muted-foreground">{localize("例如 nginx:1.27；可以从下拉建议里选集群里在用的或用过的镜像。", "e.g. nginx:1.27; suggestions list images in use and used before.")}</span>}
      {searching && (
        <div className="space-y-2 rounded-lg border p-2">
          <div className="flex gap-1">
            <Input className={`w-auto ${field}`} value={query} placeholder={localize("镜像名称，例如 redis", "Image name, e.g. redis")} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void search(); } }} />
            <Button type="button" size="sm" className="h-9 shrink-0" disabled={busy} onClick={search}>{localize("搜索", "Search")}</Button>
          </div>
          <p className="text-xs text-muted-foreground">{pullSecret ? localize("在凭据 {secret} 的仓库和 Docker Hub 里搜索。", "Searching the registries of {secret} and Docker Hub.", { secret: pullSecret }) : localize("在 Docker Hub 里搜索；选择了镜像拉取凭据时也会搜索私有仓库。", "Searching Docker Hub; pick a pull secret to search a private registry too.")}</p>
          {found && (
            <div className="max-h-56 space-y-1 overflow-auto">
              {found.images.map((item) => (
                <PlainButton key={`${item.source}:${item.name}`} type="button" onClick={() => pick(item.name)} className="block w-full rounded-md px-2 py-1 text-left hover:bg-muted">
                  <span className="font-mono text-xs">{item.name}</span>
                  {item.official && <span className="ml-1 text-micro text-success">{localize("官方", "official")}</span>}
                  <span className="ml-1 text-micro text-muted-foreground">{item.source}</span>
                  {item.description && <span className="block truncate text-micro text-muted-foreground">{item.description}</span>}
                </PlainButton>
              ))}
              {found.images.length === 0 && <p className="text-xs text-muted-foreground">{localize("没有找到", "Nothing found")}</p>}
              {found.notes.map((note) => <p key={note} className="text-micro text-warning">{note}</p>)}
            </div>
          )}
          {tags && (
            <label className="block space-y-1">
              <span className="text-xs">{localize("选择版本（标签）", "Pick a tag")}</span>
              <Select className={`w-auto ${field}`} value="" onChange={(event) => { if (event.target.value) { onChange(`${withoutTag(image)}:${event.target.value}`); setSearching(false); setTags(null); } }}>
                <option value="">{tags.length ? localize("选择…", "Choose…") : localize("读不到标签，请手动填写", "No tags found; type one")}</option>
                {tags.map((tag) => <option key={tag} value={tag}>{tag}</option>)}
              </Select>
            </label>
          )}
        </div>
      )}
    </div>
  );
}
