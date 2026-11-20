// Copy added by the 2026-11 inspection fixes: website duplicate check (WS-01),
// batch command size (B3-03) and lab task cancel (V-01).
import { definePageMessages } from "@/i18n";

const zh = {
  siteExists: "这个域名的网站已存在，请在列表里编辑它",
  commandBytes: "{n}/{max} 字节；更长的脚本请先用文件管理上传到主机，再运行 sh 文件路径",
  cancelTask: "取消",
  trafficNoLimit: "本期累计 · 未设流量上限",
  fileRead: "读取文件失败",
  fileWrite: "保存文件失败",
  fileNotFound: "{what}：文件不存在",
  fileDenied: "{what}：没有权限（Agent 运行账户无权访问该文件）",
  fileIsDir: "{what}：这是一个目录，不是文件",
  fileReadOnly: "{what}：所在文件系统是只读的",
  fileNoSpace: "{what}：磁盘空间不足",
  restoreSafety: "恢复前安全备份",
  restoreSafetyHint: "覆盖恢复前自动备份的原内容，{date} 后自动删除",
  upgradable: "面板版本 {v}；{n} 台主机的 Agent 可以升级。",
  upgradableOne: "面板版本 {v}；{n} 台主机的 Agent 可以升级。",
  upgradeFailed: "其中 {n} 台上次升级失败。",
  upgradeFailedOne: "其中 {n} 台上次升级失败。",
  deletedHost: "已删除的主机（{id}）",
  outputOmitted: "终端跟不上，已省略 {size} 输出",
  probeFlapping: "频繁波动，已合并未逐条发送",
};

const en = {
  siteExists: "A site with this domain already exists; edit it in the list",
  commandBytes: "{n}/{max} bytes; upload a longer script with Files and run it by path",
  cancelTask: "Cancel",
  trafficNoLimit: "This period · no traffic limit set",
  fileRead: "Could not read the file",
  fileWrite: "Could not save the file",
  fileNotFound: "{what}: it does not exist",
  fileDenied: "{what}: permission denied (the Agent's account cannot access it)",
  fileIsDir: "{what}: it is a directory, not a file",
  fileReadOnly: "{what}: the file system is read-only",
  fileNoSpace: "{what}: no space left on the disk",
  restoreSafety: "Pre-restore safety copy",
  restoreSafetyHint: "What the target held before an overwriting restore; deleted automatically after {date}",
  upgradable: "Panel version {v}; {n} hosts can be upgraded.",
  upgradableOne: "Panel version {v}; 1 host can be upgraded.",
  upgradeFailed: "The last upgrade failed on {n} hosts.",
  upgradeFailedOne: "The last upgrade failed on 1 host.",
  deletedHost: "deleted host ({id})",
  outputOmitted: "{size} of output omitted; the terminal could not keep up",
  probeFlapping: "Flapping; held, not sent one by one",
};

definePageMessages("inspectionFixes", zh, en);
