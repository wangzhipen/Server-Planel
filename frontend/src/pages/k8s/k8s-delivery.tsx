import "@/i18n/pages/k8s-delivery";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/k8s-delivery-more";
import { K8sAvailabilityAudit } from "./k8s-availability";
import { K8sBlueprints } from "./k8s-blueprints";
import { K8sBuilds } from "./k8s-builds";
import type { K8sCluster } from "./k8s-format";
import { K8sImageScans } from "./k8s-image-scans";
import {
  K8sBackupVerifyAndHandoverCard,
  K8sClusterDatabasesCard,
  K8sDriftAndBlackboxCard,
  K8sLogRetentionCard,
} from "./k8s-ops-complete";
import { K8sPromote } from "./k8s-promote";
import { ReadinessCard } from "./k8s-readiness";
import { K8sReleases } from "./k8s-release";
import { K8sRightSizing } from "./k8s-rightsizing";

type DeliverySection = "pipeline" | "governance" | "security" | "promote" | "data" | "assurance";

/** The delivery section: readiness, blueprints, releases, builds, plus full K8s governance, data & assurance. */
export default function K8sDelivery({ cluster, admin }: { cluster: K8sCluster; admin: boolean }) {
  const { t } = useI18n();
  const [section, setSection] = useState<DeliverySection>("pipeline");
  const tabs: Array<{ id: DeliverySection; label: string }> = [
    { id: "pipeline", label: translate("k8s-delivery-more.deliveryReleases") },
    { id: "governance", label: translate("k8s-delivery-more.rightSizingHa") },
    { id: "security", label: translate("k8s-delivery-more.scansDrift") },
    { id: "promote", label: translate("k8s-delivery-more.promote") },
    { id: "data", label: translate("k8s-delivery-more.logsDatabases") },
    { id: "assurance", label: translate("k8s-delivery-more.drillsHandover") },
  ];
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-1.5">
        {tabs.map((item) => (
          <Button
            key={item.id}
            size="sm"
            variant={section === item.id ? "default" : "outline"}
            onClick={() => setSection(item.id)}
          >
            {item.label}
          </Button>
        ))}
      </div>
      {section === "pipeline" && (
        <>
          <ReadinessCard cluster={cluster} admin={admin} />
          <K8sBlueprints cluster={cluster} />
          <K8sReleases cluster={cluster} />
          {admin ? <K8sBuilds cluster={cluster} /> : <p className="rounded-md bg-muted/50 px-3 py-2 text-sm text-muted-foreground">{t("k8sDelivery.builds.adminOnly")}</p>}
        </>
      )}
      {section === "governance" && (
        <>
          <K8sRightSizing cluster={cluster} />
          <K8sAvailabilityAudit cluster={cluster} />
        </>
      )}
      {section === "security" && (
        <>
          <K8sImageScans cluster={cluster} admin={admin} />
          <K8sDriftAndBlackboxCard cluster={cluster} />
        </>
      )}
      {section === "promote" && <K8sPromote cluster={cluster} />}
      {section === "data" && (
        <>
          <K8sLogRetentionCard cluster={cluster} admin={admin} />
          <K8sClusterDatabasesCard cluster={cluster} />
        </>
      )}
      {section === "assurance" && <K8sBackupVerifyAndHandoverCard cluster={cluster} />}
    </div>
  );
}
