// Copy of the backup center's 3-2-1 check (internal/backupcenter/rule321.go).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "3-2-1 体检",
  description: "每份数据至少 3 个副本（原数据、本机备份、异地副本），放在 2 种存储上，其中 1 份在异地。按每个策略最新的一次备份检查。",
  summary: "{ok} 项达标 · {local} 项只有本机",
  loading: "正在读取",
  states: { ok: "达标", stale: "异地副本不是最新", local: "只有本机", none: "还没有备份" },
  copies: "{n} 份副本",
  media: "{n} 种存储（{names}）",
  mediaNames: { disk: "本机磁盘", s3: "S3", sftp: "SFTP" },
  offsiteAt: "异地最新：{at}",
  pending: "{n} 份正在上传",
  targets: "自动复制到：{names}",
  noTarget: "没有异地存储会自动复制它",
  add: "加入异地",
  adding: "正在加入…",
  added: "已加入异地复制",
  addedCopy: "最新备份已排队上传到 {target}",
  addedNoCopy: "{target} 以后会自动复制这个策略的备份",
  failed: "无法加入异地复制",
  pickTarget: "异地存储",
  noTargets: "还没有异地存储。先在「存储」里添加一个 S3 或 SFTP 目标。",
  goStorage: "去添加",
  manualHint: "选的存储如果原来只手动复制，会改为自动复制所选策略。",
};

const en: typeof zh = {
  title: "3-2-1 check",
  description: "Every piece of data needs at least 3 copies (the data, a local backup and an offsite copy) on 2 kinds of storage, 1 of them offsite. Checked against each policy’s newest backup.",
  summary: "{ok} meet it · {local} local only",
  loading: "Loading",
  states: { ok: "Meets 3-2-1", stale: "Offsite copy not the newest", local: "Local only", none: "No backup yet" },
  copies: "{n} copies",
  media: "{n} kinds of storage ({names})",
  mediaNames: { disk: "Local disk", s3: "S3", sftp: "SFTP" },
  offsiteAt: "Newest offsite: {at}",
  pending: "{n} uploading",
  targets: "Copied to: {names}",
  noTarget: "No offsite storage copies it",
  add: "Add offsite",
  adding: "Adding…",
  added: "Added to offsite copies",
  addedCopy: "The newest backup is queued for {target}",
  addedNoCopy: "{target} will copy this policy’s backups from now on",
  failed: "Could not add offsite copies",
  pickTarget: "Offsite storage",
  noTargets: "No offsite storage yet. Add an S3 or SFTP target under Storage first.",
  goStorage: "Add one",
  manualHint: "A storage that only copied by hand will copy the chosen policies by itself.",
};

definePageMessages("backupCoverage", zh, en);
