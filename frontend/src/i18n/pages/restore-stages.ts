// Restore checkpoints in words (pages/backup/panels).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "restoreStage",
  {
    VALIDATED: "已校验", BACKUP_ARCHIVE_READY: "备份归档就绪", BACKUP_VERIFYING: "正在校验备份", SAFETY_BACKUP_CREATED: "已创建安全备份",
    RESTORE_STARTED: "开始恢复", TARGET_STOPPED: "目标已停止", FILES_RESTORED: "文件已恢复", DATABASE_RESTORED: "数据库已恢复",
    CONFIG_RESTORED: "配置已恢复", TARGET_STARTED: "目标已启动", HEALTH_VERIFIED: "健康检查通过", COMPLETED: "完成",
    ROLLBACK_STARTED: "开始回滚", ROLLBACK_COMPLETED: "回滚完成",
  },
  {
    VALIDATED: "Validated", BACKUP_ARCHIVE_READY: "Archive ready", BACKUP_VERIFYING: "Verifying the backup", SAFETY_BACKUP_CREATED: "Safety backup made",
    RESTORE_STARTED: "Restore started", TARGET_STOPPED: "Target stopped", FILES_RESTORED: "Files restored", DATABASE_RESTORED: "Database restored",
    CONFIG_RESTORED: "Config restored", TARGET_STARTED: "Target started", HEALTH_VERIFIED: "Health check passed", COMPLETED: "Done",
    ROLLBACK_STARTED: "Rollback started", ROLLBACK_COMPLETED: "Rollback done",
  },
);

const KNOWN = new Set(["VALIDATED", "BACKUP_ARCHIVE_READY", "BACKUP_VERIFYING", "SAFETY_BACKUP_CREATED", "RESTORE_STARTED", "TARGET_STOPPED", "FILES_RESTORED", "DATABASE_RESTORED", "CONFIG_RESTORED", "TARGET_STARTED", "HEALTH_VERIFIED", "COMPLETED", "ROLLBACK_STARTED", "ROLLBACK_COMPLETED"]);

/** A restore checkpoint in words ("FILES_RESTORED" showed raw; found in acceptance, r390); others pass through. */
export function restoreStageText(step: string, t: (key: string) => string) {
  return KNOWN.has(step) ? t(`restoreStage.${step}`) : step;
}
