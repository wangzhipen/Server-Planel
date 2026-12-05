// How the alert center names a host that alerts still mention but the panel
// no longer has (see alertHostName in pages/alerts/shared).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "alertHosts",
  { deleted: "已删除的主机 · {id}", sourceDeploy: "部署", sourceAudit: "操作审计", sourceClock: "时间同步" },
  { deleted: "Deleted host · {id}", sourceDeploy: "Deployments", sourceAudit: "Audit", sourceClock: "Clock sync" },
);
