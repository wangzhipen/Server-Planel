import "@/i18n/pages/k8s-delivery";

import { useI18n } from "@/i18n";
import { K8sBlueprints } from "./k8s-blueprints";
import { K8sBuilds } from "./k8s-builds";
import type { K8sCluster } from "./k8s-format";
import { ReadinessCard } from "./k8s-readiness";
import { K8sReleases } from "./k8s-release";

/** The delivery section: is the cluster ready, blueprints, and code-to-image builds (administrators). */
export default function K8sDelivery({ cluster, admin }: { cluster: K8sCluster; admin: boolean }) {
  const { t } = useI18n();
  return (
    <div className="space-y-4">
      <ReadinessCard cluster={cluster} admin={admin} />
      <K8sBlueprints cluster={cluster} />
      <K8sReleases cluster={cluster} />
      {admin ? <K8sBuilds cluster={cluster} /> : <p className="rounded-md bg-muted/50 px-3 py-2 text-sm text-muted-foreground">{t("k8sDelivery.builds.adminOnly")}</p>}
    </div>
  );
}
