// The website operations of one host in the generic operation shell.
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Output, type ReadyProps, Shell } from "@/pages/operations/shared";
import { WebsiteSslCard } from "@/pages/operations/website-parsers";
import { Input } from "@/components/ui/input";

export function WebsitePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [domain, setDomain] = useState("");
  const [root, setRoot] = useState("/var/www/example");
  const [proxy, setProxy] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  const { toast } = useToast();
  return (
    <Shell
      area="website"
      title={t("nav.websites.label")}
      description={t("core.websiteLegacyDescription")}
      preferredHostId={hostId}
      capability="website"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("list");
        }, [state.hostId, state.output, state.ready, state.run]);
        async function create(event: FormEvent) {
          event.preventDefault();
          await state.run("create", { domain, root, proxy, confirm: true });
          toast(t("core.operationSuccess"));
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>{t("core.create")}</CardTitle>
                <CardDescription>
                  {t("core.websiteRootProxyValidation")}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form className="grid gap-3 md:grid-cols-4" onSubmit={create}>
                  <Input
                    required
                    value={domain}
                    onChange={(event) => setDomain(event.target.value)}
                    placeholder={t("core.domain")}
                    className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <Input
                    value={root}
                    onChange={(event) => setRoot(event.target.value)}
                    placeholder={t("core.root")}
                    className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <Input
                    value={proxy}
                    onChange={(event) => setProxy(event.target.value)}
                    placeholder={t("core.optionalProxyAddress")}
                    className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <Button type="submit" disabled={!state.ready || state.busy}>
                    {t("core.create")}
                  </Button>
                </form>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.websiteConfigDescription")}
                    </CardDescription>
                  </div>
                  <Button
                    variant="outline"
                    onClick={() => void state.run("list")}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600" role="alert">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                <div className="mt-4 flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => void state.run("status")}
                    disabled={!state.ready || state.busy}
                  >
                    <ShieldCheck className="h-4 w-4" />
                    {t("core.checkStatus")}
                  </Button>
                  {domain &&
                    ["config", "access_logs", "error_logs", "ssl_status"].map(
                      (action) => (
                        <Button
                          key={action}
                          size="sm"
                          variant="outline"
                          onClick={() => void state.run(action, { domain })}
                          disabled={!state.ready || state.busy}
                        >
                          {action === "config"
                            ? t("core.viewConfiguration")
                            : action === "access_logs"
                              ? t("core.accessLogs")
                              : action === "error_logs"
                                ? t("core.errorLogs")
                                : t("core.sslStatus")}
                        </Button>
                      ),
                    )}
                  {domain && (
                    <Button
                      variant="destructive"
                      onClick={() => setPending("delete")}
                      disabled={!state.ready || state.busy}
                    >
                      {t("core.delete")}
                    </Button>
                  )}
                </div>
              </CardContent>
            </Card>
            <WebsiteSslCard output={state.output} />
            <Dialog
              open={Boolean(pending)}
              onOpenChange={(open) => !open && setPending(null)}
            >
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{t("core.confirmAction")}</DialogTitle>
                  <DialogDescription>
                    {t("core.websiteConfirmDescription")}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant={pending === "delete" ? "destructive" : "default"}
                    onClick={() => {
                      void state.run(pending || "delete", {
                        domain,
                        confirm: true,
                      });
                      setPending(null);
                    }}
                  >
                    {t("common.confirm")}
                  </Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}
