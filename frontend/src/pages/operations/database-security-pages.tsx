// The database and security operations of one host.
import { useEffect } from "react";
import { RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { Output, type ReadyProps, Shell } from "@/pages/operations/shared";

export function DatabasePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell
      area="database"
      title={t("nav.database.label")}
      description={t("core.databaseStatusDescription")}
      preferredHostId={hostId}
      capability="database"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("status");
        }, [state.hostId, state.output, state.ready, state.run]);
        return (
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between">
                <div>
                  <CardTitle>{t("core.database")}</CardTitle>
                  <CardDescription>
                    {t("core.databaseReadOnlyDescription")}
                  </CardDescription>
                </div>
                <Button
                  variant="outline"
                  onClick={() => void state.run("status")}
                  disabled={!state.ready || state.busy}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("core.refreshData")}
                </Button>
              </div>
            </CardHeader>
            <CardContent>
              <Output
                value={state.output}
                busy={state.busy}
                placeholder={t("core.noData")}
              />
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}

export function SecurityPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell
      area="security"
      title={t("core.securityTitle")}
      description={t("core.securityDescription")}
      preferredHostId={hostId}
      capability="monitoring"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("scan");
        }, [state.hostId, state.output, state.ready, state.run]);
        return (
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between">
                <CardTitle>{t("core.realData")}</CardTitle>
                <Button
                  variant="outline"
                  onClick={() => void state.run("scan")}
                  disabled={!state.ready || state.busy}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("core.refreshData")}
                </Button>
              </div>
            </CardHeader>
            <CardContent>
              <Output
                value={state.output}
                busy={state.busy}
                placeholder={t("core.noData")}
              />
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}
