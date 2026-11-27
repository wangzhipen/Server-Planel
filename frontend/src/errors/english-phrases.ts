// English error phrases the server and Agents store as data (task errors,
// notification details, probe results, parallel-check results). In the
// Chinese interface they read in Chinese; longer phrases come first so a
// phrase inside a longer one is not replaced on its own.
const phrases: Array<[string, string]> = [
  // The Docker broker's project errors (internal/dockerbroker failure(...)); a test keeps this list complete.
  ["Project no longer meets the administrator policy; review its configuration", "项目不再符合管理员设定的策略，请检查它的配置"],
  ["Project resource budget is exhausted; remove unused managed containers or reduce CPU and memory", "项目资源额度已用完，请删除不用的托管容器，或减少 CPU 和内存"],
  ["Existing project contains containers outside its managed ownership", "已有项目里有不归面板管理的容器"],
  ["Existing managed project configuration could not be verified", "无法核对已有托管项目的配置"],
  ["Existing managed project containers could not be verified", "无法核对已有托管项目的容器"],
  ["Existing managed project configuration is invalid", "已有托管项目的配置无效"],
  ["Stop the managed project before changing its uploaded files", "请先停止托管项目，再修改上传的文件"],
  ["Project configuration is unavailable for the current user", "当前用户无法使用这个项目配置"],
  ["Managed project data directory could not be verified", "无法核对托管项目的数据目录"],
  ["Managed project storage could not be inspected", "无法检查托管项目的存储"],
  ["Managed project storage could not be verified", "无法核对托管项目的存储"],
  ["Managed project data could not be removed", "无法删除托管项目的数据，项目可能还有容器，请先停止并删除它们"],
  ["Managed project storage is unprotected", "托管项目的存储没有受到保护"],
  ["Project file permissions could not be prepared", "无法设置项目文件的权限"],
  ["Project file generation preparation failed", "准备项目文件失败"],
  ["Project file generation is unprotected", "项目文件没有受到保护"],
  ["Project file generation is invalid", "生成的项目文件无效"],
  ["Project configuration persistence failed", "保存项目配置失败"],
  ["Project file read verification failed", "项目文件读取校验失败"],
  ["Structured project execution is unavailable", "无法执行项目操作"],
  ["Protected project storage is unavailable", "受保护的项目存储不可用"],
  ["Protected project policy is unavailable", "受保护的项目策略不可用"],
  ["Project directory preparation failed", "准备项目目录失败"],
  ["Project contains unmanaged containers", "项目里有不归面板管理的容器"],
  ["Another project operation is active", "另一个项目操作正在进行"],
  ["Project files exceed the size limit", "项目文件超过大小限制"],
  ["Project file verification failed", "项目文件校验失败"],
  ["Project policy persistence failed", "保存项目策略失败"],
  ["Project file persistence failed", "保存项目文件失败"],
  ["Immutable project files do not match", "受保护的项目文件和记录不一致"],
  ["Project file metadata is invalid", "项目文件信息无效"],
  ["Project configuration is invalid", "项目配置无效"],
  ["Project file name is invalid", "项目文件名无效"],
  ["Project lock is unprotected", "项目锁没有受到保护"],
  ["Project lock is unavailable", "项目锁不可用"],
  ["Project request is invalid", "项目请求无效"],
  ["Project action is invalid", "项目操作无效"],
  ["Project policy is invalid", "项目策略无效"],
  ["agent tunnel session is unavailable", "主机 Agent 隧道已断开，请检查主机或重启 Agent"],
  ["agent tunnel is unavailable", "主机 Agent 隧道已断开，请检查主机或重启 Agent"],
  ["docker operation unavailable", "Docker 服务当前不可用，请确认主机上的 Docker 已启动"],
  ["docker access unavailable", "无法访问主机上的 Docker 服务"],
  ["directory usage scan timed out; try a smaller path such as /var or /opt", "目录占用扫描超时，请尝试缩小目录范围（如 /var 或 /opt）"],
  ["the registry could not be reached; configure a registry mirror or a proxy for the Docker daemon. Detail: ", "无法连接镜像仓库，请为 Docker 配置镜像加速或代理。详情："],
  ["AI provider request was sent but its outcome is unknown", "AI 服务请求已发出，但不知道是否成功"],
  ["a scan of this kind is already running on the host", "这台主机上已有同类扫描在运行"],
  ["AI reasoning effort is not verified for this provider and model", "这个模型的推理强度尚未验证"],
  ["AI provider retry budget exhausted", "AI 服务多次出错，已停止重试"],
  ["AI provider authentication failed", "AI 服务鉴权失败，请检查 API Key"],
  ["AI request is already in progress", "AI 请求正在进行中"],
  ["AI provider request timed out", "AI 服务请求超时"],
  ["AI provider model unavailable", "AI 模型不可用"],
  ["AI provider quota exceeded", "AI 服务额度已用完"],
  ["AI provider is unavailable", "AI 服务不可用"],
  ["AI service unavailable", "AI 服务不可用"],
  ["host agent is offline; the page works again once it reconnects", "主机 Agent 离线，重新连上后页面会自动恢复"],
  ["host agent is offline", "主机 Agent 离线"],
  ["agent is offline", "Agent 离线"],
  ["image pull failed: ", "镜像拉取失败："],
  ["image pull failed", "镜像拉取失败"],
];

const escape = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const pattern = new RegExp(phrases.map(([english]) => escape(english)).join("|"), "gi");
const lookup = new Map(phrases.map(([english, chinese]) => [english.toLowerCase(), chinese]));

/** The text with every known English error phrase in Chinese. */
export function chineseErrorPhrases(text: string) {
  return text.replace(pattern, (match) => lookup.get(match.toLowerCase()) ?? match);
}
