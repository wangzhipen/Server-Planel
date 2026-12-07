import { localize } from "@/i18n";
import "@/i18n/pages/docker-failures";
import { translate } from "@/i18n";

// The Docker broker and service report a closed set of English sentences
// (internal/service/docker/service.go); host output never reaches them.
const FAILURES: Array<[string, string]> = [
  ["同名的网络或容器已存在", "A network or container with this name already exists"],
  ["读取不到管理员设置的镜像与资源策略", "Administrator image and resource policy is unavailable"],
  ["另一个操作正在进行，请等它完成后再试", "Another managed operation is active"],
  ["另一个操作正在进行，请等它完成后再试", "Another project operation is active"],
  ["拉取后仍找不到这个镜像", "Approved image is unavailable after pull"],
  ["容器超出了允许的镜像、资源、端口或数据目录范围", "Container exceeds the approved image, resource, port or data directory policy"],
  ["连不上镜像仓库；请检查主机的 DNS 和外网 HTTPS，或换一个能访问的镜像", "Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image"],
  ["镜像仓库限流了；请稍后再试，或换一个镜像", "Container image registry rate limit exceeded; retry manually later or select an approved image"],
  ["容器名称已被占用，或无法检查", "Container name is already used or could not be checked"],
  ["镜像里找不到启动命令；请检查启动命令", "Container start command was not found in the image; check the start command"],
  ["Agent 不可用，无法操作 Docker", "Docker Agent is unavailable"],
  ["这台主机的 SSH 账号没有 Docker 权限；请配置受限 Docker 代理", "Docker access denied for the host SSH account; configure a restricted Docker broker"],
  ["这台主机上的 Docker 代理不允许这个操作，升级 Agent 后再试", "Docker broker rejected the requested action"],
  ["这台主机上的 Docker 代理不允许这个操作，升级 Agent 后再试", "Restricted Docker broker rejected the request"],
  ["容器已不存在", "Docker container is no longer available"],
  ["这个容器不归面板管理，或已不可用", "Docker container is not managed by Server Panel or is unavailable"],
  ["这台主机的 Docker 版本不支持所需的容器选项", "Docker engine does not support a required container option"],
  ["主机拒绝了这个 Docker 操作", "Docker host access was denied"],
  ["主机拒绝了这个 Docker 操作", "Docker host denied the operation"],
  ["主机磁盘已满", "Docker host storage is full"],
  ["Docker 网络无法接入容器，网桥可能已丢失；请在主机上重启 Docker", "Docker network could not attach the container; the bridge may be missing, restart Docker on the host"],
  ["Docker 操作失败，详情可查看主机上的 Docker 日志", "Docker operation failed"],
  ["Docker 操作超时", "Docker operation timed out"],
  ["Docker 请求无效", "Docker request is invalid"],
  ["Docker 运行时无法启动容器", "Docker runtime could not start the container"],
  ["Docker 内置网络不能修改", "Docker's built-in networks cannot be changed"],
  ["主机的连接方式变了；请刷新 Docker 状态", "Host access mode changed; refresh Docker state"],
  ["可用内存或资源配额不足", "Live memory or cumulative managed resource budget is insufficient"],
  ["无法删除项目数据", "Managed project data could not be removed"],
  ["项目配置超出了允许的镜像、资源、端口或挂载范围", "Project configuration exceeds the approved image, resource, port or mount policy"],
  ["镜像不在这台主机允许的列表里，请到 Compose 页面的镜像策略里添加", "The image is not on this host's approved list"],
  ["每个服务都要设置 cpus 和 mem_limit，且不能超过这台主机的上限", "Each service must set cpus and mem_limit within this host's limits"],
  ["端口要写明监听地址，如 127.0.0.1:18080:80 或 0.0.0.0:18080:80，并在这台主机允许的范围内", "Published ports must name the address, like 127.0.0.1:18080:80, and stay within this host's allowed range"],
  ["Compose 文件里有面板不允许的字段", "The Compose file uses a field the panel does not allow"],
  ["项目配置无效", "Project configuration is invalid"],
  ["项目包含不归面板管理的容器", "Project contains unmanaged containers"],
  ["项目已不符合管理员策略；请检查配置", "Project no longer meets the administrator policy; review its configuration"],
  ["项目资源配额已用完；请删除不用的容器，或减少 CPU 和内存", "Project resource budget is exhausted; remove unused managed containers or reduce CPU and memory"],
  ["受限 Docker 代理不可用", "Restricted Docker broker is unavailable"],
  ["受限 Docker 代理返回了无效响应", "Restricted Docker broker returned an invalid response"],
  ["请先停止容器再删除", "Stop the container before deleting it"],
  ["请先停止项目再修改上传的文件", "Stop the managed project before changing its uploaded files"],
  ["CPU 或内存限制超出了这台主机允许的范围", "The CPU or memory limit is outside what this host allows"],
  ["镜像正被容器使用", "The image is in use by a container"],
  ["网络正被容器使用", "The network is in use by a container"],
];

// The pull failures start with a fixed sentence; the rest quotes the host.
const PULL_FAILURES: Array<[string, string]> = [
  ["连不上镜像仓库；请配置镜像加速或给 Docker 配置代理。", "the registry could not be reached"],
  ["镜像或标签不存在，或仓库要求登录。", "the image or tag does not exist"],
  ["主机磁盘空间不足。", "the host is out of disk space"],
  ["这个镜像没有适合这台主机 CPU 架构的版本。", "the image has no build"],
];

/** The reader's sentence for a Docker task failure; unknown text stays as it is. */
export function dockerFailure(message: string) {
  // "任务执行失败: " is the task center's prefix on every failure.
  const text = message.replace(/^任务执行失败:\s*/, "").trim();
  const pull = /^image pull failed:\s*(.*)$/s.exec(text);
  if (pull) {
    const known = PULL_FAILURES.find(([, start]) => pull[1].toLowerCase().startsWith(start));
    return known ? localize(known[0], pull[1]) : translate("dockerFailures.imagePullFailed", { detail: pull[1] });
  }
  const known = FAILURES.find(([, english]) => english === text);
  return known ? localize(known[0], known[1]) : text;
}
