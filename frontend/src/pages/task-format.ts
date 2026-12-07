import { englishServerMessage } from "@/errors/server-message-lookup";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { localize, pickLanguage } from "@/i18n";
import "@/i18n/pages/task-format";
import { translate } from "@/i18n";

const dockerVerbs: Record<string, [string, string]> = {
  create: ["创建容器", "Create container"],
  start: ["启动容器", "Start container"],
  stop: ["停止容器", "Stop container"],
  restart: ["重启容器", "Restart container"],
  remove: ["删除容器", "Remove container"],
  image_pull: ["拉取镜像", "Pull image"],
  image_remove: ["删除镜像", "Remove image"],
  container_update: ["修改容器限制", "Change container limits"],
  network_create: ["创建网络", "Create network"],
  network_remove: ["删除网络", "Remove network"],
  project_save: ["保存 Compose 项目", "Save Compose project"],
  project_up: ["启动 Compose 项目", "Start Compose project"],
  project_stop: ["停止 Compose 项目", "Stop Compose project"],
  project_restart: ["重启 Compose 项目", "Restart Compose project"],
  project_down: ["关闭 Compose 项目", "Take down Compose project"],
  project_delete: ["删除 Compose 项目", "Delete Compose project"],
  project_uninstall: ["卸载 Compose 项目", "Uninstall Compose project"],
};

// taskTitle turns the internal names some producers store ("install
// market:redis", "Docker image_pull nginx:1.27") into a readable title.
// Names that are already written for people pass through unchanged.
export function taskTitle(name: string) {
  const text = String(name || "").trim();
  let match = /^(install|uninstall|upgrade) market:(\S+)(.*)$/.exec(text);
  if (match) {
    const [, verb, app, rest] = match;
    const label = verb === "install" ? translate("taskFormat.install") : verb === "uninstall" ? translate("taskFormat.uninstall") : translate("taskFormat.upgrade");
    return `${label} ${app}${rest}`;
  }
  match = /^Docker (\w+)\s*(.*)$/.exec(text);
  if (match && dockerVerbs[match[1]]) {
    const [zh, en] = dockerVerbs[match[1]];
    return `${localize(zh, en)} ${match[2]}`.trim();
  }
  return localize(text, englishServerMessage(text) || text);
}

// bilingualText picks one side of "中文 / English" and "来源 / Source: 内容".
export function bilingualText(text: string) {
  const value = String(text || "");
  const prefixed = /^(.+?) \/ ([A-Za-z ]+): (.*)$/.exec(value);
  if (prefixed) return pickLanguage(`${prefixed[1]}：${prefixed[3]}`, `${prefixed[2]}: ${prefixed[3]}`);
  const whole = /^(.+?) \/ ([\x20-\x7e]+)$/.exec(value);
  if (whole) return pickLanguage(whole[1], whole[2]);
  const picked = embeddedBilingual(mixedPhrases(value));
  // "处置失败：「名称」/ Fix failed": the English half names the same thing.
  const quoted = /^(.*「(.+?)」)\s?\/ ([A-Za-z][\x20-\x7e]*)$/.exec(picked);
  if (quoted) return pickLanguage(quoted[1], `${quoted[3]}: ${quoted[2]}`);
  // Chinese-only server text (probe and security alert titles, U-04) reads
  // in English when the panel knows the message.
  return pickLanguage(chineseErrorPhrases(picked), (/[一-鿿]/.test(picked) && englishServerMessage(picked)) || picked);
}

// Runbook step errors carry both languages side by side with no separator
// ("检查未通过 check failed: 退出码 exit code 1").
const mixed: Array<[RegExp, string, string]> = [
  [/检查未通过 check failed/g, "检查未通过", "check failed"],
  [/退出码 exit code/g, "退出码", "exit code"],
  // Host insight alerts (internal/insight).
  [/明显高于平常 \S+ far above normal/g, "明显高于平常", "is far above normal"],
  [/磁盘预计 ([\d.]+) 天后写满 Disk full in about [\d.]+ days/g, "磁盘预计 $1 天后写满", "disk full in about $1 days"],
  [/已恢复正常 Back to normal/g, "已恢复正常", "Back to normal"],
];

function mixedPhrases(text: string) {
  return mixed.reduce((value, [pattern, zh, en]) => value.replace(pattern, pickLanguage(zh, en)), text);
}

// A "中文 / English" name inside a longer sentence, such as a built-in
// runbook in "回滚：重启失败的服务 / Restart failed services · 面板主机":
// the Chinese half starts with a Chinese character after a separator, the
// English half is plain words up to the next separator.
// The Chinese half may span a "，" and the English half a ";" or ",": a
// whole sentence in each language ("…，已自动恢复旧版本 / The new … starting;
// the old version was restored").
const embeddedPair = /([一-鿿][^·：:「」（）()/。\n]*?) \/ ([A-Za-z][A-Za-z0-9 ',;-]*[A-Za-z0-9])/g;

/** Keeps one language of every "中文 / English" pair in a sentence. */
export function embeddedBilingual(text: string) {
  return text.replace(embeddedPair, (_, zh: string, en: string) => pickLanguage(zh, en));
}

export const TASK_SOURCES = ["software", "docker", "backup", "deployment", "security", "transfer", "files", "operations", "batch", "database", "vmlab", "k8s", "runbook", "blueprint", "drill"];

export function taskSourceLabel(source: string) {
  const labels: Record<string, [string, string]> = {
    software: ["软件", "Software"],
    docker: ["容器", "Containers"],
    backup: ["备份", "Backups"],
    deployment: ["部署", "Deployments"],
    security: ["安全", "Security"],
    transfer: ["文件传输", "Transfers"],
    files: ["文件", "Files"],
    operations: ["主机操作", "Host operations"],
    batch: ["批量操作", "Batch"],
    database: ["数据库", "Databases"],
    vmlab: ["虚拟机", "VM lab"],
    runbook: ["预案", "Runbooks"],
    k8s: ["K8s 集群", "K8s clusters"],
    blueprint: ["一句话上线", "Launches"],
    drill: ["还原验证", "Restore drills"],
    ai: ["AI 助手", "AI assistant"],
  };
  const label = labels[String(source || "").toLowerCase()];
  return label ? localize(label[0], label[1]) : source;
}

export function taskDuration(startedAt?: string, finishedAt?: string) {
  const start = Date.parse(String(startedAt || ""));
  const end = Date.parse(String(finishedAt || ""));
  if (!Number.isFinite(start) || !Number.isFinite(end) || start <= 0 || end <= 0 || end < start) return "";
  const seconds = Math.round((end - start) / 1000);
  if (seconds < 60) return localize(`${seconds} 秒`, `${seconds}s`);
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return localize(`${minutes} 分 ${seconds % 60} 秒`, `${minutes}m ${seconds % 60}s`);
  return localize(`${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分`, `${Math.floor(minutes / 60)}h ${minutes % 60}m`);
}
