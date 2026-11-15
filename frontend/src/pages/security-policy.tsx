import { hostDisplayName } from "@/lib/host-name";
import { useEffect, useState } from "react";
import { Loader2, Save, Send, Undo2 } from "lucide-react";
import { PolicyDiffPanel, type HostPreview, type PolicyChange, type PolicyPreview } from "@/pages/security-policy-diff";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import "@/i18n/pages/security-policy";
import "@/i18n/pages/alert-hosts";
import { alertHostName } from "@/pages/alerts/shared";
import { errorMessage } from "@/errors";
import { TaskProgress, type HostPosture } from "@/pages/security-fleet";
import { FirewallRulesEditor, type FirewallPolicy } from "@/pages/security-firewall";
import { HardeningEditor, type HardeningCatalogItem, type HardeningPolicy } from "@/pages/security-hardening";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

type JsonRecord = Record<string, unknown>;

interface SSHPolicy { permitRootLogin: string; passwordAuthentication: boolean; maxAuthTries: number; x11Forwarding: boolean; clientAliveInterval: number }
type PolicyKind = "ssh" | "firewall" | "hardening";
type PolicyContent = SSHPolicy | FirewallPolicy | HardeningPolicy;
interface PolicyVersion { kind: string; version: number; content: PolicyContent; note: string; createdBy: string; createdAt: string }
interface PolicyHost { hostId: string; version: number; status: string; message: string; appliedAt: string; previousVersion?: number }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

export function PolicyPanel({ postures, onChanged }: { postures: HostPosture[]; onChanged: () => void }) {
  const { tx } = useI18n();
  const [kind, setKind] = useState<PolicyKind>("ssh");
  return (
    <div className="space-y-4">
      <div className="flex w-fit gap-1 rounded-lg border p-1 text-sm" role="tablist">
        {([["ssh", tx("SSH 安全策略", "SSH policy")], ["firewall", tx("防火墙策略", "Firewall policy")], ["hardening", tx("系统加固", "Hardening")]] as Array<[PolicyKind, string]>).map(([key, label]) => (
          <PlainButton key={key} type="button" role="tab" aria-selected={kind === key} className={`rounded-md px-3 py-1.5 ${kind === key ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:bg-muted"}`} onClick={() => setKind(key)}>{label}</PlainButton>
        ))}
      </div>
      <KindPolicy key={kind} kind={kind} postures={postures} onChanged={onChanged} />
    </div>
  );
}

function KindPolicy({ kind, postures, onChanged }: { kind: PolicyKind; postures: HostPosture[]; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const data = useV8Query((signal) => v8Api.listSecurityPolicies(kind, { signal }).then((value) => record(value)), [], { passSignal: true, refresh: tick, dedupKey: `security-policies:${kind}` });
  const versions = (data.data?.versions || []) as PolicyVersion[];
  const states = (data.data?.hosts || []) as PolicyHost[];
  const [form, setForm] = useState<PolicyContent | null>(null);
  const [note, setNote] = useState("");
  const [saving, setSaving] = useState(false);
  const [version, setVersion] = useState(0);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [taskId, setTaskId] = useState("");
  const [applying, setApplying] = useState(false);
  useEffect(() => {
    if (form || !data.data) return;
    setForm((versions[0]?.content || data.data.defaults) as PolicyContent);
    if (versions[0]) setVersion(versions[0].version);
  }, [data.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = async () => {
    if (!form) return;
    setSaving(true);
    try {
      const saved = record(await v8Api.saveSecurityPolicy(kind, { content: form as unknown as Record<string, unknown>, note })).version as PolicyVersion;
      toast(tx("已保存为新版本", "Saved as a new version"), `v${saved.version}`);
      setVersion(saved.version);
      setNote("");
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally { setSaving(false); }
  };
  // The preview stays on the page as a current → target table until applied
  // or dismissed (a toast lost blocked hosts' reasons, r390; optimisation 11).
  const [preview, setPreview] = useState<PolicyPreview | null>(null);
  const safeguards = kind === "ssh" ? SSH_SAFEGUARDS : kind === "hardening" ? HARDENING_SAFEGUARDS : FIREWALL_SAFEGUARDS;
  const what = kind === "ssh" ? tx("SSH 策略", "SSH policy") : kind === "hardening" ? tx("系统加固", "hardening") : tx("防火墙策略", "firewall policy");
  const hostName = (hostId: string) => hostDisplayName(hostId, postures.length ? postures.map((item) => ({ id: item.hostId, name: item.name })) : undefined, t);
  const showPreview = async (target: number, hostIds: string[], rollback = false) => {
    if (!target || !hostIds.length) return;
    setApplying(true);
    setPreview(null);
    const hosts: HostPreview[] = [];
    for (const hostId of hostIds) {
      const host: HostPreview = { hostId, name: hostName(hostId), changes: [], unchanged: [], warnings: [], blockers: [] };
      try {
        const result = record(await v8Api.previewSecurityPolicy(kind, { query: `?hostId=${encodeURIComponent(hostId)}&version=${target}` }));
        host.changes = (result.changes || []) as PolicyChange[];
        host.unchanged = (result.unchanged || []) as PolicyChange[];
        host.warnings = (result.warnings || []) as string[];
        host.blockers = (result.blockers || []) as string[];
      } catch (error) {
        host.error = errorMessage(error, t);
      }
      hosts.push(host);
    }
    setPreview({ version: target, rollback, hosts });
    setApplying(false);
  };
  const apply = async (hostIds: string[]) => {
    if (!preview) return;
    setApplying(true);
    try {
      const task = record(await v8Api.startSecurityBatch({ action: `policy-${kind}`, param: String(preview.version), hostIds })).task as JsonRecord;
      setTaskId(String(task.id));
      setPreview(null);
    } catch (error) {
      toast(tx("无法下发", "Could not apply"), errorMessage(error, t));
    } finally { setApplying(false); }
  };
  // Firewall and hardening keep the host's values from before the last apply,
  // which an older version would not restore; those are undone on the host.
  const undo = async (hostId: string) => {
    if (!await confirm(t("policyDiff.undoAsk", { host: name(hostId), what }), { title: t("policyDiff.undo"), confirmLabel: t("policyDiff.undo"), destructive: true })) return;
    try {
      const task = record(await v8Api.startSecurityBatch({ action: kind === "firewall" ? "fw-rollback" : "hardening-rollback", hostIds: [hostId] })).task as JsonRecord;
      setTaskId(String(task.id));
    } catch (error) {
      toast(tx("无法下发", "Could not apply"), errorMessage(error, t));
    }
  };
  const input = "h-9 rounded-lg border bg-background px-2 text-sm";
  // Policy records outlive their hosts: a deleted one is named so, not by its raw id (found in acceptance, r390).
  const name = (hostId: string) => alertHostName(hostId, postures.length ? postures.map((item) => ({ id: item.hostId, name: item.name })) : undefined, (id) => t("alertHosts.deleted", { id }));
  return (
    <div className="space-y-4">
      {confirmDialog}
      {taskId ? <TaskProgress taskId={taskId} onReplace={setTaskId} onStep={onChanged} onFinished={() => { setTick((value) => value + 1); onChanged(); }} /> : null}
      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader><CardTitle className="text-base">{kind === "ssh" ? tx("SSH 安全策略", "SSH policy") : kind === "hardening" ? tx("系统加固", "System hardening") : tx("防火墙策略", "Firewall policy")}</CardTitle><CardDescription>{kind === "ssh" ? tx("每次保存生成一个新版本；下发时选择版本与主机。空密码登录始终关闭。", "Each save creates a new version; choose a version and hosts to apply. Empty passwords are always refused.") : kind === "hardening" ? tx("勾选要应用的加固项，每次保存生成一个新版本；下发时只修改未满足的项。", "Choose the items; each save creates a new version and only unmet items are changed.") : tx("每次保存生成一个新版本；下发前逐台对比主机现有规则，只执行有差异的项。", "Each save creates a new version; each host is compared with its current rules and only the differences are applied.")}</CardDescription></CardHeader>
          <CardContent className={kind === "ssh" ? "divide-y" : ""}>
            {!form ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" /> : <>
              {kind === "firewall" ? <FirewallRulesEditor value={form as FirewallPolicy} onChange={setForm} /> : kind === "hardening" ? <HardeningEditor value={form as HardeningPolicy} onChange={setForm} catalog={(data.data?.catalog || []) as HardeningCatalogItem[]} /> : <SSHEditor form={form as SSHPolicy} setForm={setForm} />}
              <div className="flex flex-wrap gap-2 pt-3">
                <Input className={input + " min-w-0 flex-1"} value={note} onChange={(event) => setNote(event.target.value)} maxLength={300} placeholder={tx("版本说明（可选）", "Version note (optional)")} aria-label={tx("版本说明", "Version note")} />
                <Button onClick={() => void save()} disabled={saving}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("保存为新版本", "Save as new version")}</Button>
              </div>
            </>}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle className="text-base">{tx("下发", "Apply")}</CardTitle><CardDescription>{tx("先逐台预览变更与风险，确认后批量执行并逐台验证。", "Each host is previewed for changes and risks, then applied and verified.")}</CardDescription></CardHeader>
          <CardContent className="space-y-3">
            <Select className={input + " w-full"} value={version} onChange={(event) => setVersion(Number(event.target.value))} aria-label={tx("版本", "Version")}>
              <option value={0}>{tx("选择版本", "Choose a version")}</option>
              {versions.map((item) => <option key={item.version} value={item.version}>v{item.version} · {item.createdBy} · {formatTimestamp(item.createdAt)}{item.note ? ` · ${item.note}` : ""}</option>)}
            </Select>
            <div className="max-h-56 space-y-1 overflow-y-auto rounded-lg border p-2">
              {postures.map((item) => <label key={item.hostId} className="flex items-center gap-2 text-sm"><Checkbox aria-label={item.name || item.hostId} checked={selected.has(item.hostId)} onChange={() => setSelected((current) => { const next = new Set(current); if (next.has(item.hostId)) next.delete(item.hostId); else next.add(item.hostId); return next; })} />{item.name || item.hostId}</label>)}
            </div>
            <Button onClick={() => void showPreview(version, [...selected])} disabled={!version || !selected.size || applying}>{applying && !preview ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}{tx("预览并下发", "Preview and apply")}</Button>
            {preview && <PolicyDiffPanel preview={preview} what={what} safeguards={tx(safeguards[0], safeguards[1])} busy={applying} onApply={(hostIds) => void apply(hostIds)} onCancel={() => setPreview(null)} />}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader className="pb-2"><CardTitle className="text-base">{tx("各主机策略状态", "Policy state per host")}</CardTitle></CardHeader>
        <CardContent>
          {!states.length ? <p className="text-sm text-muted-foreground">{tx("还没有向任何主机下发过该策略。", "No host has received this policy yet.")}</p> : (
            <div className="divide-y text-sm">
              {states.map((state) => (
                <div key={state.hostId} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
                  <span className="w-32 font-medium">{name(state.hostId)}</span>
                  {state.version ? <Badge variant="outline">v{state.version}</Badge> : null}
                  <Badge variant={state.status === "applied" ? "success" : "danger"}>{state.status === "applied" ? tx("已生效并验证", "Applied and verified") : state.status === "rolled_back" ? tx("已回滚", "Rolled back") : tx("失败", "Failed")}</Badge>
                  <span className="min-w-0 flex-1 text-xs text-muted-foreground">{state.message}</span>
                  <span className="text-xs text-muted-foreground">{formatTimestamp(state.appliedAt)}</span>
                  {state.status === "applied" && kind === "ssh" && state.previousVersion ? <Button size="sm" variant="outline" title={t("policyDiff.rollbackHint", { version: state.previousVersion })} disabled={applying} onClick={() => void showPreview(state.previousVersion || 0, [state.hostId], true)}><Undo2 className="h-4 w-4" />{t("policyDiff.rollback", { version: state.previousVersion })}</Button> : null}
                  {state.status === "applied" && kind !== "ssh" && state.version ? <Button size="sm" variant="outline" disabled={Boolean(taskId)} onClick={() => void undo(state.hostId)}><Undo2 className="h-4 w-4" />{t("policyDiff.undo")}</Button> : null}
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

export const SSH_SAFEGUARDS: [string, string] = ["保护措施：先备份配置并用 sshd -t 校验；重载后用 sshd -T 核对生效值，不一致立即恢复；主机端 2 分钟内收不到面板确认会自动恢复原配置。已有的 SSH 连接不会断开。", "Safeguards: the config is backed up and checked with sshd -t; after reload the effective values are verified and anything off is restored; the host restores the previous config by itself if the panel does not confirm within 2 minutes. Existing SSH sessions stay connected."];
export const HARDENING_SAFEGUARDS: [string, string] = ["保护措施：执行前在主机上记录每一项的原值；应用后逐项核对，任何一项不符即整体恢复；之后可在主机卡片上一键回滚。", "Safeguards: previous values are recorded on the host first; every item is verified and any mismatch restores everything; you can roll back from the host card later."];
export const FIREWALL_SAFEGUARDS: [string, string] = ["保护措施：变更前备份防火墙配置；每条规则执行后立即核对是否生效，任何一条不符即整体恢复；主机端 2 分钟内收不到面板从新会话发来的确认会自动恢复原规则；之后仍可在主机卡片上「恢复到上次变更前」。", "Safeguards: the firewall configuration is backed up first; each rule is checked right after it is applied and any mismatch restores everything; the host restores the previous rules by itself unless the panel confirms from a new session within 2 minutes; you can still restore the previous rules from the host card later."];

function SSHEditor({ form, setForm }: { form: SSHPolicy; setForm: (next: SSHPolicy) => void }) {
  const { tx } = useI18n();
  const input = "h-9 rounded-lg border bg-background px-2 text-sm";
  const row = "flex flex-wrap items-center justify-between gap-3 py-2.5";
  return (
    <>
              <label className={row}><span className="text-sm">{tx("root 登录", "Root login")}</span><Select className={`w-auto ${input}`} value={form.permitRootLogin} onChange={(event) => setForm({ ...form, permitRootLogin: event.target.value })}><option value="yes">{tx("允许（密码或密钥）", "Allowed (password or key)")}</option><option value="prohibit-password">{tx("仅允许密钥", "Keys only")}</option><option value="no">{tx("禁止", "Denied")}</option></Select></label>
              <label className={row}><span><span className="block text-sm">{tx("允许密码登录", "Password login")}</span><span className="text-xs text-muted-foreground">{tx("关闭前请确认已配置登录密钥", "Make sure login keys exist before turning this off")}</span></span><Checkbox checked={form.passwordAuthentication} onChange={(event) => setForm({ ...form, passwordAuthentication: event.target.checked })} /></label>
              <label className={row}><span className="text-sm">{tx("单次连接最多认证次数", "Max auth tries")}</span><Input type="number" min={1} max={10} className={input + " w-24"} value={form.maxAuthTries} onChange={(event) => setForm({ ...form, maxAuthTries: Number(event.target.value) })} /></label>
              <label className={row}><span className="text-sm">{tx("允许 X11 转发", "X11 forwarding")}</span><Checkbox checked={form.x11Forwarding} onChange={(event) => setForm({ ...form, x11Forwarding: event.target.checked })} /></label>
              <label className={row}><span className="text-sm">{tx("空闲探测间隔（秒，0 关闭）", "Keep-alive interval (s, 0 = off)")}</span><Input type="number" min={0} max={3600} className={input + " w-24"} value={form.clientAliveInterval} onChange={(event) => setForm({ ...form, clientAliveInterval: Number(event.target.value) })} /></label>
    </>
  );
}

interface SSHReport { settings: Record<string, string>; keys: Record<string, number>; keyList?: Array<{ user: string; bits: number; fingerprint: string; type: string; comment: string; weak?: boolean }>; logins: Array<{ time: string; method: string; user: string; from: string; key?: string }>; failures: Array<{ ip: string; count: number }>; findings: Array<{ setting: string; value: string; severity: string; title: string; advice: string }> }

/** SSH and login security for one host. */
export function SSHCard({ hostId, tick, onCheck, running }: { hostId: string; tick: number; onCheck: () => void; running: boolean }) {
  const { tx } = useI18n();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "ssh", { signal }).then((value) => { const item = record(value); return { report: item.report as SSHReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-ssh:${hostId}` });
  const data = report.data?.report;
  const failures = data?.failures.reduce((sum, item) => sum + item.count, 0) || 0;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("SSH 与登录安全", "SSH and logins")}</CardTitle><CardDescription>{tx("生效配置（sshd -T）、登录密钥、近 24 小时登录记录", "Effective sshd settings, login keys and the last 24 hours of logins")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {data ? <>
          <p className="text-xs text-muted-foreground">{formatTimestamp(report.data?.createdAt)}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">root {data.settings.permitrootlogin}</Badge>
            <Badge variant="outline">{tx("密码登录", "Password")} {data.settings.passwordauthentication}</Badge>
            <Badge variant="outline">{tx("端口", "Port")} {data.settings.port}</Badge>
            <Badge variant="outline">{tx("有密钥的账号", "Accounts with keys")} {Object.entries(data.keys).filter(([, n]) => n > 0).map(([user]) => user).join(", ") || tx("无", "none")}</Badge>
          </div>
          {data.findings.length ? <ul className="space-y-1 text-xs">{data.findings.map((item) => <li key={item.setting} className="rounded-lg border p-2"><Badge variant={item.severity === "critical" || item.severity === "high" ? "danger" : item.severity === "medium" ? "warning" : "outline"}>{item.setting} = {item.value}</Badge> {item.title}<span className="block text-muted-foreground">{item.advice}</span></li>)}</ul> : <p className="text-xs text-success">{tx("没有发现风险配置。", "No risky settings.")}</p>}
          <p className="text-xs">{tx("24 小时失败登录 {n} 次，来自 {s} 个地址", "{n} failed logins in 24h from {s} addresses", { n: failures, s: data.failures.length })}</p>
          {data.failures.length ? <div className="max-h-32 overflow-y-auto font-mono text-xs">{data.failures.slice(0, 15).map((item) => <div key={item.ip} className="flex justify-between"><span>{item.ip}</span><span className="text-muted-foreground">{item.count}</span></div>)}</div> : null}
          {data.keyList?.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("登录公钥（{n}）", "Login keys ({n})", { n: data.keyList.length })}{data.keyList.some((key) => key.weak) ? <Badge variant="danger" className="ml-1.5">{tx("含弱密钥", "weak key")}</Badge> : null}</summary><div className="mt-1 max-h-48 space-y-1 overflow-y-auto">{data.keyList.map((key, index) => { const used = data.logins.some((login) => login.key === key.fingerprint && login.user === key.user); return <div key={index} className="rounded border px-2 py-1"><span className="font-medium">{key.user}</span> · {key.comment || tx("（无备注）", "(no comment)")} · {key.type} {key.bits}{key.weak ? <Badge variant="danger" className="ml-1">{tx("弱", "weak")}</Badge> : null}{used ? <span className="ml-1 text-success">{tx("24 小时内用过", "used in 24h")}</span> : null}<span className="block truncate font-mono text-muted-foreground">{key.fingerprint}</span></div>; })}</div></details> : null}
          {data.logins.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{tx("最近成功登录（{n}）", "Recent logins ({n})", { n: data.logins.length })}</summary><div className="mt-1 max-h-40 space-y-0.5 overflow-y-auto font-mono">{data.logins.slice().reverse().map((item, index) => <div key={index}>{item.time} {item.user} ← {item.from} ({item.method})</div>)}</div></details> : null}
        </> : report.error ? <p role="alert" className="text-destructive">{tx("结果读取失败，请刷新重试", "The result could not be read; refresh to retry")}</p> : <p className="text-muted-foreground">{tx("还没有检查结果。", "No results yet.")}</p>}
        <Button size="sm" variant="outline" onClick={onCheck} disabled={running}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{tx("检查 SSH 与登录", "Check SSH and logins")}</Button>
      </CardContent>
    </Card>
  );
}
