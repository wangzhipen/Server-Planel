# 产品成熟度第二批收尾（2026-10-11）

第二批本轮约定的两个工程缺口已收尾；生产接口/WS子路径与本地真实组件分别通过。生产视觉仍未验证，不将模块整体评为体验成熟；不启动第三批。VMLab暂停，web01没有部署Panel。

## 交付身份和回滚

- 入口：http://111.230.247.203:8080。
- 实际Panel候选：`v1.1.0-maturity-batch2-closure-ad66ad2-prod-rc1`；源码`ad66ad2a3fb4772ea2e987bbcb7b53b35d98212e`；schema27/Agent协议v8。运行提交与保存本报告的后续文档提交分开，不因报告变更重部署。
- web01 Agent仍为e2a5e20，broker仍为c1015f6，本轮未改变二进制、权限、配置、注册身份或Relay服务。
- 生产二进制、服务路径、静态清单、契约和runtime已核对；新旧postgresSchemaHash相同，无迁移、无旧快照恢复。
- 当前PG在线custom备份已通过pg_restore --list核验归档结构：`/opt/server-panel/backup/maturity-closure-20261011T091029Z`，另保留配置、systemd、nginx和原current记录。本轮未声称执行了隔离恢复演练。
- 回滚保留：`/opt/server-panel/releases/v1.1.0-maturity-batch2-e40b4a6-prod-rc1`。未删除旧Release或VM数据，无需回滚。

## 两个缺口及真实语义

1. **创建启用语义（MA-024）**：原输入不能区分省略和false，规范化又强制默认true。V8契约指定字段存在性，生成Go指针和可选前端字段；Service在规范化后应用显式输入。省略创建默认true，显式false保持false；编辑省略保留已存状态。页面提供管理启用选项，保存后GET读回；失败保留输入，忙碌阻止重复请求，已接受且读回失败时只重新查询。
2. **停用管理恢复（MA-025）**：原列表/详情复用了业务授权，管理员也看不到停用记录。现在管理员专用元数据读取与业务授权分离；启用/停用/全部筛选、必要详情、确认和恢复入口可用，详情不返回凭据引用或秘密。普通成员仍依授权且启用；管理员也不能对停用主机创建业务连接。

启用是面板管理与访问状态，不是远程开关机、Agent服务启停或在线证明。停用拒绝新HTTP/WS业务；既有主机WS在新输入前及5秒周期重新校验，撤销后关闭。并非撤销已接受任务、回滚已执行命令，也不承诺断电。工作台停用窗格inert但保留原挂载，恢复不销毁标签/草稿；隐藏监控不能覆盖当前主机上下文。删除自建Host仅移除管理记录，不操作远程磁盘。

## 生产实际结果

依据`acceptance-results/product-maturity-batch2-closure-2026-10-11/production-host-api-ws.json`：

- 正式管理员认证及runtime/static manifest身份：通过。
- 两条独立Host：默认创建true、显式false创建及GET读回、编辑省略分别保持false/true：通过。
- 管理员列表和详情可管理停用记录；启用→停用→恢复，读回一致：通过。
- 管理员、已授权成员、未授权成员对停用workspace/capabilities/files download/Docker/monitor及终端WS均403；成员不能修改管理状态；两名成员看不到管理员凭据：通过。
- 恢复后只有已授权成员可读；撤销授权后原登录会话的新请求及列表立即遵守当前授权：通过。
- 最小既有web01 Tunnel回归：Host `tBOEKJ9XliK6hkfrdfccwO5d9PIpnahRbE_O1zn9Z9E`，实际session `SkS4H15A577ou8VcGba-3CLsKhDd_IbV`，命令结果hostname=`web01-64.125`；会话期间mode=agent、tunnelStatus=AUTHENTICATED、当前用户/主机activeSessions>=1。关闭后activeSessions=0。无Direct SSH回退，未编辑/停用web01。
- 两条Host、一个凭据、两名成员已按正式接口删除并读回不存在；专用验收账号停用并注销，原会话拒绝继续请求：通过。历史失败任务未改写，没有本轮遗留资源。

主机写操作返回资源并同步读回，没有异步taskId，不虚构任务证据。未重复整套终端/文件/监控生命周期；未受影响历史证据仍保留原版本和范围。生产没有停用真实web01以验证WS撤销，撤销行为由本地真实网络回归支撑。

## 本地交互、工程检查与性能

真实HostsPage/Workbench组件，API/WS拦截的localhost夹具，源码ad66ad2；不是生产截图。验证停用筛选/元数据、业务按钮禁用、确认/忙碌、防重复、失败保留状态及重试、显式false创建、编辑选项和键盘焦点。停用/恢复保持同一个DOM节点，禁止停用窗格交互。390/768/1366明暗主题六张截图见`local/hosts-*.png`，结果见`local/results.json`。第一批文件编辑保护保持挂载，本轮没有取得生产草稿视觉证据。

本地筛选到下一渲染帧5个样本：31.1, 32.7, 29.8, 30.5, 30.9ms；含自动化开销，范围29.8–32.7ms，不能当作生产点击响应或整体流畅度。建议本地即时反馈约100ms，与实测分开。旧23.8–28ms仍只作原本地夹具历史样本。

最终源码完整门禁通过（1,861.44s），含常规/uncached Go、race、vet/build、前端typecheck/124 tests/build、Contract/Manifest、权限/安全、敏感扫描等仓库规定检查。最终候选Release Gate通过。早期1d门禁一次受Windows并行启动影响，隔离检查通过；另一次race发现内存Host测试仓库Get/Update竞争，已补RWMutex并针对性race通过，再完整执行最终ad66门禁。旧失败构建未发布，不把失败证据改成PASS。相关日志见`full-gate.txt`、`web-tests.txt`、`release-build.txt`。

## 限制与矩阵更新

同一内置浏览器getState可列出生产标签，getTab绑定15秒超时/内核重置；本轮一次有限诊断后停止，无替代浏览器/地址/CDP。生产筛选、确认、深链、草稿与视觉尚未验证，见`browser-bridge.txt`。真实设备软键盘、原生缩放、第一批native内存及大文件等待限制继续保留；没有充分证据不宣称P0/P1为零。

仅更新MA-023/024/025/026/031/036/039/048当前结论，历史原文另存`product-maturity-batch2-closure-history-2026-10-11.csv`，不再混写“本轮没有新写操作”。Tunnel无活动业务通道的UNKNOWN语义不变，不新增逐Agent常驻注册表或通用端口映射。原工作区16项未提交静态资源哈希/原缺失状态均保持，见`protected-assets.json`；候选从独立干净提交归档构建。

本轮完成标准已满足：两个缺口实现、生产三角色边界和恢复闭环、清理/会话撤销、最小Tunnel回归通过；第二批收尾，视觉待验留在矩阵，不自动进入软件市场、Docker、Compose或App Center改造。
