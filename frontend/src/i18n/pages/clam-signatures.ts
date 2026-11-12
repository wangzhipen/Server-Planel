// Copy for ClamAV signature databases and offline updates.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "病毒库与离线更新",
  load: "查看病毒库",
  loading: "正在读取…",
  database: "{name} · 版本 {version} · {count} 条特征 · {built}",
  noFiles: "病毒库目录里还没有病毒库文件。",
  directory: "病毒库目录：{dir}",
  source: "更新来源",
  official: "官方服务器",
  mirror: "内网镜像：{url}",
  updateNow: "立即更新",
  mirrorLabel: "内网镜像地址",
  mirrorHint: "没有外网时，在内网搭一个病毒库镜像（例如在能上网的机器上用 cvdupdate 下载后用任意 HTTP 服务发布），填它的地址；留空改回官方服务器。",
  saveMirror: "保存并更新",
  importLabel: "从主机上的目录导入",
  importHint: "把 main / daily / bytecode 的 .cvd 或 .cld 文件用「文件」上传到主机上的一个目录，再从这里导入；每个文件导入前都会校验是不是有效的 ClamAV 病毒库。",
  importDir: "/root/clamav-offline",
  import: "导入",
  imported: "已导入：{files}",
  skipped: "已跳过（不是有效的病毒库）：{files}",
  openFiles: "在文件管理中打开",
};

const en: typeof zh = {
  title: "Signatures and offline updates",
  load: "Show signatures",
  loading: "Reading…",
  database: "{name} · version {version} · {count} signatures · {built}",
  noFiles: "The signature folder has no databases yet.",
  directory: "Signature folder: {dir}",
  source: "Update source",
  official: "Official servers",
  mirror: "Private mirror: {url}",
  updateNow: "Update now",
  mirrorLabel: "Private mirror address",
  mirrorHint: "Without internet access, run a signature mirror inside your network (for example download with cvdupdate on a machine that has internet and publish the folder over HTTP) and enter its address; leave it empty for the official servers.",
  saveMirror: "Save and update",
  importLabel: "Import from a folder on the host",
  importHint: "Upload the main / daily / bytecode .cvd or .cld files to a folder on the host with Files, then import them here; each file is checked to be a valid ClamAV database first.",
  importDir: "/root/clamav-offline",
  import: "Import",
  imported: "Imported: {files}",
  skipped: "Skipped (not valid databases): {files}",
  openFiles: "Open in Files",
};

definePageMessages("clamSignatures", zh, en);
