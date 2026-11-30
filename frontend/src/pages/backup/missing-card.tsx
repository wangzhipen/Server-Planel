// The backup center's list of data nothing backs up, with a one-click daily backup.
import "@/i18n/pages/backup-missing";
import { useRef, useState } from "react";
import { EyeOff, Loader2, PackageSearch, Plus, RefreshCw } from "lucide-react";
import { v8Api, type V8BackupPolicy } from "@/api/v8";
import { HostLink } from "@/components/host-link";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { hostDisplayName } from "@/lib/host-name";
import { covered, foundKey, policyFor, scanHost, type Found, type Unchecked } from "@/pages/backup/missing-scan";

const IGNORED = "server-panel-backup-missing-ignored";

function readIgnored(): string[] {
  try {
    const value = JSON.parse(localStorage.getItem(IGNORED) || "[]");
    return Array.isArray(value) ? value.map(String) : [];
  } catch {
    return [];
  }
}

type Host = { id: string; name?: string; address?: string; os?: string };
type Result = { at: string; hosts: number; found: Found[]; unchecked: Unchecked[] };
// Kept while the page is open, so leaving the tab and coming back does not ask every host again.
let last: Result | null = null;

export function BackupMissingCard({ hosts, policies, onAdded, onNavigate }: { hosts: Host[]; policies: V8BackupPolicy[]; onAdded: () => void; onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [result, setResult] = useState<Result | null>(last);
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);
  const [busy, setBusy] = useState("");
  const [ignored, setIgnored] = useState<string[]>(readIgnored);
  const [showIgnored, setShowIgnored] = useState(false);
  const running = useRef(false);

  const scan = async () => {
    if (running.current) return;
    running.current = true;
    const next: Result = { at: "", hosts: hosts.length, found: [], unchecked: [] };
    const queue = [...hosts];
    let done = 0;
    setProgress({ done, total: next.hosts });
    try {
      await Promise.all(Array.from({ length: 4 }, async () => {
        for (let host = queue.shift(); host; host = queue.shift()) {
          const part = await scanHost(host.id, !/windows/i.test(host.os || ""));
          next.found.push(...part.found);
          next.unchecked.push(...part.unchecked);
          done += 1;
          setProgress({ done, total: next.hosts });
        }
      }));
      next.at = new Date().toISOString();
      last = next;
      setResult(next);
    } finally {
      running.current = false;
      setProgress(null);
    }
  };

  const sources = policies.filter((item) => item.enabled).map((item) => item.source);
  const bare = (result?.found || []).filter((item) => !covered(item, sources));
  const hidden = bare.filter((item) => ignored.includes(foundKey(item)));
  const missing = bare.filter((item) => !ignored.includes(foundKey(item))).sort((left, right) => left.kind.localeCompare(right.kind) || left.name.localeCompare(right.name));
  const hostName = (id: string) => hostDisplayName(id, hosts.length ? hosts : undefined, t);
  const setIgnore = (list: string[]) => {
    setIgnored(list);
    try { localStorage.setItem(IGNORED, JSON.stringify(list)); } catch { /* only remembered for now */ }
  };
  const add = async (items: Found[], key: string) => {
    setBusy(key);
    let count = 0;
    for (const item of items) {
      try {
        const policy = policyFor(item, tx);
        if (item.kind === "volume") {
          const name = policy.name;
          policy.name = t("backupMissing.policyVolume", { name });
          policy.source.name = t("backupMissing.sourceVolume", { name });
        }
        await v8Api.createBackupPolicy(policy);
        count += 1;
      } catch (error) {
        toast(t("backupMissing.addFailed", { name: item.name, error: errorMessage(error, t) }));
      }
    }
    if (count) toast(items.length === 1 ? t("backupMissing.added", { name: items[0].name }) : t("backupMissing.addedAll", { n: count }));
    setBusy("");
    onAdded();
  };
  const unchecked = result?.unchecked || [];
  const status = progress ? t("backupMissing.scanning", progress) : result ? t("backupMissing.checked", { time: formatTimestamp(result.at), hosts: result.hosts, found: result.found.length }) : hosts.length ? "" : t("backupMissing.noHosts");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2"><PackageSearch className="h-4 w-4 text-primary" />{t("backupMissing.title")}{missing.length > 0 && <Badge variant="warning">{t("backupMissing.count", { n: missing.length })}</Badge>}</CardTitle>
        <CardDescription>{t("backupMissing.intro")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" disabled={Boolean(progress) || !hosts.length} onClick={() => void scan()}>{progress ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{result ? t("backupMissing.again") : t("backupMissing.scan")}</Button>
          {missing.length > 1 && <Button size="sm" disabled={Boolean(busy || progress)} onClick={() => void add(missing, "all")}>{busy === "all" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("backupMissing.addAll", { n: missing.length })}</Button>}
          <span className="text-sm text-muted-foreground" role="status">{status}</span>
        </div>
        {result && !progress && bare.length === 0 && (result.found.length > 0 ? <p className="text-sm text-success">{t("backupMissing.allCovered")}</p> : !unchecked.length && <p className="text-sm text-muted-foreground">{t("backupMissing.nothing")}</p>)}
        {missing.map((item) => {
          const key = foundKey(item);
          return (
            <div key={key} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center md:justify-between">
              <div className="min-w-0 space-y-1">
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium"><span className="break-all">{item.name}</span><Badge variant="outline">{t(`backupMissing.${item.kind}`)}</Badge></p>
                <p className="break-all text-xs text-muted-foreground"><HostLink hostId={item.hostId} name={hostName(item.hostId)} />{" · "}{item.kind === "database" ? (item.engine === "mysql" ? "MySQL / MariaDB" : "PostgreSQL") : item.path}{item.kind === "volume" && <>{" · "}{item.usedBy.length ? t("backupMissing.usedBy", { names: item.usedBy.join(", ") }) : t("backupMissing.unused")}{item.size && ` · ${item.size}`}</>}</p>
              </div>
              <div className="flex shrink-0 gap-2">
                <Button size="sm" disabled={Boolean(busy || progress)} onClick={() => void add([item], key)}>{busy === key ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("backupMissing.add")}</Button>
                <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => setIgnore([...ignored, key])}><EyeOff className="h-4 w-4" />{t("backupMissing.ignore")}</Button>
              </div>
            </div>
          );
        })}
        {missing.some((item) => item.kind === "volume") && <p className="text-xs text-muted-foreground">{t("backupMissing.volumeHint")}</p>}
        {hidden.length > 0 && <div className="space-y-1 text-sm text-muted-foreground">
          <PlainButton type="button" className="underline-offset-2 hover:underline" aria-expanded={showIgnored} onClick={() => setShowIgnored(!showIgnored)}>{t("backupMissing.ignored", { n: hidden.length })}</PlainButton>
          {showIgnored && hidden.map((item) => <div key={foundKey(item)} className="flex flex-wrap items-center gap-2"><span className="break-all">{item.name}</span><Badge variant="outline">{t(`backupMissing.${item.kind}`)}</Badge><span className="text-xs">{hostName(item.hostId)}</span><Button size="sm" variant="ghost" onClick={() => setIgnore(ignored.filter((value) => value !== foundKey(item)))}>{t("backupMissing.restore")}</Button></div>)}
        </div>}
        {unchecked.length > 0 && !progress && <div className="space-y-1 rounded-lg border border-dashed p-3 text-sm">
          <p className="font-medium">{t("backupMissing.unchecked")}</p>
          {unchecked.map((item, index) => <p key={index} className="flex flex-wrap items-center gap-x-2 text-muted-foreground"><HostLink hostId={item.hostId} name={hostName(item.hostId)} /><span>{t(`backupMissing.what.${item.what}`)}</span>{item.what === "login" && <Button size="sm" variant="ghost" onClick={() => onNavigate(`/hosts/${encodeURIComponent(item.hostId)}/database`)}>{t("backupMissing.connect")}</Button>}</p>)}
        </div>}
      </CardContent>
    </Card>
  );
}
