// Adding or editing a host, with a login credential for direct SSH.
import { KeyRound, Loader2 } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { localize } from "@/i18n";
import type { HostsController } from "@/pages/hosts-page";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/host-form-dialog";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-hosts";

export function HostFormDialog({ fm }: { fm: HostsController }) {
  const { acceptedCreation, backupConfig, createCredential, createHost, credentialDraft, credentials, draft, duplicateAddressHosts, editing, formOpen, hostActionBusy, onNavigate, saveHost, setBackupConfig, setCredentialDraft, setDraft, setEditing, setFormOpen, setShowCredentialForm, showCredentialForm, t } = fm;
  return (
    <>
          <Dialog open={formOpen || editing !== null} onOpenChange={(open) => { if (!open && hostActionBusy === null) { setFormOpen(false); setEditing(null); setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true }); } }}>
          <DialogContent className="max-w-xl">
            <DialogHeader>
              <DialogTitle>{editing ? translate("hostFormDialog.editHost") : translate("hostFormDialog.addHost")}</DialogTitle>
              <DialogDescription>
                {translate("hostFormDialog.agentRunOneInstall")}{" "}
                <PlainButton type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => { setFormOpen(false); onNavigate("/agent-guide"); }}>{translate("hostFormDialog.readTheAgentSetup")}</PlainButton>
              </DialogDescription>
            </DialogHeader>
            <form
              className="grid gap-3 sm:grid-cols-2"
              onSubmit={editing ? saveHost : createHost}
            >
              <Input
                required
                value={draft.name}
                onChange={(event) =>
                  setDraft((value) => ({ ...value, name: event.target.value }))
                }
                placeholder={t("core.host")}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              />
              {duplicateAddressHosts.length > 0 && (
                <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200 sm:col-span-2" role="status">
                  {t("hosts.duplicateAddressHint", {
                    names: duplicateAddressHosts.map((host) => host.name || host.id).join(", "),
                  })}
                </p>
              )}
              <Input
                required
                value={draft.address}
                onChange={(event) =>
                  setDraft((value) => ({
                    ...value,
                    address: event.target.value,
                  }))
                }
                placeholder={t("core.address")}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              />
              <Select
                value={draft.connectionMode}
                onChange={(event) => {
                  const connectionMode = event.target.value;
                  setDraft((value) => ({ ...value, connectionMode, credentialId: connectionMode === "direct" ? value.credentialId : "" }));
                  if (connectionMode !== "direct") {
                    setCredentialDraft({ username: "", password: "", privateKey: "" });
                    setShowCredentialForm(false);
                  }
                }}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              >
                <option value="agent">{t("hosts.agentMode")}</option>
                <option value="direct">{t("hosts.directMode")}</option>
              </Select>
              {draft.connectionMode === "direct" && (
                <Select
                  required={!editing}
                  value={draft.credentialId}
                  onChange={(event) =>
                    setDraft((value) => ({ ...value, credentialId: event.target.value }))
                  }
                  aria-label={t("hosts.credential")}
                  className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                >
                  <option value="">{t("hosts.credential")}</option>
                  {credentials.data?.credentials.filter((credential) => credential.configured).map((credential) => (
                    <option key={credential.id} value={credential.id}>
                      {credential.displayName || credential.id}
                    </option>
                  ))}
                </Select>
              )}
              {draft.connectionMode === "direct" && (
                <div className="space-y-2 sm:col-span-2">
                  <Button type="button" size="sm" variant="outline" onClick={() => { if (showCredentialForm) setCredentialDraft({ username: "", password: "", privateKey: "" }); setShowCredentialForm(!showCredentialForm); }}>
                    <KeyRound className="h-4 w-4" />
                    {showCredentialForm ? t("hosts.hideCredentialForm") : t("hosts.addCredential")}
                  </Button>
                  {showCredentialForm && (
                    <div className="space-y-3 rounded-lg border border-border/70 bg-muted/20 p-3">
                      <p className="text-xs text-muted-foreground">{t("hosts.credentialFormHint")}</p>
                      <div className="grid gap-2 sm:grid-cols-2">
                        <label className="space-y-1 text-xs">
                          <span>{t("hosts.credentialUsername")}</span>
                          <Input autoComplete="username" value={credentialDraft.username} onChange={(event) => setCredentialDraft((value) => ({ ...value, username: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                        <label className="space-y-1 text-xs">
                          <span>{t("hosts.credentialPassword")}</span>
                          <Input type="password" autoComplete="new-password" value={credentialDraft.password} onChange={(event) => setCredentialDraft((value) => ({ ...value, password: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                      </div>
                      <label className="block space-y-1 text-xs">
                        <span>{t("hosts.credentialPrivateKey")}</span>
                        <Textarea autoComplete="off" rows={3} value={credentialDraft.privateKey} onChange={(event) => setCredentialDraft((value) => ({ ...value, privateKey: event.target.value }))} className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" />
                      </label>
                      <div className="flex gap-2">
                        <Button type="button" size="sm" disabled={hostActionBusy !== null || !credentialDraft.username.trim() || (!credentialDraft.password && !credentialDraft.privateKey.trim())} onClick={() => void createCredential()}>
                          {hostActionBusy === "credential" && <Loader2 className="h-4 w-4 animate-spin" />}
                          {t("hosts.saveCredential")}
                        </Button>
                        <Button type="button" size="sm" variant="ghost" disabled={hostActionBusy !== null} onClick={() => { setCredentialDraft({ username: "", password: "", privateKey: "" }); setShowCredentialForm(false); }}>
                          {t("common.cancel")}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              )}
              <label className="space-y-1 text-sm sm:col-span-2"><span className="flex items-center gap-2"><Checkbox checked={draft.enabled} disabled={hostActionBusy !== null} onChange={(event) => setDraft((value) => ({ ...value, enabled: event.target.checked }))} />{translate("hostFormDialog.enablePanelManagementAnd")}</span><span className="block text-xs text-muted-foreground">{translate("hostFormDialog.disablingRefusesNewAccess")}</span></label>
              {!editing && <label className="space-y-1 text-sm sm:col-span-2"><span className="flex items-center gap-2"><Checkbox checked={backupConfig} disabled={hostActionBusy !== null} onChange={(event) => setBackupConfig(event.target.checked)} />{translate("hostFormDialog.backUpTheSystem")}</span><span className="block text-xs text-muted-foreground">{translate("hostFormDialog.sevenCopiesKeptAn")}</span></label>}
              <div className="flex justify-end gap-2 sm:col-span-2">
                <Button type="submit" disabled={hostActionBusy !== null}>
                  {hostActionBusy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}
                  {editing ? t("core.save") : acceptedCreation.current ? translate("hostFormDialog.checkTheCreatedRecord") : t("core.create")}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={hostActionBusy !== null}
                  onClick={() => {
                    setFormOpen(false);
                    setEditing(null);
                    setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true });
                  }}
                >
                  {t("common.cancel")}
                </Button>
              </div>
            </form>
          </DialogContent>
          </Dialog>
    </>
  );
}
