import { EmptyState, LoadingState } from "@/components/ui/states";
import { useCallback, useEffect, useState } from "react";
import { Cloud, Loader2, Plus, RefreshCw, Trash2 } from "lucide-react";
import "@/i18n/pages/cloud-sync";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";

type CloudAccount = {
  id: string;
  name: string;
  provider: "aliyun" | "tencent" | "cloudflare";
  region?: string;
  accessKeyHint?: string;
  hasSecret: boolean;
  lastSyncAt?: string;
  lastStatus?: string;
  lastError?: string;
  instanceCount: number;
  dnsCount: number;
};

type CloudInstance = {
  instanceId: string;
  name: string;
  provider: string;
  region: string;
  publicIp?: string;
  privateIp?: string;
  spec?: string;
  status: string;
  expiresOn?: string;
  matchedHostId?: string;
  matchedHostName?: string;
};

type DNSRecord = {
  zone: string;
  name: string;
  type: string;
  content: string;
  ttl: number;
  proxied?: boolean;
};

type SyncResult = {
  accountId: string;
  provider: string;
  syncedAt: string;
  instances: CloudInstance[];
  dnsRecords: DNSRecord[];
  matchedHosts: number;
  backfilledProfiles: number;
};

export default function CloudSyncDialog({
  open,
  onOpenChange,
  onSynced,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSynced?: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [accounts, setAccounts] = useState<CloudAccount[]>([]);
  const [loading, setLoading] = useState(false);
  const [adding, setAdding] = useState(false);
  const [saving, setSaving] = useState(false);
  const [syncingId, setSyncingId] = useState("");
  const [lastResult, setLastResult] = useState<SyncResult | null>(null);
  const [draft, setDraft] = useState({
    name: "",
    provider: "aliyun" as "aliyun" | "tencent" | "cloudflare",
    region: "cn-hangzhou",
    accessKeyId: "",
    accessSecret: "",
  });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await v8Api.call<{ accounts: CloudAccount[] }>("GET", "/api/v8/system/cloud-sync/accounts");
      setAccounts(Array.isArray(res.accounts) ? res.accounts : []);
    } catch {
      setAccounts([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (open) void load();
  }, [open, load]);

  function providerLabel(p: string) {
    if (p === "aliyun") return t("cloudSync.providerAliyun");
    if (p === "tencent") return t("cloudSync.providerTencent");
    if (p === "cloudflare") return t("cloudSync.providerCloudflare");
    return p;
  }

  async function saveAccount() {
    setSaving(true);
    try {
      await v8Api.call("POST", "/api/v8/system/cloud-sync/accounts", {
        name: draft.name.trim(),
        provider: draft.provider,
        region: draft.provider === "cloudflare" ? "" : draft.region.trim(),
        accessKeyId: draft.provider === "cloudflare" ? "" : draft.accessKeyId.trim(),
        accessSecret: draft.accessSecret.trim(),
      });
      toast(t("cloudSync.saved"));
      setDraft({ name: "", provider: "aliyun", region: "cn-hangzhou", accessKeyId: "", accessSecret: "" });
      setAdding(false);
      await load();
    } catch (err) {
      toast(t("cloudSync.saveFailed"), errorMessage(err, t));
    } finally {
      setSaving(false);
    }
  }

  async function deleteAccount(account: CloudAccount) {
    const id = account.id;
    if (!(await confirm(t("cloudSync.deleteConfirm", { name: account.name }), { destructive: true, consequences: [t("cloudSync.deleteConsequence")] }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/system/cloud-sync/accounts/${encodeURIComponent(id)}`);
      toast(t("cloudSync.deleted"));
      await load();
    } catch (err) {
      toast(t("cloudSync.deleteFailed"), errorMessage(err, t));
    }
  }

  async function runSync(id: string) {
    setSyncingId(id);
    try {
      const res = await v8Api.call<{ result: SyncResult }>("POST", `/api/v8/system/cloud-sync/accounts/${encodeURIComponent(id)}/sync`);
      setLastResult(res.result);
      toast(t("cloudSync.syncDone", {
        instances: res.result.instances.length,
        matched: res.result.matchedHosts,
        backfilled: res.result.backfilledProfiles,
        dns: res.result.dnsRecords.length,
      }));
      await load();
      onSynced?.();
    } catch (err) {
      toast(t("cloudSync.syncFailed"), errorMessage(err, t));
    } finally {
      setSyncingId("");
    }
  }

  const canSave = draft.name.trim() && draft.accessSecret.trim() && (draft.provider === "cloudflare" || (draft.region.trim() && draft.accessKeyId.trim()));

  return (
    <>
    {confirmDialog}
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Cloud className="h-4 w-4 text-primary" />
            {t("cloudSync.title")}
          </DialogTitle>
          <DialogDescription>{t("cloudSync.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex justify-end">
            <Button size="sm" variant={adding ? "secondary" : "outline"} onClick={() => setAdding((v) => !v)}>
              <Plus className="h-4 w-4" />
              {t("cloudSync.addAccount")}
            </Button>
          </div>

          {adding && (
            <div className="grid gap-3 rounded-xl border bg-muted/20 p-3 sm:grid-cols-2">
              <Input placeholder={t("cloudSync.namePlaceholder")} value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
              <Select
                value={draft.provider}
                onChange={(e) => {
                  const provider = e.target.value as "aliyun" | "tencent" | "cloudflare";
                  setDraft({ ...draft, provider, region: provider === "tencent" ? "ap-guangzhou" : provider === "aliyun" ? "cn-hangzhou" : "" });
                }}
              >
                <option value="aliyun">{t("cloudSync.providerAliyun")}</option>
                <option value="tencent">{t("cloudSync.providerTencent")}</option>
                <option value="cloudflare">{t("cloudSync.providerCloudflare")}</option>
              </Select>
              {draft.provider !== "cloudflare" && (
                <>
                  <Input placeholder={t("cloudSync.regionPlaceholder")} value={draft.region} onChange={(e) => setDraft({ ...draft, region: e.target.value })} />
                  <Input placeholder={t("cloudSync.accessKey")} value={draft.accessKeyId} onChange={(e) => setDraft({ ...draft, accessKeyId: e.target.value })} />
                </>
              )}
              <Input
                type="password"
                className={draft.provider === "cloudflare" ? "sm:col-span-2" : undefined}
                placeholder={t("cloudSync.accessSecret")}
                value={draft.accessSecret}
                onChange={(e) => setDraft({ ...draft, accessSecret: e.target.value })}
              />
              <div className="flex items-center justify-end sm:col-span-2">
                <Button size="sm" disabled={!canSave || saving} onClick={() => void saveAccount()}>
                  {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t("cloudSync.save")}
                </Button>
              </div>
            </div>
          )}

          {loading && !accounts.length ? (
            <LoadingState className="py-6" />
          ) : !accounts.length ? (
            <EmptyState title={t("cloudSync.empty")} className="py-6" />
          ) : (
            <div className="space-y-2">
              {accounts.map((acc) => (
                <div key={acc.id} className="flex flex-wrap items-center gap-3 rounded-xl border p-3 text-sm">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{acc.name}</span>
                      <Badge variant="outline">{providerLabel(acc.provider)}</Badge>
                      {acc.region && <Badge variant="secondary">{acc.region}</Badge>}
                      {acc.accessKeyHint && <span className="font-mono text-xs text-muted-foreground">{acc.accessKeyHint}</span>}
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {t("cloudSync.lastSync")}: {acc.lastSyncAt ? formatTimestamp(acc.lastSyncAt) : t("cloudSync.never")}
                      {acc.lastStatus === "error" && acc.lastError ? ` · ${acc.lastError}` : ""}
                    </p>
                  </div>
                  <Button size="sm" variant="outline" disabled={syncingId === acc.id} onClick={() => void runSync(acc.id)}>
                    <RefreshCw className={`h-3.5 w-3.5 ${syncingId === acc.id ? "animate-spin" : ""}`} />
                    {syncingId === acc.id ? t("cloudSync.syncing") : t("cloudSync.syncNow")}
                  </Button>
                  <Button size="icon" variant="ghost" className="h-8 w-8 text-destructive" aria-label={t("cloudSync.deleteLabel", { name: acc.name })} title={t("cloudSync.deleteLabel", { name: acc.name })} onClick={() => void deleteAccount(acc)}>
                    <Trash2 className="h-4 w-4" />
                  </Button>
                </div>
              ))}
            </div>
          )}

          {lastResult && lastResult.instances.length > 0 && (
            <div className="max-h-60 overflow-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("cloudSync.colInstance")}</TableHead>
                    <TableHead>{t("cloudSync.colIP")}</TableHead>
                    <TableHead>{t("cloudSync.colExpiry")}</TableHead>
                    <TableHead>{t("cloudSync.colMatch")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {lastResult.instances.map((inst) => (
                    <TableRow key={inst.instanceId}>
                      <TableCell>
                        <div className="font-medium">{inst.name || inst.instanceId}</div>
                        <div className="font-mono text-xs text-muted-foreground">{inst.spec || inst.instanceId}</div>
                      </TableCell>
                      <TableCell className="font-mono text-xs">
                        <div>{inst.publicIp || "—"}</div>
                        {inst.privateIp && <div className="text-muted-foreground">{inst.privateIp}</div>}
                      </TableCell>
                      <TableCell className="font-mono text-xs">{inst.expiresOn || "—"}</TableCell>
                      <TableCell>
                        {inst.matchedHostId ? (
                          <Badge variant="success">{t("cloudSync.matched", { host: inst.matchedHostName || inst.matchedHostId })}</Badge>
                        ) : (
                          <Badge variant="outline">{t("cloudSync.unmatched")}</Badge>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}

          {lastResult && lastResult.dnsRecords.length > 0 && (
            <div className="max-h-60 overflow-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("cloudSync.colZone")}</TableHead>
                    <TableHead>{t("cloudSync.colRecord")}</TableHead>
                    <TableHead>{t("cloudSync.colType")}</TableHead>
                    <TableHead>{t("cloudSync.colValue")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {lastResult.dnsRecords.slice(0, 50).map((rec, idx) => (
                    <TableRow key={`${rec.name}-${rec.type}-${idx}`}>
                      <TableCell className="text-xs text-muted-foreground">{rec.zone}</TableCell>
                      <TableCell className="font-mono text-xs">{rec.name}</TableCell>
                      <TableCell><Badge variant="outline">{rec.type}</Badge></TableCell>
                      <TableCell className="max-w-xs truncate font-mono text-xs">{rec.content}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t("cloudSync.close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    </>
  );
}
