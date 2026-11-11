# 产品成熟度第一批工程收尾

当前入口：http://111.230.247.203:8080。生产 Panel `v1.1.0-files-stream-700dd3c-prod-rc1`，源码 `700dd3cd7e5c7797937fd700b7e0f52e0235d2cf`，schema27；web01 专用 V8 Agent 仍为 e2a5e20，broker c1015f6。报告提交与运行提交分开，安装组件兼容依据见 `component-update-scope.json`。仅登录/文件，VMLab 暂停，web01 未部署 Panel。

## 实现与保证范围

- 大文件：页面内下载上限8MiB，超过阈值走正式host-access二进制HTTP下载；统一HostConnection选择Agent Tunnel或受控SFTP，无直连回退。服务端先在私有临时文件准备、校验并读回SHA256，然后原生HTTP流式交付；256MiB协议上限、两个槽位、640MiB空间预检及有界准备/写出时间。取消/失败释放临时文件。大文件进度与取消由浏览器下载管理器负责，页面不宣称已保存或伪造百分比。ETag用于避免不同内容的Range拼接。临时落盘与浏览器native内存不等同于JS堆。
- 保存：读取提供SHA256版本；写入执行端再次检查旧版本，并串行协调执行器内编辑。两份旧基线只能一份成功，冲突保留草稿并提供比较与明确覆盖。普通无版本写入仅能排他创建。Unix/SFTP版本替换保留普通权限和所有权；不能保留时拒绝。Windows保留ACL采取受保护的原位写入，不声明原子替换。上述不是针对任意外部写入者的OS CAS，能力字段明确externalWriterCAS=false。
- 移动：Linux使用RENAME_NOREPLACE，Windows使用不替换目标的MoveFile。SFTP普通文件使用排他hardlink创建目标再移除源；后一步失败明确保留两份，不宣称成功。不支持扩展或安全目录移动时拒绝，不再以先判断存在再覆盖式rename冒充保证。跨文件系统移动不作复制删除回退。
- 权限：stat/list提供实际Unix位（含特殊位显示；修改仍只允许普通位）；缺失继续未知。正式chmod仅三位八进制、单对象非递归，禁止特殊位、所有权变更和授权根本身。权限/路径/Host访问仍由既有非特权连接身份及allowedRoots执行；操作后必须stat读回。旧Agent无能力时禁用入口。
- 上传补充：新上传排他创建，不能在检查与开始之间截断另一个会话的新目标；恢复上传取消不删除原文件；同步、关闭及实际哈希读取错误不吞掉；SFTP通过排他hardlink发布上传，不替换同期出现的目标，且重新读取已发布内容核对实际SHA256。复制失败不删除碰撞的已有目标。
- 登录：保持原生POST及认证保护。返回页面解锁提交，结果不明时提供检查当前会话入口，再由用户手动提交；不自动重复认证。不承诺断网后恢复已丢失的Cookie或设备密码管理器行为。


## 慢下载根因与修复

历史 e2a5e20：16MiB 在 Windows HTTP 客户端完整通过（328.03秒）；32MiB 的330秒客户端预算先主动取消，不能凭200判成功。扩到900秒后仍发生响应截断，Nginx记录上游提前关闭；同一公开入口的直连对照也截断，Windows系统代理不是唯一原因。源码存在准备和发送阶段的固定五分钟期限，会截断仍有进展的慢请求。历史证据分别保留在 production-api-ws-16m.json、production-api-ws-32m.json、production-api-ws-32m-bounded.json、production-api-ws-direct.json，不算最终候选通过。

最终修复：准备阶段每次接收帧具有五分钟空闲预算；发送阶段每次读取续约五分钟写出空闲预算。两阶段共用同一两小时总寿命，取消向下传递，保留两个槽位、容量预检及清理。回归覆盖活跃进展、停滞、父级取消、timer释放、硬上限、失败不消费源和Range定位。没有通过降低容量或放宽鉴权解决。

## 当前候选真实生产结果

正式账号密码认证后的 runtime 与 release manifest 的源码、版本、schema、协议、契约、前端及feature hash逐项一致；实际进程路径与 current 同候选。公开入口实际返回的 index.js、index.css、file-manager-page.js 均与候选 SHA-256 一致，见 release-700dd3c/static-delivery.json。这是HTTP交付证据，不是页面视觉。

正式 Files WS：两编辑会话旧基线后写 FILE_CONFLICT，先写内容保留；chmod640真实读回；特殊位、错误八进制、注入和越界拒绝；重命名碰撞时两文件保留；未认证和无Host授权成员下载拒绝。

| 文件大小 | 收到响应头 | 总耗时 | 结果 |
| --- | --- | --- | --- |
| 16 MiB | 83.83 s | 131.33 s | 完整字节及 SHA-256 一致 |
| 32 MiB | 157.5 s | 253.8 s | 完整字节及 SHA-256 一致 |
| 64 MiB | 322.76 s | 514.13 s | 完整字节及 SHA-256 一致 |
| 128 MiB | 696.57 s | 1080.73 s | 完整字节及 SHA-256 一致 |

下载来自当前生产 Panel 经 Agent Tunnel 获取 web01 本轮文件。fixture由正式终端独立会话生成，实际会话ID见 production-api-ws-final.json；无Direct SSH回退。表中客户端是生产服务器上的正常认证HTTP客户端，访问同一公开入口，不是通过SSH读取文件，也不是Windows浏览器保存或性能证据。耗时不能与历史Windows代理链路作直接改善对比。当前已通过样本：16MiB、32MiB、64MiB、128MiB。本轮结果：**PASS_REAL_API_WS**。

资源与会话核验：本轮测试目录与文件全部通过产品回收，剩余0；临时成员删除、验收管理员停用及会话撤销均核验通过。Panel私有挂载命名空间的受控下载临时文件最终为0，见download-staging-observations.json。仅处理本轮资源，业务数据、旧Agent、共享服务与VM数据不变。

隔离Linux执行器二进制目录 `/tmp/server-panel-file-boundary-c695443-1791602796` 按已有记录保留；Agent安装stage与回滚备份保留。未扩大到这些目录进行SSH文件删除。

## 本地与隔离证据

真实组件/登录模板本地检查 20 项，结果 PASS_LOCAL。包含未保存关闭/路由/标签保护、放弃、保存后离开、失败保留草稿、冲突比较、重复保存、重新连接、跨主机、覆盖确认、批量部分失败、权限读回、能力说明与超限下载拒绝。390/768/1366明暗主题和CSS200%缩放截图均为LOCAL_FIXTURE/LOCAL_TEMPLATE。

页面JS堆样本：16 MiB native download：34.81→35.78 MB；32 MiB native download：37.91→38.86 MB；64 MiB native download：35.29→36.26 MB。不包含浏览器native、下载管理器及Node夹具内存，不能据此声明整个浏览器总内存有界。输入到下一动画帧仅为本地样本，不是生产点击性能。Go HTTP回归另覆盖16/32/128MiB完整性、容量、取消、授权和清理；web01低权限Linux执行器六项历史实测仅复用未变更执行路径。来源、具体测量和截图见 local/source-provenance.json、local/results.json、linux-executor-tests.json。

## 发布、备份与保护

已提交源码700dd3c完整门禁PASS，731.61秒，含Go test/race/vet/build、前端类型/测试/生产构建、Contract/Manifest及规定安全检查；npm ci与包校验在独立release源中执行。包SHA256：6a1fe7d8dbaf6336d143836898c3ea89eb2a94a1df75718143674a4faaa66d22。证据集中在release-700dd3c/。原工作区16项静态资源未改变，不使用其dirty清单构建。

PostgreSQL/配置备份 `/opt/server-panel/backup/maturity-closure-20261010T054548Z`：Fc archive目录及SHA核验，无恢复或迁移，schema27不变。直接回滚 `/opt/server-panel/releases/v1.1.0-files-closure-e2a5e20-prod-rc1`，旧80ccc9b也保留；Agent安装备份 `/var/lib/server-panel-agent-installer/20261010T040822Z-82311` 保留。运行依赖审计0项；既有开发依赖11项advisory未在本批扩大升级。

## 使用与剩余边界

文件下载超过8MiB交由浏览器管理，页面只表示已请求，隐藏未知字节进度；256MiB以上预先明确拒绝。编辑冲突保留草稿，重新读取比较后才能明确覆盖；保存失败不更新基线。权限只改选中对象普通三位八进制，不递归。

生产视觉、真实软键盘、密码管理器、原生缩放及新候选Windows大文件保存/native内存尚未验证；不将接口结果写成体验成熟。应用内版本保护不提供任意外部程序或跨执行器进程的OS CAS。SFTP目录安全移动、所有权和特殊位修改不支持，实际OS身份无权chmod生产用例仍待验。无权限Host与路径边界拒绝已有对应实测，不扩大为全部竞态保证。

- [桌面文件界面（本地）](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/files-1366-light.png)
- [390宽文件编辑（本地）](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/files-390-dark.png)
- [390宽登录反馈（本地）](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/login-390-light.png)

矩阵只更新第一批对应行，历史字段单独保存在product-maturity-batch1-history-2026-10-10.csv。未进入第二批，未据此宣布所有模块成熟或P0/P1为零。
