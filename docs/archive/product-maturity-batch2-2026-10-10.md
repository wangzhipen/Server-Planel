# 产品成熟度第二批交付（2026-10-10）

本批完成导航/主机上下文/工作台/终端/监控/Tunnel的集中改造和一次生产发布。生产API/WS的指定用例通过，本地真实组件交互通过；不据此宣布整个模块体验成熟。VMLab暂停，web01仅为远程目标，未部署Panel。软件、Compose、App、AI协议及数据库业务不在本批改造范围。

## 版本与回滚

- 入口：http://111.230.247.203:8080。
- Panel运行：`v1.1.0-maturity-batch2-e40b4a6-prod-rc1`，源码`e40b4a6c71fb2b3bda54a7092f80b1de667ebb34`，schema27，Agent协议v8。报告/验收脚本的后续提交不代表运行程序改变。
- web01 Agent仍为e2a5e20，实际二进制SHA-256 `87da78aa50f9af0691fa2bd9c15903deb767061c6c3cdd1cd7d06cd57a71cee3`；broker仍c1015f6。本批不更新Agent/broker/Relay；旧Agent和共享服务不变。
- 当前Release：`/opt/server-panel/releases/v1.1.0-maturity-batch2-e40b4a6-prod-rc1`。
- 直接回滚：`/opt/server-panel/releases/v1.1.0-files-stream-700dd3c-prod-rc1`。
- 新鲜PG/配置备份：`/opt/server-panel/backup/maturity-closure-20261010T075743Z`，custom归档已由pg_restore --list读取校验；本批不恢复历史数据库，不涉及schema迁移。
- 候选二进制、前端/契约/feature清单、生产runtime及实际服务路径匹配。发布记录见[deployment.txt](../acceptance-results/product-maturity-batch2-2026-10-10/deployment.txt)，身份见[release-manifest.json](../acceptance-results/product-maturity-batch2-2026-10-10/release-manifest.json)。

## 实现的用户链

主机树搜索名称后保留其模块，模块搜索仍可收窄。连接测试标明只检查已保存配置，不等于保存；重复提交受控。管理启用采用中性状态，不当作在线或能力就绪。非管理员编辑/删除有禁用原因，HostKey拒绝规则保留。

多主机标签/分屏分别绑定Host。活动窗格突出，非活动/隐藏页inert、不接受焦点或终端输入；隐藏读请求暂停，终端保留后台输出。标签支持键盘排序；关闭释放WS、xterm、观察器和计时器。拖动尺寸根据实际内容区域计算，终端resize100ms节流，恢复显示时最终fit。390/768窄窗口默认收起AI和底部任务区，仍可展开。第一批文件未保存保护保持。

终端WS open仅表示传输建立，正式opened确认后才允许输入；Direct SSH同样确认。显示真实目标、会话/通道及连接、等待、输入就绪、中断、退出和失败状态。连接30s有界，重连新会话不重放命令；清屏不关闭。错误引导检查网络/会话/主机能力，不自动接受HostKey。

监控显示来源、采样时间和年龄，超过60s标过期；缺失不填0，网络累计字节不伪装速率。目标或时间范围切换立即清除旧结果，过期请求不能覆盖新目标。图表增加时间、单位、键盘焦点及点位提示。加载、无数据、权限失败和显式刷新分开。

Tunnel页使用正式授权workspace的typed连接快照。管理启用、心跳、认证通道、当前账号该Host业务会话分别展示；不使用Relay全局累计计数。配置不是认证证据，0业务会话正常。当前Relay没有独立的逐Agent常驻连接注册表，因此没有可观察业务通道时显示UNKNOWN，避免假称已认证/离线；活动业务通道才能显示AUTHENTICATED。未新增端口映射或重新注册Agent。

## 实际验证

|证据环境|结果与范围|
|---|---|
|生产正式API/WS|账号密码认证；runtime/前端身份；web01 Tunnel；hostname输入输出；PTY 29行101列读回；关闭后新session重连且目标正确；独立目录上传、基线编辑、读回、认证下载SHA一致；当前及15m历史80个样本；独立凭据/主机创建、编辑读回、停用后的403与列表隐藏、正式删除。|
|本地真实组件，明确拦截API/WS夹具|主机/模块搜索；等待opened；清屏不关连接；隐藏inert与Host隔离；重连不重放；分屏键盘比例与关闭释放；切目标清旧数据；Tunnel零会话与UNKNOWN；网络累计值不伪装速率；403可见和显式刷新恢复。390/768/1366、明暗截图，无水平溢出。|
|自动化检查|受影响Go/前端检查通过；隔离完整门禁900.90s（含race591.33s）、124个前端测试、契约/资源/安全检查通过；独立不可变源码构建release gate通过。|
|生产视觉|未验证。当前工具getState一次15.343s超时并重置；不循环调用，不改浏览器/地址绕过。|

生产Host：`tBOEKJ9XliK6hkfrdfccwO5d9PIpnahRbE_O1zn9Z9E`，hostname `web01-64.125`。终端session `rv8GTHfMkzklLrrq7uYQmuhZSN-ElWdA` → `U4EOjDUJS9YWpat9z5dk9Zcgv6mQUZGW`；活动时AUTHENTICATED/当前账号会话1，清理后0。文件26字节最终SHA `8efb6be4ce647cf7bb29496b46af66836040ff2410d3ab909e91e8de66dbeb33`。真实结果与清理见[production-api-ws.json](../acceptance-results/product-maturity-batch2-2026-10-10/production-api-ws.json)。终端/文件是同步WS结果，本批没有为其伪造Task生命周期或以任务创建代替成功。

初轮脚本误把react公开manifest的frontendHash写成assetHash；第二个断言假设可以创建停用主机；第三个把停用主机detail的403当作读取失败。均保留原记录，依据源码纠正后只补验主机用例，未重跑已通过链路。原始记录：[script-failure-manifest.json](../acceptance-results/product-maturity-batch2-2026-10-10/script-failure-manifest.json)、[production-chain-api-ws.json](../acceptance-results/product-maturity-batch2-2026-10-10/production-chain-api-ws.json)、[script-failure-disabled-host.json](../acceptance-results/product-maturity-batch2-2026-10-10/script-failure-disabled-host.json)、[production-host-api.json](../acceptance-results/product-maturity-batch2-2026-10-10/production-host-api.json)。不将断言修正当作产品修复。

## 性能与截图

本地Chrome headless、1366×768、真实组件夹具，5次搜索fill到下一帧：25.1/27.5/28.0/23.8/26.4ms，含自动化开销，不是生产点击反馈或总体性能。建议本地反馈约100ms内；此为目标。生产终端opened两次360/359ms，文件opened282ms，为实际协议耗时，不是界面可交互时间。JS/native下载内存、真实设备、原生缩放未测。

截图均为LOCAL_FIXTURE，禁止作为生产画面证据：[390浅色](../acceptance-results/product-maturity-batch2-2026-10-10/local/workspace-390-light.png)、[768深色](../acceptance-results/product-maturity-batch2-2026-10-10/local/workspace-768-dark.png)、[1366浅色](../acceptance-results/product-maturity-batch2-2026-10-10/local/workspace-1366-light.png)。其余主题和[本地结果](../acceptance-results/product-maturity-batch2-2026-10-10/local/results.json)同目录。

## 未通过/未验证及边界

- 主机创建现有Service固定启用，忽略显式enabled:false；当前页面始终创建启用主机。停用后正式列表/detail均不可见/403，缺正常页面恢复入口。记录为主机管理具体缺口（P2流程完善），本批没有悄悄放宽授权或改数据；不能宣称全部主机管理成熟。
- 生产图表、拖动、主题/窄屏、焦点与AI上下文视觉未验证；本地夹具不能替代。真实软键盘/缩放、复制在HTTP权限环境中的体验仍待验。
- Direct SSH真实连接/HostKey失败，本轮未轮换既有身份重新测；原安全实现与回归保留。Agent自动恢复沿用既有证据，本批没有用手动重启替代故障注入。其他未受影响历史证据仅证明对应版本/路径，不无条件升级整模块。
- 第一批大文件下载native内存与等待、文件外部写入完整CAS等原有边界保持；文件本批仅小文件回归。无P0/P1归零声明。

## 资源与提交

本轮临时目录/文件、临时Host与凭据均删除并查询核实；当前账号活动会话0；验收账号停用、会话撤销。正式管理恢复过程中临时bootstrap账号均停用。不删除业务、旧Release、VM数据或旧Agent。原工作树16项静态修改/既有缺失均保持，见[protected-assets.json](../acceptance-results/product-maturity-batch2-2026-10-10/protected-assets.json)。

运行代码提交e40b4a6已推送feature/v1.1-development；本报告、矩阵、脚本及证据另成提交。矩阵仅更新35个相关子项，历史文本保存product-maturity-batch2-history-2026-10-10.csv，不追加矛盾结论。首次完整检查因旧嵌入清单失败，随后在独立源码树完成React构建和manifestgen，再运行完整检查；没有关闭哈希门禁或污染受保护静态资源。
