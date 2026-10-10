# 产品成熟度第一批工程收尾

当前生产运行 `v1.1.0-files-closure-e2a5e20-prod-rc1`、源码 `e2a5e20cb63369e6e70810f91c87bff4fa8d4605`、schema27。web01专用V8 Agent同源码，broker仍为c1015f6；报告HEAD不是运行提交。仅登录/文件，VMLab暂停，web01未部署Panel。

## 实现与保证范围

- 大文件：页面内下载上限8MiB，超过阈值走正式host-access二进制HTTP下载；统一HostConnection选择Agent Tunnel或受控SFTP，无直连回退。服务端先在私有临时文件准备、校验并读回SHA256，然后原生HTTP流式交付；256MiB协议上限、两个槽位、640MiB空间预检及有界准备/写出时间。取消/失败释放临时文件。大文件进度与取消由浏览器下载管理器负责，页面不宣称已保存或伪造百分比。ETag用于避免不同内容的Range拼接。临时落盘与浏览器native内存不等同于JS堆。
- 保存：读取提供SHA256版本；写入执行端再次检查旧版本，并串行协调执行器内编辑。两份旧基线只能一份成功，冲突保留草稿并提供比较与明确覆盖。普通无版本写入仅能排他创建。Unix/SFTP版本替换保留普通权限和所有权；不能保留时拒绝。Windows保留ACL采取受保护的原位写入，不声明原子替换。上述不是针对任意外部写入者的OS CAS，能力字段明确externalWriterCAS=false。
- 移动：Linux使用RENAME_NOREPLACE，Windows使用不替换目标的MoveFile。SFTP普通文件使用排他hardlink创建目标再移除源；后一步失败明确保留两份，不宣称成功。不支持扩展或安全目录移动时拒绝，不再以先判断存在再覆盖式rename冒充保证。跨文件系统移动不作复制删除回退。
- 权限：stat/list提供实际Unix位（含特殊位显示；修改仍只允许普通位）；缺失继续未知。正式chmod仅三位八进制、单对象非递归，禁止特殊位、所有权变更和授权根本身。权限/路径/Host访问仍由既有非特权连接身份及allowedRoots执行；操作后必须stat读回。旧Agent无能力时禁用入口。
- 上传补充：新上传排他创建，不能在检查与开始之间截断另一个会话的新目标；恢复上传取消不删除原文件；同步、关闭及实际哈希读取错误不吞掉；SFTP通过排他hardlink发布上传，不替换同期出现的目标，且重新读取已发布内容核对实际SHA256。复制失败不删除碰撞的已有目标。
- 登录：保持原生POST及认证保护。返回页面解锁提交，结果不明时提供检查当前会话入口，再由用户手动提交；不自动重复认证。不承诺断网后恢复已丢失的Cookie或设备密码管理器行为。

## 已执行的本地证据

真实组件、正式HTTP下载Handler、注入的本地身份/内容：16、32、64MiB下载哈希一致。JS堆样本分别约38.0→38.8、34.8→35.6、37.7→38.5MB；不包含浏览器native、下载管理器和夹具内存，不推算总体内存恒定。Go HTTP测试流式接收16/32/128MiB并对照SHA256，覆盖失败清理、取消释放、容量拒绝及未授权请求不进入执行器。

执行端回归覆盖同基线并发、排他移动不覆盖、上传碰撞、恢复取消、下载源截断与权限参数/越界；另有web01低权限身份实际执行器6项通过；生产640权限读回见下文。Dialog草稿保护、明确覆盖、重复保存、跨主机、权限表单与读回、登录返回恢复均为本地组件/模板证据。截图是LOCAL_FIXTURE/LOCAL_TEMPLATE，不是生产视觉。软键盘、真实密码管理器、原生200%缩放与生产视觉仍待验。

证据：`acceptance-results/product-maturity-batch1-closure-2026-10-10/local/results.json`、`local/source-provenance.json`、`baseline-target-identity.json`。当前矩阵将实现、具体生产子路径、本地证据与待验分开；旧字段快照保存在`product-maturity-batch1-history-2026-10-10.csv`。

## 发布和生产证据

入口：http://111.230.247.203:8080。正式认证runtime的版本、源码、schema、Agent协议、前端、契约和feature哈希与release manifest一致。生产Panel和专用Agent已更新e2a5e20，低权限身份、allowedRoots、RelayOnly和固定CA保留，broker/旧Agent不变；原工作区16项静态改动未动。

最终e2a5e20完整门禁PASS，1427.15秒，包含Go test/race/vet/build、前端检查/测试/构建、Contract/Manifest及规定安全检查。运行依赖审计0项，开发依赖仍有11项已有advisory，未扩大无关依赖升级。

数据库/配置备份：`/opt/server-panel/backup/maturity-closure-20261010T034840Z`，PostgreSQL Fc目录和hash核验。无迁移，schema27保持。回滚：`/opt/server-panel/releases/v1.1.0-maturity-batch1-80ccc9b-prod-rc1`；Agent安装器备份：`/var/lib/server-panel-agent-installer/20261010T040822Z-82311`。

正式Files WS实测：两编辑会话旧基线后写FILE_CONFLICT且先写内容保留；chmod640实际读回；特殊位、错误八进制、注入和越界拒绝；重命名碰撞拒绝且两文件保留；未登录和无Host授权成员下载拒绝。

16MiB通过正式Agent Tunnel终端生成，再经正式HTTP原生下载，完整SHA256一致，328.03秒。不是大文件上传或生产浏览器内存证据。接着终端连接中断，未定位为产品故障，32/64/128MiB不算通过。32MiB首次专项在验收客户端330秒总时限处主动取消，Nginx记录HTTP200并发送25,988,440字节；不是全文件通过，也不能据此认定服务端故障。按实测速率设置900秒有界预算补验，结果见production-api-ws-32m-bounded.json。中断上传仅约8MiB，不算大文件上传完成。

两次中断run的限定资源通过产品删除，临时成员删除、管理员停用和会话撤销核验；不清理其他数据。

证据：`acceptance-results/product-maturity-batch1-closure-2026-10-10/production-api-ws-16m.json`、`agent-install.json`、`release/release-manifest.json`、`release/deployment.txt`、`release/backup-evidence.txt`、`release/full-gate.json`。

## 剩余条件与工程限制

生产视觉、真实软键盘、密码管理器、原生缩放未验证，本地截图明确LOCAL_FIXTURE/LOCAL_TEMPLATE。16MiB通过不能推断更大下载或体验成熟。应用内版本保护不是防任意外部程序写入的OS CAS；SFTP目录安全移动、所有权和特殊权限修改不支持。实际OS身份无权chmod生产场景待验，Host权限拒绝已实测。未改认证保护、其他模块及业务数据。

## 使用与截图

文件页面选择当前Host后：大于8MiB的下载进入浏览器下载管理器，页面只表示已交给浏览器，不表示保存完成；小文件继续既有受限路径。编辑普通保存必须有读取版本，冲突时保留草稿并重新读取比较，只有明确确认才基于新版本覆盖。权限操作只改所选对象的三位八进制，不默认递归，不修改所有者或特殊位。

以下均为本地真实组件/模板、夹具数据截图，不是生产视觉：

- [桌面文件界面](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/files-1366-light.png)
- [390宽深色文件界面](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/files-390-dark.png)
- [桌面登录](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/login-1366-dark.png)
- [390宽登录](../acceptance-results/product-maturity-batch1-closure-2026-10-10/local/login-390-light.png)

本轮没有启用第二批，也未对其他模块作零散修复。

## 慢链路补充定位（待候选）

900秒客户端预算下的32MiB仍因响应截断失败；Nginx记录上游提前关闭，返回HTTP200但实际仅19,963,299字节，不能标为下载成功。Python另发现Windows系统代理实际被HTTP选用；同地址直连对照正在执行，不能只凭代理存在归因。

本地提出最小修正：每次读取发送块续约五分钟空闲写出期限，并以两小时总寿命封顶；保留两个槽位、容量预检、临时文件与取消清理、Range/ETag。活跃慢流不再按固定五分钟墙钟截断，停滞和总时限仍受限。针对性测试覆盖进展续约、硬上限、过期不读源、传输控制失败不消费内容和Seek定位；尚未发布，当前生产仍e2a5e20。

最终修正同时覆盖准备阶段：Agent每次接收具有独立五分钟空闲预算，收到进展后释放旧timer并重新计算；Handler的准备与写出共同受同一个两小时总寿命限制。取消仍立即向下传递，不重做写操作，不降低容量限制。新增回归验证跨单次空闲窗口持续进展、停滞超时、父级取消及timer回收。直连同生产入口的对照也发生截断，代理不能作为唯一根因；历史失败资源均已通过产品清理。
