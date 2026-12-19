// The host list card: groups and tags, the list and what to do when it is empty.
import { HostGroupsPanel, HostMetaDialog } from "@/components/host-groups";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { hostAvailabilityMessage } from "@/lib/host-availability";
import type { HostsController } from "@/pages/hosts-page";
import { HostFormDialog } from "@/pages/hosts/host-form-dialog";
import { HostList } from "@/pages/hosts/host-list";
import "@/i18n/pages/shared-hosts";

export function HostsWorkspace({ fm }: { fm: HostsController }) {
  const { availabilityState, groupCounts, hostMeta, hosts, isAdmin, metaHost, setMetaHost, t } = fm;
  return (
    <>
      <HostFormDialog fm={fm} />
      <Card>
        <CardHeader>
          <CardTitle>{t("hosts.listTitle")}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          {isAdmin && <HostGroupsPanel groups={hostMeta.groups} tags={hostMeta.tags} counts={groupCounts} onChanged={hostMeta.reload} />}
          {metaHost && <HostMetaDialog open hostId={metaHost.id} hostName={metaHost.name} groups={hostMeta.groups} tags={hostMeta.tags} meta={hostMeta.byHost.get(metaHost.id)} onOpenChange={(open) => !open && setMetaHost(null)} onSaved={hostMeta.reload} />}
          <HostList fm={fm} />
          {!hosts.loading && !hosts.error && !hosts.data?.hosts.length && (
            <HostAvailabilityNotice
              state={availabilityState}
              message={hostAvailabilityMessage(availabilityState, t, { isAdmin: true })}
            />
          )}
        </CardContent>
      </Card>
    </>
  );
}
