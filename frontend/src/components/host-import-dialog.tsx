import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useMemo, useRef, useState, type ChangeEvent } from "react";
import { CheckCircle2, FileUp, Loader2, Upload, XCircle } from "lucide-react";
import { hostGroupApi, type HostGroup, type HostTag } from "@/api/account";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { Textarea } from "@/components/ui/textarea";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { looksLikeSshConfig, markDuplicates, parseHostCsv, parseSshConfig, type ImportMode, type ImportRow } from "@/lib/host-import";
import { cn } from "@/lib/utils";
import { isDesktop } from "@/lib/desktop";
import { HostImportSources } from "@/components/host-import-sources";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/host-import-dialog";

type Outcome = { state: "done" | "failed" | "skipped"; message?: string; hostId?: string };


/**
 * Adds many hosts at once from a CSV list or an SSH client config. Shows what
 * will be added and what is skipped before anything is created, then adds
 * them one by one and reports each result.
 */
export function HostImportDialog({ open, onOpenChange, existing, onImported }: { open: boolean; onOpenChange: (open: boolean) => void; existing: Array<{ address: string; sshPort?: number }>; onImported: (hostIds: string[]) => void }) {
  const { t } = useI18n();
  const [text, setText] = useState("");
  const [format, setFormat] = useState<"auto" | "csv" | "ssh">("auto");
  const [mode, setMode] = useState<ImportMode>("agent");
  const [credentialId, setCredentialId] = useState("");
  const [credentials, setCredentials] = useState<Array<{ id: string; displayName: string }>>([]);
  const [running, setRunning] = useState(false);
  const [outcomes, setOutcomes] = useState<Record<number, Outcome>>({});
  const stop = useRef(false);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    v8Api.listCredentials().then((result) => setCredentials((result.credentials || []).map((item) => ({ id: item.id, displayName: item.displayName || item.id })))).catch(() => setCredentials([]));
  }, [open]);

  const detected = format === "auto" ? (looksLikeSshConfig(text) ? "ssh" : "csv") : format;
  const parsed = useMemo(() => markDuplicates(detected === "ssh" ? parseSshConfig(text) : parseHostCsv(text), existing), [text, detected, existing]);
  // Frozen when the import starts: hosts it adds must not turn into "already in the panel".
  const [snapshot, setSnapshot] = useState<ImportRow[] | null>(null);
  const rows = snapshot || parsed;
  const importable = rows.filter((row) => !row.problem);
  const needsCredential = importable.some((row) => (row.mode || mode) === "direct");
  const finished = Object.values(outcomes).filter((outcome) => outcome.state !== "skipped").length;
  const succeeded = Object.values(outcomes).filter((outcome) => outcome.state === "done").length;
  const failed = Object.values(outcomes).filter((outcome) => outcome.state === "failed").length;
  const started = Object.keys(outcomes).length > 0;

  function reset() {
    setText("");
    setOutcomes({});
    setFormat("auto");
    setSnapshot(null);
  }

  async function readFile(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (file.size > 2 * 1024 * 1024) {
      setText("");
      return;
    }
    setText(await file.text());
    setOutcomes({});
  }

  async function ensureMeta(group: string | undefined, tags: string[], cache: { groups: HostGroup[]; tags: HostTag[] }) {
    let groupId = "";
    if (group) {
      let found = cache.groups.find((item) => item.name === group);
      if (!found) {
        found = (await hostGroupApi.createGroup(group)).group;
        cache.groups.push(found);
      }
      groupId = found.id;
    }
    const tagIds: string[] = [];
    for (const name of tags) {
      let found = cache.tags.find((item) => item.name === name);
      if (!found) {
        found = (await hostGroupApi.createTag(name)).tag;
        cache.tags.push(found);
      }
      tagIds.push(found.id);
    }
    return { groupId, tagIds };
  }

  async function run() {
    if (running || !importable.length) return;
    if (needsCredential && !credentialId) return;
    stop.current = false;
    setSnapshot(rows);
    setRunning(true);
    setOutcomes(Object.fromEntries(rows.filter((row) => row.problem).map((row) => [row.line, { state: "skipped" as const }])));
    const created: string[] = [];
    let cache: { groups: HostGroup[]; tags: HostTag[] } = { groups: [], tags: [] };
    if (importable.some((row) => row.group || row.tags.length)) {
      try {
        const meta = await hostGroupApi.list();
        cache = { groups: [...(meta.groups || [])], tags: [...(meta.tags || [])] };
      } catch {
        /* Groups are created on the fly below; a failure there is reported per row. */
      }
    }
    for (const row of importable) {
      if (stop.current) break;
      const rowMode = row.mode || mode;
      try {
        const response = await v8Api.createHost({ name: row.name, address: row.address, connectionMode: rowMode, os: "", environment: "", monitorType: "", sshPort: row.sshPort, rdpPort: 3389, credentialId: rowMode === "direct" ? credentialId : "", enabled: true });
        if (!response?.success || !response.host?.id) throw new Error(t("core.operationFailed"));
        created.push(response.host.id);
        let message = "";
        if (row.group || row.tags.length) {
          try {
            const meta = await ensureMeta(row.group, row.tags, cache);
            await hostGroupApi.setHostMeta(response.host.id, meta.groupId, meta.tagIds);
          } catch (error) {
            message = t("hostImportDialog.addedButTheGroup", { error: errorMessage(error, t) });
          }
        }
        setOutcomes((current) => ({ ...current, [row.line]: { state: "done", hostId: response.host.id, message } }));
      } catch (error) {
        setOutcomes((current) => ({ ...current, [row.line]: { state: "failed", message: errorMessage(error, t) } }));
      }
    }
    setRunning(false);
    if (created.length) onImported(created);
  }

  const problemLabel = (row: ImportRow) => {
    switch (row.problem) {
      case "address": return t("hostImportDialog.invalidAddress");
      case "port": return t("hostImportDialog.invalidPort");
      case "duplicate": return t("hostImportDialog.repeatedInTheList");
      case "exists": return t("hostImportDialog.alreadyInThePanel");
      default: return "";
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => { if (running) return; if (!next) reset(); onOpenChange(next); }}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("hostImportDialog.importHosts")}</DialogTitle>
          <DialogDescription>{t("hostImportDialog.pasteACsvList")}</DialogDescription>
        </DialogHeader>

        {!started && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <div className="flex overflow-hidden rounded-md border text-xs" role="radiogroup" aria-label={t("hostImportDialog.format")}>
                {(["auto", "csv", "ssh"] as const).map((value) => (
                  <PlainButton key={value} type="button" role="radio" aria-checked={format === value} className={cn("px-2.5 py-1.5", format === value ? "bg-muted font-medium" : "hover:bg-muted/50")} onClick={() => setFormat(value)}>
                    {value === "auto" ? t("hostImportDialog.detect") : value === "csv" ? "CSV" : t("hostImportDialog.sshConfig")}
                  </PlainButton>
                ))}
              </div>
              {format === "auto" && text.trim() && <span className="text-xs text-muted-foreground">{t("hostImportDialog.readAs", { format: detected === "ssh" ? t("hostImportDialog.sshConfig") : "CSV" })}</span>}
              <div className="ml-auto flex gap-2">
                <Button type="button" size="sm" variant="ghost" onClick={() => setText(t("hostImportDialog.nameAddressPortGroup"))}>{t("hostImportDialog.example")}</Button>
                <Button type="button" size="sm" variant="outline" onClick={() => fileInput.current?.click()}><FileUp className="h-4 w-4" />{t("hostImportDialog.chooseFile")}</Button>
                <Input ref={fileInput} type="file" accept=".csv,.txt,.tsv,.conf,text/*" className="hidden" onChange={(event) => void readFile(event)} />
              </div>
            </div>
            {isDesktop() && <HostImportSources onHosts={(csv) => { setText(csv); setFormat("csv"); setOutcomes({}); }} />}
            <Textarea value={text} onChange={(event) => { setText(event.target.value); setOutcomes({}); }} rows={7} spellCheck={false} className="font-mono text-xs" placeholder={t("hostImportDialog.onePerLineAddress")} aria-label={t("hostImportDialog.hostList")} />
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm">
                <span className="text-xs text-muted-foreground">{t("hostImportDialog.defaultConnectionARow")}</span>
                <Select value={mode} onChange={(event) => setMode(event.target.value as ImportMode)} className="h-9 w-full rounded-md border border-input bg-card px-2">
                  <option value="agent">{t("hostImportDialog.agentRecommendedInstallFrom")}</option>
                  <option value="direct">{t("hostImportDialog.directSsh")}</option>
                </Select>
              </label>
              {needsCredential && (
                <label className="space-y-1 text-sm">
                  <span className="text-xs text-muted-foreground">{t("hostImportDialog.credentialForDirectHosts")}</span>
                  <Select value={credentialId} onChange={(event) => setCredentialId(event.target.value)} className={cn("h-9 w-full rounded-md border bg-card px-2", !credentialId ? "border-warning" : "border-input")}>
                    <option value="">{t("hostImportDialog.chooseACredential")}</option>
                    {credentials.map((item) => <option key={item.id} value={item.id}>{item.displayName}</option>)}
                  </Select>
                  {!credentials.length && <span className="block text-xs text-warning">{t("hostImportDialog.noCredentialsYetAdd")}</span>}
                </label>
              )}
            </div>
          </div>
        )}

        {rows.length > 0 && (
          <div className="space-y-2">
            {started ? (
              <div className="space-y-1.5">
                <div className="flex items-center justify-between text-sm">
                  <span>{running ? t("hostImportDialog.addingOf", { done: finished, total: importable.length }) : t("hostImportDialog.doneAddedFailed", { ok: succeeded, failed })}</span>
                  {running && <Button size="sm" variant="outline" onClick={() => { stop.current = true; }}>{t("hostImportDialog.stop")}</Button>}
                </div>
                <Progress value={importable.length ? (finished / importable.length) * 100 : 0} />
              </div>
            ) : (
              <p className="text-sm">{t("hostImportDialog.toAddSkipped", { ok: importable.length, skip: rows.length - importable.length })}</p>
            )}
            <div className="max-h-72 overflow-auto rounded-lg border">
              <Table wrapper={{ className: "overflow-visible rounded-none border-0" }}>
                <TableHeader className="sticky top-0 bg-muted/90">
                  <TableRow><TableHead>{t("hostImportDialog.line")}</TableHead><TableHead>{t("hostImportDialog.name")}</TableHead><TableHead>{t("hostImportDialog.address")}</TableHead><TableHead>{t("hostImportDialog.mode")}</TableHead><TableHead>{t("hostImportDialog.groupTags")}</TableHead><TableHead>{t("hostImportDialog.status")}</TableHead></TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((row) => {
                    const outcome = outcomes[row.line];
                    return (
                      <TableRow key={row.line} className={cn(row.problem && "text-muted-foreground")}>
                        <TableCell className="num">{row.line}</TableCell>
                        <TableCell className="max-w-[10rem] truncate" title={row.name}>{row.name}</TableCell>
                        <TableCell className="num">{row.address}{row.sshPort !== 22 ? `:${row.sshPort}` : ""}</TableCell>
                        <TableCell>{(row.mode || mode) === "agent" ? "Agent" : t("hostImportDialog.direct")}</TableCell>
                        <TableCell className="text-xs">{[row.group, ...row.tags].filter(Boolean).join(" · ") || "—"}</TableCell>
                        <TableCell>
                          {row.problem ? <Badge variant="warning">{problemLabel(row)}</Badge>
                            : !outcome ? (running ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : <span className="text-xs text-muted-foreground">{t("hostImportDialog.ready")}</span>)
                            : outcome.state === "done" ? <span className="flex items-center gap-1 text-xs text-success" title={outcome.message}><CheckCircle2 className="h-3.5 w-3.5" />{outcome.message ? t("hostImportDialog.addedSeeNote") : t("hostImportDialog.added")}</span>
                            : <span className="flex items-center gap-1 text-xs text-destructive" title={outcome.message}><XCircle className="h-3.5 w-3.5 shrink-0" /><span className="truncate">{outcome.message || t("hostImportDialog.failed")}</span></span>}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          </div>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          {started && !running && importable.some((row) => (row.mode || mode) === "agent") && succeeded > 0 && (
            <p className="mr-auto text-xs text-muted-foreground">{t("hostImportDialog.agentHostsComeOnline")}</p>
          )}
          {started && !running ? (
            <Button onClick={() => { reset(); onOpenChange(false); }}>{t("hostImportDialog.done")}</Button>
          ) : (
            <>
              <Button variant="outline" disabled={running} onClick={() => { reset(); onOpenChange(false); }}>{t("common.cancel")}</Button>
              <Button disabled={running || !importable.length || (needsCredential && !credentialId)} onClick={() => void run()}>
                {running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}
                {t("hostImportDialog.import", { n: importable.length })}
              </Button>
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
