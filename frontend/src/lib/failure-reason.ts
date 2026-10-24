import { localize } from "@/i18n";

export type FailureKind =
  | "connection" | "timeout" | "auth" | "permission" | "notFound" | "tableMissing" | "databaseMissing"
  | "disk" | "memory" | "port" | "package" | "network" | "image" | "conflict" | "syntax" | "service";

export type FailureReason = { kind: FailureKind; title: string; hint: string; line: string };

type Rule = { kind: FailureKind; test: RegExp; zh: [string, string]; en: [string, string] };

// Order matters: specific database messages come before the generic
// "not found" and "denied" families they also match.
const RULES: Rule[] = [
  { kind: "tableMissing", test: /table '?[\w.`]+'? doesn't exist|relation "[^"]+" does not exist|no such table|\b1146\b|unknown table/i, zh: ["表不存在", "确认表名和所选数据库；表可能已被删除或尚未创建（迁移没执行）。"], en: ["Table does not exist", "Check the table name and database; it may have been dropped or never created (missing migration)."] },
  { kind: "databaseMissing", test: /unknown database|database "[^"]+" does not exist|\b1049\b/i, zh: ["数据库不存在", "确认库名；需要时先在数据库模块里创建它。"], en: ["Database does not exist", "Check the name; create it in the database module first."] },
  { kind: "auth", test: /access denied for user|password authentication failed|authentication failed|\b1045\b|invalid credentials|unauthorized|\b401\b|permission denied \(publickey|no password supplied|wrong password/i, zh: ["认证失败（用户名或密码错误）", "核对账号、密码或密钥；密码改过后需要在面板里更新保存的凭据。"], en: ["Authentication failed", "Check the user, password or key; update the saved credential after a password change."] },
  { kind: "permission", test: /permission denied|operation not permitted|access is denied|eacces|eperm|\b403\b|forbidden|not allowed|insufficient privilege|must be (?:root|superuser)|command denied|\b1142\b|\b1044\b|requires root|sudo:/i, zh: ["权限不足", "执行账号没有这项权限：检查文件属主与权限、数据库授权，或改用有权限的账号。"], en: ["Permission denied", "The account lacks this right: check file ownership, database grants, or use a privileged account."] },
  { kind: "timeout", test: /timed? ?out|deadline exceeded|etimedout|i\/o timeout|超时/i, zh: ["执行超时", "目标响应太慢或网络不通：确认主机在线、负载正常，稍后重试。"], en: ["Timed out", "The target is slow or unreachable: check the host is online and not overloaded, then retry."] },
  { kind: "connection", test: /connection refused|econnrefused|can't connect|could not connect|no route to host|network is unreachable|connection reset|broken pipe|unexpected eof|host is down|\b2002\b|\b2003\b|dial tcp|agent (?:is )?offline|not connected/i, zh: ["连接失败", "目标服务没有运行、端口不对，或被防火墙 / 安全组拦截。"], en: ["Connection failed", "The service is not running, the port is wrong, or a firewall / security group blocks it."] },
  { kind: "network", test: /could not resolve|name or service not known|no such host|temporary failure in name resolution|curl: \(6\)|curl: \(7\)|ssl|certificate/i, zh: ["网络或域名解析失败", "检查主机的 DNS 和外网访问；证书错误时检查系统时间与 CA 证书。"], en: ["Network or DNS failure", "Check the host's DNS and internet access; for certificate errors check the clock and CA bundle."] },
  { kind: "disk", test: /no space left|disk full|enospc|quota exceeded/i, zh: ["磁盘空间不足", "清理磁盘（日志、Docker 镜像、旧备份）后重试。"], en: ["Disk full", "Free disk space (logs, Docker images, old backups) and retry."] },
  { kind: "memory", test: /out of memory|cannot allocate memory|oom|killed process|enomem/i, zh: ["内存不足", "进程因内存不足被终止：关闭不用的服务或增加内存 / Swap。"], en: ["Out of memory", "The process was killed for memory: stop unused services or add RAM / swap."] },
  { kind: "port", test: /address already in use|eaddrinuse|port is already allocated|bind: /i, zh: ["端口被占用", "已有其他程序占用该端口：停掉它或换一个端口。"], en: ["Port in use", "Another program holds the port: stop it or pick another port."] },
  { kind: "package", test: /no package .* available|nothing provides|unable to locate package|failed to download metadata|cannot find a valid baseurl|no match for argument|repo.*(?:failed|error)|epel|dependency|depsolve|E: Package/i, zh: ["软件源或依赖问题", "软件源不可用或缺少依赖：检查源配置（EPEL 等）与网络，再重试安装。"], en: ["Repository or dependency problem", "A repository is unavailable or a dependency is missing: check repositories (EPEL etc.) and network."] },
  { kind: "image", test: /pull access denied|manifest unknown|manifest for .* not found|repository does not exist|toomanyrequests|image .* not found/i, zh: ["镜像拉取失败", "镜像名或标签不对、需要登录仓库，或被限速：检查镜像地址与镜像加速配置。"], en: ["Image pull failed", "Wrong image or tag, registry login needed, or rate-limited: check the image and mirror settings."] },
  { kind: "conflict", test: /duplicate entry|duplicate key|already exists|\b1062\b|unique constraint|conflict/i, zh: ["数据或资源已存在", "名称或唯一键重复：换一个名称，或先删除已有的。"], en: ["Already exists", "A name or unique key is taken: use another one or remove the existing item."] },
  { kind: "syntax", test: /syntax error|\b1064\b|invalid (?:argument|option|syntax)|unrecognized option|parse error/i, zh: ["语法或参数错误", "命令、SQL 或配置文件有误：按提示的位置修正。"], en: ["Syntax or argument error", "The command, SQL or configuration is wrong: fix it at the reported position."] },
  { kind: "service", test: /job for .* failed|failed to start|unit .* not found|control process exited|start request repeated too quickly/i, zh: ["服务启动失败", "查看该服务的日志找到具体原因（多为配置错误或端口占用）。"], en: ["Service failed to start", "Read the service log for the cause (often a bad config or a busy port)."] },
  { kind: "notFound", test: /no such file|not found|does not exist|enoent|\b404\b|找不到|不存在/i, zh: ["文件、命令或资源不存在", "确认路径、命令或对象名；可能尚未安装或已被删除。"], en: ["Not found", "Check the path, command or name; it may not be installed or was removed."] },
];

/** Picks the most telling failure from an error message and log lines. */
export function diagnoseFailure(...sources: Array<string | undefined | null | string[]>): FailureReason | null {
  const lines = sources.flatMap((source) => Array.isArray(source) ? source : String(source || "").split(/\r?\n/)).map((line) => line.trim()).filter(Boolean);
  if (!lines.length) return null;
  // Later lines usually hold the final error; check them first.
  for (const rule of RULES) {
    for (let index = lines.length - 1; index >= 0; index--) {
      if (rule.test.test(lines[index])) {
        const line = lines[index].length > 300 ? lines[index].slice(0, 300) + "…" : lines[index];
        return { kind: rule.kind, title: localize(rule.zh[0], rule.en[0]), hint: localize(rule.zh[1], rule.en[1]), line };
      }
    }
  }
  return null;
}
