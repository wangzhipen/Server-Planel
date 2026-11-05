# 面板逐模块缺陷审查 · 2026-11-06

审查源码：771691536d2345a5ec64893a27d0ab27961ae36d；生产：v1.1.0-9c16b9af-r304。本轮未修改业务代码或UI，未部署新版本。

## 结论与范围

确认/复现10项问题（P1 5、P2 5），另有3项风险、生产无KVM/无异地目标等环境限制。优先处理最后管理员并发、Redis目标错配、数据库恢复验证和全局页面跳转。不是10项都已在生产破坏性复现；证据类型逐项列明。

- 审查覆盖36个导航模块入口、37项模块/客户端记录、关键前后端链路与选定异常时序，不声称逐行读完所有源码或验证全部接口。
- 生产仅管理员只读页面/接口；无业务库CRUD、服务重启、K8s变更、安装/卸载、恢复演练或真实通知发送。
- Go overlay只在build使用原文件替代映射，不改仓库产品或测试文件；前端函数提取复现不冒充真实Redis/数据库页面操作。
- 旧审查报告已修项目不再按未修重复计数；本轮没有修改、提交或部署修复。
- 页面200、内容渲染和AVAILABLE不能代替业务完整性验收，短观察未加载内容保留待验状态。

## 问题清单

| 编号 | 优先级 | 模块 | 问题 | 证据等级 |
|---|---|---|---|---|
| MR01 | P1 | 账号与权限 | 最后管理员保护存在并发窗口 | 源码确认；未操作生产账号，未执行真实PostgreSQL并发 |
| MR02 | P2 | 登录与MFA | 同一MFA挑战可被并发消费并签发多个会话 | 隔离Go overlay复现；auth-probe.log；真实Service + 内存会话存储 + 同步账户适配器 |
| MR03 | P1 | 数据库 / Redis | 切换Redis逻辑库后旧键详情和编辑草稿仍可保存 | 源码确认；redis-probe.json中提取原函数的隔离接口演示，无生产写入 |
| MR04 | P1 | 数据库 / Redis | 快速切换键时旧读取会覆盖当前键内容 | redis-probe.json；原open/edit函数经TypeScript转译后在隔离伪API中复现 |
| MR05 | P1 | 备份与恢复 / 数据库 | MySQL恢复验证只检查服务版本，没有验证目标库 | backup-probe.log；原命令构造函数的隔离复现；没有执行生产恢复 |
| MR06 | P2 | 数据库 / MySQL数据浏览 | 旧表变更完成后能把旧行数据显示到新表下 | database-probe.json；原mutate/load/chooseTable函数与两次渲染闭包的隔离复现 |
| MR07 | P2 | 网站与证书 | 证书列表旧主机响应可覆盖新主机；失败被伪装成空列表 | site-cert-probe.json；提取原useSiteCerts与隔离hook/API适配器复现 |
| MR08 | P1 | 全局导航 / K8s / 任务 / 审计 / 告警 / 安全 | 全局页面初始化主机上下文时被跳转到主机概览 | 生产Chrome真实复现；route-context-browser.json；只清理本次独立浏览器的已选主机键 |
| MR09 | P2 | 通知中心 | 通知隐藏列表在同一浏览器中跨面板账号共享 | 源码确认；未登录其他生产账号验证 |
| MR10 | P2 | 安全诊断 / 质量门禁 | Windows测速测试把零毫秒当失败，导致全量回归不稳定 | go-all-final.log、security-timing-repeat.log；20次独立测速测试有5次失败 |

### MR01 最后管理员保护存在并发窗口

- 模块/级别：账号与权限 / P1。
- 触发：恰有两个有效管理员，两个已认证请求同时分别降权、禁用或删除两个账号。单个接口也没有批量操作中的自我变更限制。
- 原因：COUNT有效管理员与UPDATE分离，未共同持有事务锁或数据库级不变量。删除路径虽有事务，但COUNT在事务开始前。两个请求可同时读到2，然后都更新成功。
- 影响：系统可能留下零个有效管理员，后续管理需要服务器侧恢复。不是未登录用户可直接利用的越权漏洞。
- 证据：源码确认；未操作生产账号，未执行真实PostgreSQL并发
- 代码：internal/auth/postgres_store.go:182；internal/auth/postgres_store.go:256；internal/auth/users_sqlite.go:56；internal/api/workflow_handler.go:431。
- 修复方向：统一账号管理写事务，先取得跨账号共享数据库锁，再在同一事务中复核有效管理员并变更；覆盖单条和批量、降权/禁用/删除，SQLite与PostgreSQL都需验证。
- 验收标准：隔离库对两个管理员并发操作，恰有一笔被ErrLastAdmin拒绝，持久化后至少保留一个有效管理员；再验证正常多管理员管理。

### MR02 同一MFA挑战可被并发消费并签发多个会话

- 模块/级别：登录与MFA / P2。
- 触发：同一个pendingToken与正确一次性验证码，在第一个请求删除挑战之前并发到达。
- 原因：锁只保护读取map，校验和签发在锁外，成功后的dropPending没有条件消费返回值；两个读取者都认为挑战仍有效。
- 影响：同一次登录挑战生成两份不同会话，违背单次挑战语义；这不等于绕过密码或MFA。本轮没有证明无凭据登录。
- 证据：隔离Go overlay复现；auth-probe.log；真实Service + 内存会话存储 + 同步账户适配器
- 代码：internal/auth/account.go:225。
- 修复方向：引入原子挑战认领/消费与失败计数更新，确保成功仅签发一个会话；避免失败分支把已消费挑战写回。
- 验收标准：同一挑战并发正确、正确与错误混合、超时与账号禁用等矩阵；只能一次成功，失败上限不能被并发绕过。

### MR03 切换Redis逻辑库后旧键详情和编辑草稿仍可保存

- 模块/级别：数据库 / Redis / P1。
- 触发：在db0打开或编辑某键，然后切到db1；db1也有同名键，此时保存、删除或设置过期。
- 原因：逻辑库下拉只setConn；conn变化效果只重新读取摘要与扫描，未清空selected/value/draft。edit通过当前conn发送请求，旧草稿失去原库身份。
- 影响：旧数据可能写入新逻辑库的同名键，或对错误逻辑库执行删除/过期。原函数隔离演示中目标为db1/key B，内容来自旧值A。
- 证据：源码确认；redis-probe.json中提取原函数的隔离接口演示，无生产写入
- 代码：frontend/src/pages/redis-manager.tsx:71；frontend/src/pages/redis-manager.tsx:114；frontend/src/pages/redis-manager.tsx:238。
- 修复方向：把host/连接/逻辑库作为完整身份；切换时清空详情、草稿和选择，取消旧请求；写入携带开始编辑时的身份并在提交前复核。
- 验收标准：隔离Redis两个库同名键，保留不同初值，编辑后切库不能保存旧草稿；确认所有写入和迟到响应均绑定原身份。

### MR04 快速切换键时旧读取会覆盖当前键内容

- 模块/级别：数据库 / Redis / P1。
- 触发：先打开慢键A，再打开快键B；B先返回，A后返回。
- 原因：open无AbortController、请求代次或目标键校验，每个返回都setValue。键列表按钮在读取期间仍可点。
- 影响：界面selected为B、显示内容却为A；随后保存使用B作为目标，可能把A内容覆盖到B。隔离结果准确复现该组合，无生产数据修改。
- 证据：redis-probe.json；原open/edit函数经TypeScript转译后在隔离伪API中复现
- 代码：frontend/src/pages/redis-manager.tsx:103。
- 修复方向：读取与编辑均绑定完整身份和键，旧响应不得回写；提交时验证显示值所属键。
- 验收标准：延迟A、先返回B后返回A，界面与提交都只允许B数据；同时覆盖断开重连和切换主机。

### MR05 MySQL恢复验证只检查服务版本，没有验证目标库

- 模块/级别：备份与恢复 / 数据库 / P1。
- 触发：进入恢复后的VerifyRestore阶段，目标库不存在、目标选错，或恢复内容不完整。
- 原因：VerifyRestore把目标库放入status请求，但MySQL Agent与Direct命令均只SELECT VERSION()，没有选择或验证该库。存在库与缺失库生成完全相同命令；PostgreSQL Direct的--dbname已有目标约束，不能一并判为同样问题。
- 影响：恢复验证可能把服务在线当作指定目标恢复已验证；它不是恢复导入命令本身必然失败。
- 证据：backup-probe.log；原命令构造函数的隔离复现；没有执行生产恢复
- 代码：internal/backupcenter/remote_database_executor.go:275；internal/backupcenter/remote_database_executor.go:438；internal/database/executor.go:192；internal/backupcenter/database_restore.go:151。
- 修复方向：引入明确目标库验证，检查存在性/可读性及与备份清单一致的对象；不要通过修改通用status改变数据库模块在线状态语义。
- 验收标准：缺失目标必须失败；空库、部分对象、正常恢复及失败补偿分别验证，不在业务库进行破坏测试。

### MR06 旧表变更完成后能把旧行数据显示到新表下

- 模块/级别：数据库 / MySQL数据浏览 / P2。
- 触发：表A的写入已确认并在途，此时点击表B；B读回后A操作完成。
- 原因：变更后只检查alive，不检查表身份或代次，并调用旧闭包load；旧load会获得新的generation，反而使新表请求失效。表列表按钮没有busy禁用。
- 影响：当前选中表B却显示来自表A的行；后续编辑/查看的上下文会混乱。隔离复现只用伪API，不代表生产误写已发生。
- 证据：database-probe.json；原mutate/load/chooseTable函数与两次渲染闭包的隔离复现
- 代码：frontend/src/pages/database-data-browser.tsx:156；frontend/src/pages/database-data-browser.tsx:185。
- 修复方向：写入回调、刷新和详情使用同一身份/代次；切表后旧操作结果只更新原任务状态，不能刷新当前表。
- 验收标准：A延迟写、切B、B先返回、A后完成；表名、列、行、详情与提交目标始终一致。

### MR07 证书列表旧主机响应可覆盖新主机；失败被伪装成空列表

- 模块/级别：网站与证书 / P2。
- 触发：A主机证书请求慢，切B后B先返回、A后返回；或查询发生权限/网络错误。
- 原因：load不取消或校验hostId，所有返回均setCerts；catch统一setCerts([])且不暴露错误。
- 影响：B的网站可能展示A的证书徽标，或把取证失败当成没有证书；隔离结果currentHost=B、displayedCertHost=A。
- 证据：site-cert-probe.json；提取原useSiteCerts与隔离hook/API适配器复现
- 代码：frontend/src/pages/website-ssl.tsx:54。
- 修复方向：使用共享带身份隔离的查询层；保留已有同身份数据并显示失败，主机切换清理旧数据与轮询。
- 验收标准：旧响应/连续失败/签发中切换主机/卸载等时序，不再错配证书，不因查询失败隐去错误。

### MR08 全局页面初始化主机上下文时被跳转到主机概览

- 模块/级别：全局导航 / K8s / 任务 / 审计 / 告警 / 安全 / P1。
- 触发：新浏览器没有选定主机，或原主机选择失效，直接进入全局页；主机列表返回后自动选择首台。
- 原因：自动上下文恢复使用默认syncUrl=true；仅少量全局页面加入保留集合，其他全局路由被改为/hosts/:id/overview。
- 影响：生产中/k8s、/tasks、/audit、/alerts、/security均实际跳回主机概览；AI/apps/settings控制组保持原路由。首次广泛走查部分页面曾正常，说明是上下文条件触发，不是每次都跳。
- 证据：生产Chrome真实复现；route-context-browser.json；只清理本次独立浏览器的已选主机键
- 代码：frontend/src/stores/app-store.tsx:7；frontend/src/stores/app-store.tsx:99；frontend/src/app/app.tsx:741。
- 修复方向：区分自动恢复上下文与用户主动进入主机工作区；自动恢复不改当前路由，并系统覆盖所有全局页面和查询参数。
- 验收标准：新会话、无主机、主机删除/禁用/授权撤回、恢复标签页与主动切主机；页面和筛选/深链保持正确，不靠逐个补白名单。

### MR09 通知隐藏列表在同一浏览器中跨面板账号共享

- 模块/级别：通知中心 / P2。
- 触发：同浏览器A账号隐藏某个通知，退出后B账号登录并能看到相同业务事件。
- 原因：dismissed使用固定localStorage键，未纳入账号命名空间；服务端readState虽按用户处理，客户端隐藏列表仍全局共享。
- 影响：B可能看不到本应出现的告警通知；不等于读取到A的凭据或私有事件。
- 证据：源码确认；未登录其他生产账号验证
- 代码：frontend/src/pages/notifications-page.tsx:44；frontend/src/pages/notifications-page.tsx:212。
- 修复方向：隐藏列表按面板来源与用户身份隔离，切账号清理活动状态；服务端已读与本地隐藏语义保持一致。
- 验收标准：两个隔离测试身份共享浏览器和同一事件，隐藏/恢复互不影响；刷新、退出登录均正确。

### MR10 Windows测速测试把零毫秒当失败，导致全量回归不稳定

- 模块/级别：安全诊断 / 质量门禁 / P2。
- 触发：本机loopback响应很快，在当前Windows计时精度下首字节或总耗时记录为0。
- 原因：测试要求Median.TTFB严格大于0；失败样本HTTP200、3652字节，部分TTFB/Total为0。计时量化是推断，未把该现象归为真实网站不可用。
- 影响：本轮后端全量未全绿；不能借其他包通过或单次重跑就宣称全量通过。
- 证据：go-all-final.log、security-timing-repeat.log；20次独立测速测试有5次失败
- 代码：internal/security/site_test.go:96；internal/security/speed.go:82。
- 修复方向：隔离测试使用受控延迟或可注入计时，校验事件/顺序与非负耗时；不通过伪造正数掩盖产品指标。
- 验收标准：Windows重复稳定测试、Linux对照和全量门禁；保留真实0ms与数据缺失的语义区别。

## 需要进一步验证的风险

### RK01 持久映射使用创建者ID加写死admin角色，未复查账号状态

P1待核实 / 内网穿透。拨号与持续代理以保存的创建者ID、admin角色进入HostAccessResolver，后者只校验主机启用且对admin直接放行；没有账号当前禁用/删除/降权查询。创建者撤销后映射是否应自动停用需要明确系统规则归属语义，并隔离验证；本轮没有删生产账号或映射，暂不把策略风险写成已复现越权。

代码：internal/portmap/portmap.go:466；internal/hosts/access.go:74。

### RK02 通知只有8个发送槽，无排队与持久重试

P2容量风险 / 告警与通知。槽满直接走失败回调，未排队、未持久重试。多渠道或网络慢时可丢本次通知；有Done回调的调用方能记录失败，所以不能称所有通知都静默丢失。未对生产发送测试消息或制造告警风暴。

代码：internal/notification/channels.go:118；internal/notification/channels.go:378。

### RK03 首帧判定把alpha通道非零也作为画面证据

P2待实屏验证 / 远程桌面。不透明纯黑像素[0,0,0,255]也满足当前判定，canvas准备好不必然代表已收到真实远端内容，可能提前显示首帧成功并清除超时。仅源码推断，未在当前Windows物理主机注入黑屏，不据此断言远程桌面不能用。

代码：frontend/src/pages/remote-desktop-page.tsx:213。

## 逐模块覆盖记录（按导航顺序）

入口源、后端核心源与已查逻辑明确列出；“未新增确认缺陷”不等于模块无缺陷。

### 01 仪表盘

前端：frontend/src/pages/dashboard-page.tsx；后端/关联：internal/service/dashboard/service.go。

排查：汇总读取、主机计划、关注事项与共享查询。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实多主机离线/部分读取失败的完整汇总一致性。

### 02 主机管理与连接

前端：frontend/src/pages/hosts-page.tsx；后端/关联：internal/hostconnection/manager.go。

排查：主机选择、Agent/Direct单一传输、凭据引用与范围。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：禁用/删除/授权撤回下所有在途能力回收矩阵。

### 03 全局搜索

前端：frontend/src/pages/global-search-page.tsx；后端/关联：internal/api/generated/routes.go。

排查：多来源Promise.allSettled、在线主机过滤、结果深链。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：大规模分页来源与失效主机的搜索完整性。

### 04 通知中心与渠道

前端：frontend/src/pages/notifications-page.tsx；后端/关联：internal/notification/channels.go。

排查：事件聚合、已读与本地隐藏、通知发送容量。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：账号切换隔离、真实渠道故障与重试；MR09/RK02。

### 05 告警中心

前端：frontend/src/pages/alert-center-page.tsx；后端/关联：internal/alerts/service.go。

排查：规则/事件查询、静默维护、统一告警来源。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：五类来源关联、维护结束补发、真实渠道；MR08。

### 06 监控

前端：frontend/src/pages/monitoring-live.tsx；后端/关联：internal/monitoring/collector.go。

排查：指标缺失与0区分、滑动窗口、采样与流量差分。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实多Agent长时间采样/断连/大量历史。

### 07 终端

前端：frontend/src/pages/terminal-page.tsx；后端/关联：internal/terminal/handler.go。

排查：会话认证、同源、心跳、主机范围与连接生命周期。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：本轮未向生产终端发送命令；Windows数字回显沿用历史记录，不算重验。

### 08 文件管理

前端：frontend/src/pages/file-manager-page.tsx；后端/关联：internal/directfile/handler.go。

排查：文件通道、编辑修订、权限与上传队列入口。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实大文件/断点/覆盖冲突/Windows软链接矩阵，未写业务文件。

### 09 跨主机传输

前端：frontend/src/pages/control-pages.tsx；后端/关联：internal/transfer/coordinator.go。

排查：源/目标授权、取消、通道等待与终态上报。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：中断续传、重启及实际大文件校验，未创建生产传输。

### 10 系统服务

前端：frontend/src/pages/services-page.tsx；后端/关联：internal/service/agent/service.go。

排查：服务列表、动作确认、操作后报告。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实启停失败/权限撤回/主机切换时序，未启停业务服务。

### 11 进程管理

前端：frontend/src/pages/operations-pages.tsx；后端/关联：internal/operations/service.go。

排查：进程读取、终止成功需明确终态。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实受保护进程与PID复用、取消，未杀进程。

### 12 端口管理

前端：frontend/src/pages/operations-pages.tsx；后端/关联：internal/operations/structured.go。

排查：端口入口、状态解析与网络操作边界。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：主机页2.5秒短观察未确认稳定业务数据，不计功能通过。

### 13 软件清单与市场

前端：frontend/src/pages/software-management-page.tsx；后端/关联：internal/marketrun/runner.go。

排查：安装前检查、任务接收/追踪、取消协调与多源。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：完整多容器安装、断网/重启恢复；未安装卸载生产软件。

### 14 定时任务

前端：frontend/src/pages/cron-page.tsx；后端/关联：internal/cronlog/watch.go。

排查：计划生成、托管接管、日志、失败恢复信号。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实系统/用户/Windows任务与告警联动，未改生产crontab。

### 15 网络工具

前端：frontend/src/pages/network-tools.tsx；后端/关联：internal/operations/service.go。

排查：目标/端口约束、网络读写区分、结果展示。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实路由/防火墙修改回滚及Windows矩阵，未改网络。

### 16 内网穿透

前端：frontend/src/pages/penetration-page.tsx；后端/关联：internal/portmap/portmap.go。

排查：监听分配、目标内网范围、TCP/UDP取消与授权。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：创建者撤回语义、连接清理与UDP高并发；RK01。

### 17 Docker

前端：frontend/src/pages/docker-page.tsx；后端/关联：internal/service/docker/service.go。

排查：主机可用性、结构化动作、任务追踪与后置状态验证。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：容器重建/镜像更新/失败恢复，未启动停止业务容器。

### 18 Compose

前端：frontend/src/pages/compose-page.tsx；后端/关联：internal/service/docker/service.go。

排查：编辑草稿离开保护、代次、已接收任务观察。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：多服务部分失败/卷数据备份与恢复，未部署项目。

### 19 网站与证书

前端：frontend/src/pages/website-ssl.tsx；后端/关联：internal/sitessl/service.go。

排查：站点配置、证书轮询/签发入口、访问控制脚本。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR07；未对真实域名签发续期/重载Nginx，网站主机页加载仍待较长窗口复核。

### 20 数据库与Redis

前端：frontend/src/pages/database-data-browser.tsx；后端/关联：internal/database/rows.go。

排查：表分页、精确主键/原始快照、写入后刷新与Redis逻辑库。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR03/MR04/MR06；未执行生产CRUD、原生千表及真实Redis复现。

### 21 备份中心与异地灾备

前端：frontend/src/pages/backup-center-page.tsx；后端/关联：internal/backupcenter/remote_database_executor.go。

排查：备份/恢复阶段、源权限、异地认领与验证预算。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR05；生产0目标0副本，异地恢复无法实际验证。

### 22 部署中心

前端：frontend/src/pages/deployments-page.tsx；后端/关联：internal/service/deployment/service.go。

排查：计划/创建/启动/回滚、取消与任务中心适配。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实独立负载部署中断与回滚，未发起部署。

### 23 应用中心

前端：frontend/src/pages/application-center-page.tsx；后端/关联：internal/service/appcenter/config_recovery.go。

排查：配置日志、原子替换、秘密引用及补偿。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：实际应用启动/备份/还原及重启故障链，未更改应用。

### 24 Kubernetes

前端：frontend/src/pages/k8s/k8s-data.ts；后端/关联：internal/k8s/tasks.go。

排查：共享watch连接、隐藏释放、持久任务与锁。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容未确认，保留待验。

待验/关联：MR08；生产3集群/30资源类型，仅列表读取，未apply/迁移/恢复。

### 25 虚拟机实验室

前端：frontend/src/pages/vmlab-page.tsx；后端/关联：internal/vmlab/service.go。

排查：容量准入、执行器/镜像、保留和电源操作任务入口。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：生产无/dev/kvm，容量503且页面明确提示，属于环境限制；VM全链需独立KVM目标。

### 26 插件

前端：frontend/src/pages/plugins-page.tsx；后端/关联：internal/service/plugin/lifecycle.go。

排查：生命周期认领、补偿、MCP一致性与依赖。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：进程崩溃/续租失败实际恢复矩阵，未安装或卸载插件。

### 27 AI对话与自动化

前端：frontend/src/pages/ai-assistant-page.tsx；后端/关联：internal/ai/stream.go。

排查：r304上下文档位、预算、断流、模型能力、任务恢复与工具边界。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：本轮未付费调用模型；真实大并发/上游稳定性、更多供应商与自动化变更未覆盖。

### 28 远程桌面

前端：frontend/src/pages/remote-desktop-page.tsx；后端/关联：internal/desktopdirect/service.go。

排查：VNC/RDP、只读模式、首帧超时、重连与会话关闭。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：RK03；仅打开页面，未操控用户物理主机，不能算实屏重验。

### 29 智能诊断

前端：frontend/src/pages/diagnostic-page.tsx；后端/关联：internal/service/ai/diagnostic.go。

排查：主机授权、只读诊断参数、报告解析与历史。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：本轮未触发诊断模型或写入操作；诊断质量矩阵未验。

### 30 MCP内置与外部接入

前端：frontend/src/pages/mcp-page.tsx；后端/关联：internal/service/mcp/service.go。

排查：注册绑定、Gateway、资源范围、权限/审批与审计入口。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：本轮65工具AVAILABLE仅注册状态，不是逐个调用；写工具/外部服务器/撤销真实矩阵未执行。

### 31 任务中心

前端：frontend/src/pages/control-pages.tsx；后端/关联：internal/taskcenter/service.go。

排查：列表过滤、执行取消、持久重试认领、源适配。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR08；跨模块重启后终态一致性与未授权重试完整矩阵。

### 32 安全中心

前端：frontend/src/pages/security-center-page.tsx；后端/关联：internal/security/service.go。

排查：事件、主机扫描、硬化入口、服务端测速门禁。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR08/MR10；未扫描全部业务目录、未硬化或改防火墙。

### 33 拨测与可用性

前端：frontend/src/pages/probe-page.tsx；后端/关联：internal/probe/service.go。

排查：检查状态、维护/静默、事件投递回调与历史。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实外部多节点、证书到期及通知排队故障；未创建公网探测。

### 34 操作审计

前端：frontend/src/pages/audit-page.tsx；后端/关联：internal/audit/query.go。

排查：筛选/分页、噪声过滤、动作分类与详情。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR08；所有模块写审计/跨用户权限完整矩阵未重验。

### 35 账号、MFA与授权

前端：frontend/src/pages/user-management-page.tsx；后端/关联：internal/auth/account.go。

排查：登录挑战、会话、单条/批量管理、最后管理员保护。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：MR01/MR02；未操作生产账号，PostgreSQL并发和完整RBAC动态矩阵仍待验证。

### 36 设置、凭据与面板状态

前端：frontend/src/pages/system-settings.tsx；后端/关联：internal/settings/service.go。

排查：允许字段、原子SetMany、Provider能力、运行版本与保留设置。Chrome入口HTTP 200，1440/390无顶层横向溢出；初次短窗口内容已出现。

待验/关联：真实密钥轮换/面板还原/升级回滚；当前HTTP为用户既定模式，本轮不更改。

### 37 Windows桌面客户端与共享UI

前端：frontend/src/desktop/local-edits.tsx；后端/关联：frontend/src/desktop/panel-connection.ts。

排查：面板兼容性、共享对话框视口、编辑修订和面板连接边界。原生运行未执行。

待验/关联：本轮未启动原生桌面程序，不将Chrome响应式页面当作原生窗口/本地编辑/更新器验收。

## 实际测试与环境边界

- 前端Vitest：88文件/369测试通过（frontend-tests.log）。
- 后端首次全量失败：operations命中Windows的WSL bash；使用Git bash后该包单独通过。第二次全量仍FAIL：security/TestSpeedTestFromPanelAndAdvice，20次复测5次失败；不能标为全量通过。其他输出含缓存和无测试包，不代表所有平台测试执行。
- 原基础浏览器脚本因未开启独立直连先报502，直连后成功登录；其runtime比较使用默认旧清单、监控使用默认旧hostId导致2项失败，不能当作生产身份不一致/监控故障。后续自建脚本读回r304，36模块顺序进入，补充15个web03主机页与K8s/VM复验。两份原始失败保留，不覆盖或伪标通过。
- 专门上下文复验5个全局页均实际跳转；AI/apps/settings三个控制页保持路由，见route-context-browser.json。
- K8s只读GET：3集群、30类资源；内置MCP注册65项AVAILABLE。未遍历集群全部资源实例，也未逐项调用MCP。
- 异地目标0、副本0，不能完成实际异地灾备。VM容量503，现场/dev/kvm不存在，UI清晰提示未启用，不能称容量代码故障。
- 生产验收后进程active，cgroup内存83935232字节约80MiB、load 0.45/0.61/0.44；仅点测，不是全系统容量结论。

## 本地证据

所有日志/脚本均在build/module-review-20261106。包括review.json、modules-browser.json、host-modules-browser.json、route-context-browser.json、readonly-inventory.json、auth-probe.log、redis-probe.json、database-probe.json、site-cert-probe.json、backup-probe.log、go-all.log、go-all-final.log、operations-gitbash.log、security-timing-repeat.log、frontend-tests.log、production-health.log。未保存密码、Cookie、令牌、密钥、生产数据表内容。
