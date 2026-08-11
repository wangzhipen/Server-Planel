# 软件一键安装模块

## 目标

软件安装模块在不改变现有单页架构的前提下，为已通过连接测试的 Linux 服务器提供可审计的一键二进制安装。模块不会接受用户提交的任意 Shell 命令；软件名称、版本、包名、服务名和安装脚本均由服务端白名单生成。

LNMP、LAMP、LAPP、LNTP、LATP 与 K8s 单节点（K3s）和普通组件一样作为产品卡片展示。组合产品可以选用预设版本配置，或为 Nginx/Apache、PHP/Tomcat、MySQL/PostgreSQL 分别选择目录中登记的版本；服务端会再次校验每个模块版本，客户端提交未知版本不会进入预检或安装。

## 工作流

兼容性扫描对同一 yum/dnf 软件的候选版本合并为一次仓库查询，官网回退探测在隔离的临时目录中并行执行并设置清理陷阱；这样不会因逐版本串行查询导致接口超时。只有仓库查询或官网索引真实返回匹配结果时，版本才会标记为可用。

1. 前端从 `GET /api/software/catalog` 读取组件及版本目录。
2. 用户选择组件后，`POST /api/software/compatibility` 通过一次 SSH 环境探测和一组带边界标记的仓库查询；仓库没有匹配包时，只对已登记且能按当前系统/架构实时探测到官网资源的版本启用官方二进制回退。
3. `POST /api/software/preflight` 使用 SSH 读取 `/etc/os-release`、CPU 架构、包管理器和 init 系统。
4. 服务端根据软件、版本和服务器平台生成安装计划。
5. 所有版本（包括发行版推荐版）先查询目标软件仓库是否有可用二进制包；明确版本优先匹配仓库返回的版本前缀。仓库索引缺失、不可解析或无匹配版本时，Node.js、OpenJDK、Apache Tomcat、Docker 会按官方索引/接口探测当前 CPU 架构的二进制包，Nginx 的 RHEL 系发行版推荐版会探测 nginx.org 签名仓库；其他组件没有可验证回退源时明确阻止安装，不会静默替换成未知版本。
6. 前端申请一次性 WebSocket ticket，并连接 `/ws/software-install`。
7. 后端重新执行预检，然后通过 SSH 流式执行静态生成的安装脚本。
8. 安装脚本创建工作目录、解析依赖、安装二进制包、启动发行版服务（官方独立运行时保存在工作目录并验证可执行文件）、查询实际版本并写入 `install-info.txt`。
9. “一键删除”复用同一套 SSH/WebSocket 通道：发行版包先预检已安装版本、停止并禁用服务后再卸载；官方独立运行时仅在发现同一工作目录的 `source=official-binary` 安装记录后清理其运行目录和缓存。两种模式都会保留工作目录、日志和卸载记录。

## 支持矩阵

| 能力 | 当前支持 |
| --- | --- |
| CPU | amd64、arm64 |
| 包管理器 | apt、dnf、yum、zypper、apk、pacman |
| init | systemd、OpenRC；其他 init 环境可安装包但不自动启动服务 |
| 认证 | SSH 密码或私钥；凭证只在请求和任务内存中使用 |
| 并发 | 每个面板用户最多 2 个软件安装任务 |
| 超时 | SSH 握手 30 秒；单个安装任务 45 分钟 |

目录中的上游版本分支于 2026-08-09 对照各项目官方发布页校准。版本是否可在某台服务器上安装，仍以该服务器仓库预检结果为准。

“支持包管理器”不代表每个发行版仓库都提供目录中的每一个组件或旧版本。Node.js、OpenJDK、Tomcat、Docker 的官网回退只覆盖 amd64/arm64 且排除 Alpine，并且每个版本都要现场探测下载索引成功；Nginx 官网回退只覆盖 dnf/yum 的 amd64/arm64 发行版推荐版。例如某些数据库和中间件仍需要厂商仓库；当仓库元数据与官方回退都不可用时，当前模块会阻止安装并输出原因，不执行不可信的远程安装脚本。CentOS 7 等停止维护的系统是否可安装，取决于服务器现有仓库或官网资源是否提供明确匹配的二进制包。

前端的版本目录用于展示新旧常用分支，不等于目标服务器全部可安装。组件选中后会以当前服务器仓库和已登记官方端点的实时结果禁用不可用组合，并在版本提示中标注“发行版仓库”或“官网二进制”；Pacman 仅开放发行版推荐版，因为滚动仓库无法可靠锁定历史同步包。只有经过签名校验、架构映射和版本验证的来源才能作为回退接入，不会自动注入未知第三方源。

兼容性和预检接口共享每 IP 每分钟 20 次的限流，并且同一面板用户最多同时执行 2 个 SSH 探测；安装 WebSocket 仍独立执行每用户最多 2 个任务的并发控制。

兼容性回归覆盖 Ubuntu/Debian 的 apt、RHEL/CentOS/Alma/Rocky/Amazon Linux 的 dnf/yum、openSUSE 的 zypper、Alpine 的 apk 和 Arch 的 pacman。实际可用版本仍以目标机仓库元数据为准；没有仓库包的组件只有在已登记官网端点、系统发行版和 CPU 架构均匹配时才会启用二进制回退。

## 目录与二进制位置

主流发行版回归覆盖 Ubuntu/Debian（apt）、RHEL/CentOS/Alma/Rocky/Amazon Linux（dnf/yum）、openSUSE（zypper）、Alpine（apk）和 Arch（pacman）。当发行版仓库没有包时，Apache Kafka、Apache ZooKeeper、Elasticsearch、MySQL Community Generic Linux 与既有运行时一样仅使用已登记的 HTTPS 官方归档；Apache 归档先探测版本索引，Kafka/ZooKeeper 下载校验 SHA512，MySQL 先检查 glibc 2.28+ 并校验 MD5，所有回退都要求 amd64/arm64 架构匹配并验证解包后的运行时文件。

官网归档属于大文件传输，下载函数的单次超时为 900 秒并保留失败重试；兼容性探测仍使用短超时，不会因为下载容错策略拖慢版本检测。

用户选择的是软件安装工作目录，结构为：

```text
<目标目录>/<软件 ID>/<所选版本>/
├── packages/
├── unpack/             # 官网二进制解包过程（仅官方回退）
├── runtime/            # 官网独立运行时（仅官方回退）
├── install-info.txt
└── logs/
```

下载到的软件二进制包缓存在 `packages/`；APT、DNF、YUM 与 Pacman 使用各自缓存参数，Zypper 使用 `.keep_packages`/`.no_auto_prune` 标记，APK v3 使用预下载缓存，APK v2 先执行递归 fetch。官方二进制回退额外使用 `unpack/` 和 `runtime/`，Node.js 会校验 SHA256，其余官方端点通过 HTTPS、架构匹配和可执行文件版本验证。发行版包的可执行文件、服务单元、系统配置和数据目录仍由发行版包管理器放入标准系统位置；官方独立运行时只放入用户选择的工作目录，不伪造系统包记录。

## 安全边界

- 软件 ID 和版本必须存在于服务端目录。
- 目标目录必须是长度受限的安全 Linux 绝对路径，不允许 `..`、控制符或 Shell 元字符。
- SSH 主机、端口和用户名经过格式验证，密码和私钥不写入日志、代码或安装记录。
- 安装过程要求 root，不尝试交互式 sudo。
- 不使用源码编译，不使用 `curl | sh`，安装脚本不执行递归删除。
- WebSocket 使用短期、单次消费的 ticket，不在 URL 中携带 JWT。
- stdout/stderr 实时返回，失败时提供阶段和退出状态，不能把失败伪装成成功。

## 增加新软件

1. 在 `server/software/catalog.js` 增加目录元数据。
2. 在 `server/software/installer.js` 为各包管理器增加可信包名、服务名和版本命令。
3. 在 `server/test/software-catalog.test.js` 与 `server/test/software-installer.test.js` 增加公共行为测试。
4. 至少在一个支持的真实 Linux 发行版上完成预检、安装、服务健康和重复安装验证。
