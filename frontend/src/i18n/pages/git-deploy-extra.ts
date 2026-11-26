import { definePageMessages } from "@/i18n";

definePageMessages(
  "gitDeployExtra",
  {
    preDeployLabel: "发布前备份 / 前置脚本",
    preDeployHint: "可选；在切换版本前于当前版本目录运行，失败将中止发布",
    preDeployPlaceholder: "pg_dump $DATABASE_URL > /var/backups/app-predeploy.sql",
  },
  {
    preDeployLabel: "Pre-deploy backup / hook",
    preDeployHint: "optional; runs in the active release before switching, aborts on failure",
    preDeployPlaceholder: "pg_dump $DATABASE_URL > /var/backups/app-predeploy.sql",
  },
);
