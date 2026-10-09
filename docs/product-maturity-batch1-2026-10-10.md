# 产品成熟度第一批：登录与文件（2026-10-10）

本批仅实施共享体验规范、MA-001—008与MA-049—063。生产基线为Panel 9c70176/schema27，web01 Agent/broker c1015f6；本批生产已发布80ccc9b；测试与报告提交随后追加，不代表运行程序变更。没有迁移或Agent/broker代码变更。VMLab暂停，web01不部署Panel。

## 共享规范及实际采用

按钮统一focus-visible、按下、禁用、处理中与减少动态效果。loading必须关闭重复提交；disabledReason支持可理解的原因和辅助文本；图标按钮使用可访问名称。请求接受、执行和核验完成分别说明，文件保存只有读回一致才显示核验成功。

Dialog按调用场景设置宽度，限制实际可视高度，正文内部滚动、操作栏固定。Drawer使用visualViewport高度及偏移；页面监听视口变化并释放监听。编辑弹窗保留焦点进入、退出和继续编辑返回。软键盘真实设备仍待验，不能仅凭viewport监听断言通过。

主题采用现有令牌，补destructive颜色及辅助文字；登录只读取同一个主题偏好，不存密码。没有机械替换全部模块。

## 登录 MA-001—008

保留无验证码原生POST、密码验证、限流、会话及CSRF。字段校验与表单级错误分开，失败保留用户名而不回显密码；同步提交锁、等待状态及pageshow恢复防止返回页面后按钮永久禁用。标签、自动填充、回车、密码显示切换保留。

本地真实Chrome读取Go模板，执行字段错误、密码切换、回车、错误模板、用户名保留、返回状态恢复；390/768/1366明暗截图已保存。测试POST为本地故障夹具，不是生产登录成功。密码管理器、真实手机软键盘、原生浏览器200%缩放及生产视觉仍待验。认证Go测试验证正式服务端行为。

## 文件 MA-049—063

|编号|修改前风险/不足|修改后行为及边界|
|---|---|---|
|049/063|异步旧回复、全局host切换可能污染缓存标签|FIFO请求队列、socket代次及tab绑定hostId；重连保留目录，历史返回有留稿保护|
|050|截断或二进制内容可能进入可保存编辑器|仅允许完整UTF-8文本且小于256KiB；截断、二进制、无权限分别反馈|
|051/052|关闭即丢稿、写入失败与成功基线不清|比较最后核验基线；关闭/取消/Esc/外部/标签/路由/主机一致保护；保存中不能无声关闭，失败留稿；保存前远端变更需确认，写入后读回一致才更新基线|
|053/058|固定创建名、覆盖风险|名称字段校验，目录不能覆盖；新建及上传覆盖明确确认|
|054/055|整文件上传、下载缺完整性核验|64KiB上传并按确认字节统计；下载检查序号及finalize，Blob分段与动画帧节流；仍缓冲整个下载文件，未承诺恒定内存|
|056|重命名与移动含混|独立入口，目标目录读取后拒绝已有目标；服务端并发目标竞态尚未原子化，不称为完整无覆盖保证|
|057|批量部分失败通用成功|逐项结果，刷新后保留失败信息|
|059|取消/重试含义不清|取消、重新开始、结果未知分别说明；没有虚构续传，正式任务有查找入口；页面WS任务不冒充持久任务|
|060/061|权限字段缺失/无chmod受控协议|缺元数据显示未知；权限只读，无任意shell伪装；权限修改仍尚未实现|
|062|路径安全不能靠UI|沿用host-access/allowedRoots；受影响路径服务Go回归，正式目标机边界待验|

不把敏感编辑内容写入localStorage。浏览器刷新使用beforeunload平台提示，不承诺恢复连接。超时断开并标记结果未知，禁止自动重复副作用。

## 已执行验证和测量

- Go：`go test ./internal/web ./internal/fileaccess ./internal/directfile ./internal/agenttunnel`通过。
- 前端：typecheck及file-experience/app-store/workbench-state针对性测试通过。
- 本地Chrome：见[执行结果](../acceptance-results/product-maturity-batch1-2026-10-09/local/results.json)，覆盖未保存退出、放弃、保存失败/成功、远端冲突、重复提交、批量部分失败、主机隔离、上传下载内容、重连草稿和真实App历史导航。
- 32MiB下载验证字节长度和内容；JS堆测量局限：不含全部Blob/native内存，夹具与生产不等同，仍有O(文件大小)缓存，不宣称完成大文件内存优化。
- 输入事件到下一动画帧5次样本，具体数值见results.json。这是本地夹具反馈，不是远程列表响应；约100ms为建议目标，不是假定实测结果。
- 200%仅CSS scale测试，原生浏览器缩放未验证。生产浏览器桥已有一次超时，本批没有绕过受限地址。

## 截图与证据来源

所有截图为本地模板/夹具，不含生产秘密。没有占位生产截图。

[手机登录浅色](../acceptance-results/product-maturity-batch1-2026-10-09/local/login-390-light.png) · [桌面登录深色](../acceptance-results/product-maturity-batch1-2026-10-09/local/login-1366-dark.png) · [手机文件编辑](../acceptance-results/product-maturity-batch1-2026-10-09/local/files-390-light.png) · [桌面文件编辑](../acceptance-results/product-maturity-batch1-2026-10-09/local/files-1366-dark.png)。其余768宽、主题和CSS缩放截图在同目录。

## 发布及剩余条件

已发布 `v1.1.0-maturity-batch1-80ccc9b-prod-rc1`（`80ccc9b86b3d3d1cfc1bd71028dc852c766413df`，schema27）。运行二进制、完整静态目录哈希、前端清单、契约和Release一致：[生产身份](../acceptance-results/product-maturity-batch1-2026-10-09/release/production-identity.json)。视觉、真实软键盘、密码管理器、权限修改、原子移动覆盖和恒定内存大文件下载分别保留缺口，不升级为体验成熟。


## 最终发布与真实验收

入口：http://111.230.247.203:8080 。运行版本见上；web01没有部署Panel或更新Agent/broker，VMLab无操作。

相关代码检查点：7f7fe97为登录/文件交互改造，80ccc9b修正文件WS边界。此前浏览器会话64KiB、Direct SFTP 192KiB上限不能容纳256KiB文本的Base64封装；现在文件/传输会话有界384KiB，其他控制/终端仍64KiB，执行器文本上限仍256KiB。真实WS回归验证完整转发及超限拒绝，未放宽角色、host-access或allowedRoots。

完整门禁在独立80ccc9b工作树通过，1591.36秒，包含Go test/race/vet/build、前端typecheck/test/build、Contract/Manifest、资源、V8-only、项目安全及敏感扫描。初次7f7fe97门禁出现Windows shell启动失败；当时可用内存低，限制并发后相同断言通过，但未诊断为唯一根因，没有修改或降低测试断言。最后门禁用GOMAXPROCS=2、GOFLAGS=-p=1。[完整日志](../acceptance-results/product-maturity-batch1-2026-10-09/release/full-gate.log)。未修改依赖锁文件；npm ci原有依赖漏洞提示及大入口chunk警告不等同于本批已整改。

发布包从干净80ccc9b git archive构建，Release Gate通过，压缩包69,496,692字节，SHA256 e31464d2b2c44e57fcff41c137236ef53b776fc7376bfe14731a372167b40de6。原工作区16个静态路径（包含原已缺失plus.js）保持不变：[保护核对](../acceptance-results/product-maturity-batch1-2026-10-09/release/protected-assets.json)。

生产PostgreSQL在线备份及配置位于 `/opt/server-panel/backup/maturity-batch1-20261009T175551Z`，pg_restore --list验证归档可读（未恢复覆盖生产）。保留回滚 `/opt/server-panel/releases/v1.1.0-artifact-preflight-9c70176-prod-rc1`。schema及postgresSchemaHash不变，无数据库迁移。当前Release `/opt/server-panel/releases/v1.1.0-maturity-batch1-80ccc9b-prod-rc1`；实际进程和static配置均指向current候选，root307/login200、服务active，未回滚。[发布记录](../acceptance-results/product-maturity-batch1-2026-10-09/release/deployment.txt)。这些检查不替代业务结果。

### 生产API/WS实际结果（不含视觉结论）

[执行证据](../acceptance-results/product-maturity-batch1-2026-10-09/release/production-api-ws.json)记录正式密码登录、管理员身份、错误密码401且用户名保留/密码不回显、注销后会话拒绝、普通密码重新登录；没有一次性口令冒充长期密码。

web01 Host ID `tBOEKJ9XliK6hkfrdfccwO5d9PIpnahRbE_O1zn9Z9E`，connectionMode=agent，文件会话 `xnDateZSFfo1bYXQGEs2aPRCvMg39KGA`。通过生产正式 `/ws/v8/files` 打开Agent文件会话，不使用SSH文件直连替代。当前允许根为 `/tmp/server-panel-acceptance-prod-20261008`；首轮历史根 `/tmp/server-panel-acceptance` 前置检查失败且无写入，记录于root-mismatch证据，属于验收脚本配置不匹配，不改Agent授权来迁就脚本。

- 上传91,200字节，64KiB分片、finalize SHA256及Agent目标读回一致：`412e221ba0b7ffa27702b12e2e0f2f31ce553d95d00ccded6d606233a6a3a6a5`。
- 编辑保存并读回171,000字节（约167KiB），超过旧WS消息上限；下载序号、结束帧和SHA256一致：`c48fae16a18995fa55436aeda2a27823041218283044294345d991c8564e249e`。
- 重命名后内容保持；`/etc/hostname`越界请求拒绝；本轮独立目录通过产品删除，根目录重查确认不残留。
- 专用账号在整个用例结束后正式停用/登出，临时bootstrap账号已停用，未改业务管理员。

生产没有新建后台传输Task，本批WS文件操作与正式持久Task不混为一谈。UI批量部分失败、跨主机、dirty、保存后离开等由本地真实组件/夹具验证；没有把API通过升级为生产页面通过。当前接口脚本已纠正元数据字段名agentProtocolVersion；本次原始API证据agentProtocol=null是未选取正确字段，不作协议判断，独立生产manifest验证协议v8。

### 流畅度与明确剩余边界

最新本地输入到下一动画帧5次为2.8、3.4、13.6、2.9、3.5ms；目标约100ms与实测分列。32MiB下载完整，JS堆从33,518,033到峰值208,968,249字节，未含全部native/Blob内存；即便已分段和节流，仍不能称为恒定内存或大文件方案成熟。生产协议响应时间逐操作见证据，属于网络/接口等待，非点击可见反馈时间。

生产视觉待验，控制桥依据[原始超时](../acceptance-results/product-maturity-audit-2026-10-09/browser-bridge.txt)，未改用其他生产浏览器绕过策略。本地图片明确LOCAL_FIXTURE/LOCAL_TEMPLATE；真实手机软键盘、密码管理器、原生200%浏览器缩放、当前生产的表格滚动及图表不计为通过。原生登录POST断网仍主要由浏览器错误页与返回恢复承担，没有实现新的内联网络重试UI。

权限修改仍无正式chmod协议；权限元数据缺失时不伪造。移动/保存前冲突检测不构成服务端原子CAS，并发更新竞态仍是边界。取消停止传输不保证回滚已写入字节，重新开始与续传不混淆。本批没有实测生产取消/续传、symlink逃逸和真实软键盘，因此不将对应行批量升级为通过，不宣称所有功能体验成熟或P0/P1为零。
