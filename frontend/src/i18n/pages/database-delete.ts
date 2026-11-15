// Deleting a database (pages/database/database-management-page).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "databaseDelete",
  {
    policies: "它的定时备份策略也会删除；已有的备份文件保留在备份中心。",
    removed: "已删除 {n} 个定时备份策略，已有备份保留",
    notRemoved: "数据库已删除，但定时备份策略没有删掉，请到备份中心删除：{error}",
  },
  {
    policies: "Its scheduled backup policy is deleted too; existing backups stay in the backup center.",
    removed: "{n} scheduled backup policies deleted; existing backups are kept",
    notRemoved: "The database is deleted but its backup policy is not; delete it in the backup center: {error}",
  },
);
