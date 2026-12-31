# 修复交接记录

> **归档提示（2026-12-19）**：本文件停留在 `2026-11-06`（`r303`），不再作为当前版本状态真源。最新变更请查看 [`internal/changelog/changelog.json`](internal/changelog/changelog.json) 与 [`docs/release-notes/`](docs/release-notes/)。

## 2026-11-06：AI工具目录减载（r303已部署）

- 最终生产v1.1.0-1c46e698-r303已部署并推送。工具定义24858→6382字节（-74.33%），短回答请求37624→19148字节（-49.11%）。8项真实页面/接口、4个对照样本、1个发现加载完成，残留0；六个相关后端包及最终定向回归通过。
- 本次耗时对照未证明稳定提速：短答5.733/2.460→5.290/6.857秒，概览7.998/8.907→21.626/7.555秒；慢样本上游20.445秒。不能只报更小输入或挑7.555秒称性能通过，详见docs/acceptance/2026-11-06-ai-tool-budget.md。
- r302即使普通短回答仍带约24.8KB schema。新选择器只预载六项基础主机/联网能力及当前任务相关工具，初始业务schema限制10KiB/16项；find_tools和todo另计。其他授权工具仍可发现，不截断定义、不扩权限、不缩短长任务轮数。否定句不应误触发预载，例如“不读取文件、日志”。跟进参考最近三条用户意图，不扫描工具正文。
- 原prefetchReads把修改后的只读验证也提前执行；红测已复现。新预取只跨修改/确认之前的只读前缀；memory_save虽标ReadOnly但有写副作用，必须作为边界。相同批次、同一主机/参数且白名单纯本地读取才去重，host_exec/外部工具/跨轮读取不复用。
- 初始三个红测分别复现28项常驻、同样读取执行两次、验证提前；已补目录完整性/跟进意图/超大schema可发现/跨主机隔离/延迟加载仍需确认回归。最终构建/生产状态见docs/acceptance/2026-11-06-ai-tool-budget.md，功能通过不等于稳定提速通过。

## 2026-11-06：推理程度与延迟优化开发

- 最终生产v1.1.0-c14f1192-r302已上线并推送Gitee。最终Chrome9项检查（含清理）通过、pageerror0、会话残留0；Terra四档接口校验通过且低/极高真实聊天通过，Sol仅low确认，其他三档未知保持禁用。详情docs/acceptance/2026-11-06-ai-reasoning-latency.md。
- SSE验收不要用Playwright response.finished作为终态，fetch读done/取消时可能长挂；等会话选中与后端trace完成，再核对UI和持久消息。首轮answer missing来自脚本过早断言，对应后台trace成功；失败记录保留。
- 全工具任务独立样本没有稳定提速，不能用短提示A/B宣称慢连接已解决。已测native schema约24.8KB/请求37.8–44.4KB，普通轮目录仍保留；连接复用获取/发送毫秒级，上游等待仍占主导。
- r301真实验收发现网关非法档位返回400但错误正文实际为泛化中文message/type=invalid_request_error，无字段名；不能仅匹配reasoning_effort。仅在相同payload合法值成功之后，对非法值负对照接受该JSON400，普通档位的泛化错误仍为未知；r302还补齐格式归一化并用probeVersion=2使旧未确定缓存失效。原r301未开放档位不可记为档位选择验收通过。
- 新增默认/low/medium/high/xhigh，按provider+model实测能力开放；必须额外用非法effort值作负对照，接受非法值的网关不能记为支持。超时、401/429、HTTP200错误对象均不标支持。检测最多5次短请求、全局单并发、预算/用量/审计，缓存包括接入地址和密钥变化，7天过期。
- contractgen一次进程仍持有旧的generated路由，新增路由后首次api-contract.js可能过期；再编译运行contractgen、manifestgen，contractgate通过后才构建。UI双语门禁不识别三元素标签元组；标签存[中文,English]二元素对，不加白名单。
- AI全包回归约300秒，不能因为暂时没输出就误判卡死。低强度实测短提示更快只是小样本；不能承诺920f575b的132秒任务按相同比例缩短。当前详细状态docs/acceptance/2026-11-06-ai-reasoning-latency.md。

## 2026-11-06：GPT-6.1延迟继续排查

- 920f575b五轮provider_ttfb到provider_first_byte分别0/1/0/0/1ms；末轮body首字节到first_delta814ms，不支持面板在拿到响应后再缓冲几十秒的解释，但不能排除上游发头之前缓冲。
- 原retryTransport overlay fixture首回EOF次回200，确实调用两次并退避700ms，该层无trace emitter；retries=0不能证明底层无重试，也不能因此推定本请求确有重试。发送后EOF/reset重发还存在重复推理/计费风险，不能把“无响应”等同“未上传请求”。
- 原prefaceHold会暂存<=80字符开场，遇tool丢弃；前几轮无可见文字不证明无生成文字。最后tool_choice=none仍带tools，schema成本待量化。2项隔离行为测试通过仅为诊断证据，非性能修复通过。
- 已更新docs/acceptance/2026-11-05-ai-latency-920f575b.md及build/reports/ai-latency-920f575b-20261105.html。Chrome离线报告检查5轮/3表/5链接、折叠操作与pageerror0通过。无产品源码/UI/生产改动、无计费模型调用。

## 2026-11-05：920f575b/GPT-6.1延迟只读排查

- 生产r300请求920f575b-c9a6-4d15-a53d-608eefe11c3c：gpt-6.1-terra/fast，总132.027秒，5轮上游首字节等待123.639秒（93.65%），16工具，首文字131.515秒。上下文0.404秒，不能笼统归因面板初始化慢。
- 源码TraitsForModel只识别gpt-5等effort家族，gpt-6.1-terra/sol为ThinkingNone；原函数overlay探针确认fast原生工具基础payload只有max_tokens8192/stream=true，未带reasoning_effort。动态think_switch内存状态未捕获，不能说已还原本次全部字段，也不能盲套第三方别名参数。未修改代码/模型配置/代理/超时，未新增计费模型调用。
- trace toolMs=11ms漏掉prefetchReads之前的真实执行；按批次区间实际5.160秒。prefetchReads已同轮6并发；thinkingMs=0不能证明上游没有隐藏思考。provider_connect是Do前状态，不是TCP完成；缺少GotConn/ConnectDone/WroteRequest等细粒度数据。
- 生产进程代理变量未设置；当前接入api.lingyunapi.xyz根路径HTTPS三次首字节0.635–0.684秒，但不是同输入聊天POST A/B，不能完全排除网络/连接池，也不能区分网关排队/输入处理/计算。滚动300trace不同工作量不能用来武断比较terra/sol快慢。
- 报告docs/acceptance/2026-11-05-ai-latency-920f575b.md，HTML build/reports/ai-latency-920f575b-20261105.html；仅存脱敏元数据，不保存实际问题、命令参数、工具正文或密钥。后续优化先验证网关具体参数，再减少轮次/量化schema预算与真实连接时序。

## 2026-11-05：已有AI对话切换主机

- 根因changeScope直接调用newConversation，清空items和conversationId；后台原有主机绑定也会拒绝直接换hostId。改为同一会话PATCH范围，显式空字符串清除到全部主机，保持历史/草稿/附件，失败保持原上下文；权限沿用HostAccessResolver。
- 切换边界在事务内写入[scope-change]记录，回放时旧待确认卡片失效；长任务restoreTodos不得越过范围边界恢复旧主机清单。新增接口通过可选PatchConversation能力兼容原Engine接口，rename省略hostId不覆盖范围。
- 发布首次MSYS mv重命名缓存目录Permission denied时，先检查绝对路径在本项目build/cache/react内，原生Move-Item可完成同目录重命名；失败产物清理后重新构建校验，不能把构建失败当部署完成。
- 前端协议标记必须ASCII，不能把中文内部前缀塞入UI源码以绕过双语文案门禁；UI仍用现有note和ScopePicker样式。生产a1017298/r300已部署，前端365测试和生产Chrome6项验收通过；记录docs/acceptance/2026-11-05-ai-host-scope.md。

## 2026-11-05：AI 18项修复与生产r299验收

- 18项已修复并部署，主体3868c460、边界56f0d28f、最终补丁5e0e6b0d；生产v1.1.0-5e0e6b0d-r299/schema28/签名桌面2.0.299。详细矩阵和范围docs/acceptance/2026-11-05-ai-repair.md。前端364测试、后端19相关包、生产基础32项及定向7组通过；有模拟分支/PG隔离/未执行项目，不能统称全部生产业务或原生Windows通过。
- r298验收真实发现AI流被审计failureRecorder阻断：ResponseController不仅需ServerTiming.Unwrap，也需failureRecorder.Unwrap。只测试Audit=nil不覆盖生产；新增启用Audit的真实HTTP/SSE完成回归后发r299。r298失败不计通过。
- 图片脚本定位可见textarea所属form，不能抓隐藏浮窗input；图片前端压缩为JPEG，刷新后以API实际保存的数据比对，等待历史会话和模型加载完成。最终生产真实识色/刷新/追问通过，测试会话与令牌清理0。
- 全局运行4项/32MiB事件buffer，慢viewer保留尾部；30秒真实网络写截止与完成保留期共同约束，过期StartRun重试也拒绝。独立回收用Go synctest虚拟时钟回归，不虚报墙钟长时压力。
- 确认/审批都原子认领；审批执行重新校验当前token/role/scope，合法member保持成员身份；LastUsed CAS不覆盖新策略。预算扩展失败也关闭，不能只测损坏JSON。
- 中文凭据过滤识别赋值，不误删“无密码登录被拒”。旧上下文分页清理使用memory_key，不是key；UPDATE比较旧值。生产只读复核10记忆/113摘要，敏感残留0；PG临时schema0，生产测试二进制已清理。
- 生产HTTP浏览器测试须设既有PANEL_ACCEPTANCE_NO_PROXY=1；原系统代理路径曾502，不把代理失败说成生产服务宕机。未更改生产网络/全局Git/系统代理或TLS校验。
- 本机python -X utf8会碰到已有site .pth编码错误；仅stdlib脚本可用python -S -X utf8。构建目标是cmd/panel-migrate，非cmd/migrate。报告/日志/临时产物继续放项目build/ai-repair。

## 2026-11-05：Gitee提交恢复与AI只读审查

- Gitee失败已定位为本机Mihomo全局TUN所选新加坡线路：Git http.proxy= / curl --noproxy不能绕过TUN。三处DNS结果一致；生产服务器同CDN TLS正常；本机暂时只排除Gitee三个IP后HTTP200、证书正常、推送成功。原先6004962c/38d616f0/0f4f2f93已推送，首次远端读回0f4f2f93。详情docs/acceptance/2026-11-05-gitee-tls.md。
- 没有关闭TLS校验或改全局Git/代理模式；用现有本机控制管道临时追加路由，finally恢复并读回模式、节点、原生产IP排除全部一致。未来原路径可能仍失败，按需直连脚本位于build/gitee-ai-review/push-via-direct.mjs。后续文档提交再用此方式推送，不强推。
- AI扩展审查报告docs/acceptance/2026-11-05-ai-review.md：18项未修（7 P1/11 P2），另2项静态待验证风险。AI01包括本地确认和MCP审批两套并发重复执行；新增资源范围绕过、令牌撤销后审批执行、LastUsed覆盖新策略、中文敏感记忆进入上下文、重定向凭据泄露、摘要倒退/预算绕过、MCP任务孤儿/名称碰撞/错误响应ID/禁用不生效。未改AI源码/UI或生产配置。
- 原有后端13个相关包、前端11文件44测试通过，不代表边界已覆盖；新复现通过Go overlay和原TS函数隔离构建，失败断言是缺陷证据。负游标由run.read现有clamp保护，不计bug；AI Ops持久store有CAS，不得把AI01泛化到全部Gateway。PostgreSQL并发/真实上游/原生桌面AI/生产写操作/长时压力没有验收。
- 敏感记忆探针只用REVIEW_DUMMY_VALUE；HTTP重定向探针只用本机fixture凭据。不要用真实密钥复现。MCP直接请求的当前身份刷新不等于后台审批重新鉴权；修复必须覆盖两条链。
- 浏览器首次AI直达存在上下文初始化时序；等待应用就绪后的AI页面可正常打开，不要报告成AI始终不可用。隐藏浮窗textarea不能作为主页面locator，使用可见textarea；不要抓取/发布真实会话标题/正文，截图遮罩aside。复测覆盖1440/1024/390，未发chat或AI业务写入请求。

## 2026-11-05：桌面端 D01–D09 修复

- 最终发布：源码6004962c、资源38d616f0，生产v1.1.0-38d616f0-r297，签名客户端2.0.297已可下载；10151424字节、SHA256及Ed25519校验通过。最终Chrome32项全部PASS_REAL；原生实际启动仍被审批阻断，不能记为Windows完整验收。此前Gitee TLS阻断已在本轮排除，相关提交已同步远端0f4f2f93。
- 基础验收旧默认host-7c863366及用户历史host-33ba均不再存在，不要用旧ID；最终从真实hosts选择web03 host-100b765f-f567-46a3-8718-ef23da17c10b通过。前两次401/403和监控失败是无效主机配置，失败证据保留，不放宽断言。优先现查hosts或通过PANEL_ACCEPTANCE_AGENT_HOST_ID明确传入。
- 浮层6场景浏览器矩阵通过，复测产物独立放build/desktop-fix，避免覆写旧审查证据；逻辑682×426不能叫原生150%缩放实测。发布内存点测约39MiB/可用547MiB，仅点测。

- 用户授权修复同日桌面审查9项。源码/范围/验证边界见 docs/acceptance/2026-11-05-desktop-repair.md；原审查报告保留历史发现，不能把其中“未修改代码”当作本轮状态。
- 默认本机编辑必须明确启动文本编辑器，禁止用远端扩展名的open关联；Open With使用.txt副本。下载使用独立临时文件并拒绝同目标在途任务；忙碌保存只保留最新内容并串行校验/回传，不解除版本保护。
- 独立窗口先预留ID和容量，再交接、创建确认后关闭源页；禁止满额随机换ID后仍关闭源终端。预留要同时协调其他面板窗口和mini。
- Portal视口变量必须放html；原有useVisualViewport的内联变量也要减去桌面标题栏，不能只加CSS默认值。全屏0偏移；专属弹窗旧top偏移已改为共享定位。
- 原生隔离启动本轮被自动审批拒绝“blocked by policy”，未绕过；只能报告已构建、Go真文件I/O和浏览器真实生产接口/模拟原生桥，不可冒充原生Windows完整验收。
- 浏览器验收几何应对可见getByRole('dialog')取值；querySelector('[role=dialog]')会误取隐藏的其他弹窗，曾产生top196的错误结果。mini没有.dt-mini类，按实际“迷你监控”标题与路由断言；这两次是工具错误，不是新产品缺陷。
- go vet默认有既有Win32 unsafe.Pointer告警，不能写成默认vet通过。报告/临时文件/构建输出均保持在项目D盘build内。

## 2026-11-05 桌面端只读深度审查

- 报告：docs/acceptance/2026-11-05-desktop-review.md；HTML在build/reports/desktop-review-20261105.html，证据在build/desktop-audit。审查基线3fa64367，真实UI用r296发布包提取的ServerPanel 2.0.296，不使用仓库旧2.0.0客户端。未修改产品代码/UI或部署。
- 9项发现：D01本机编辑ShellExecute可执行脚本（源码/文件关联）；D02并发同目标下载共用.part，真Windows隔离复现返回成功却写成BBB111（期望AAA111）；D03编辑回传busy时丢最新保存；D04桌面编辑未校验NUL/U+FFFD；D05全sticky标签超12；D06独立窗口满8后回退新ID不匹配终端交接；D07快捷键关闭后帮助仍称可用；D08迷你窗口重登固定进入/app/而非/app/__mini，实际看到完整工作台；D09用户补图确认审计抽屉top0/z50与桌面46px/z75标题栏重叠。
- 证据分级：D02为真本地HTTP+文件I/O（Go overlay不改源文件）；D03/04/05/06为原代码转译+mock函数复现；D01未执行脚本；D08为真实原生窗口。原Go测试通过、前端相关6文件50测试通过，36路由仅证明渲染/读取，不等于全部CRUD验收。
- 桌面当前继承生产Sakura（樱粉）配色：primary 345 48% 50%、background 350 30% 96%、radius1.25rem，不能按默认stone假定生产颜色。标题实际微软雅黑。后续沿用共享token与组件。
- 多窗口CDP需以实际boot.windowId选择main/mini，不能用第一个page；缩放后截图裁切、mobile-sheet动画中间态可能误判，须测量目标可见弹窗并等待动画结束。本次150%最终fits=true，不作为UI问题。
- 生物识别、安装卸载/开机注册、原地更新/回滚、真实证书更换、上传或覆盖业务文件未执行。测试客户端用本项目D盘独立data-dir和TEMP，已退出；产品代码无改动。
- 审查缓存清理被自动审批拒绝（blocked by policy），未绕过；独立WebView2缓存保留在build/desktop-audit/runtime/webview，未写回C盘。最终退出HTTP200跳转/login；表单异步加载，不能立即count=0就认定退出失败。
- D09在build/desktop-audit/drawer-repro.mjs用真实AuditDetail/Drawer/WindowControls和桌面编译CSS复现，样本数据无业务写入，未操作用户正在使用的客户端。原样exit1：标题y24–46与标题栏y0–46重叠；只调z会遮住窗口控件；恢复z75并预留46px后标题y70–92。仅诊断CSS，产品未改。Portal在body，后续桌面偏移变量必须可被Portal继承；Web与全屏偏移需分别验证。Radix外部pointer-events禁用使elementFromPoint跳过视觉上更高的标题栏，不能只靠命中测试断言无遮挡。Docker/K8s/服务/用户等共享抽屉要联动回归。

## 项目产物目录约定（2026-11-04 用户明确要求）

- 报告、可视化 HTML、截图、验收日志和临时脚本写入本项目 D 盘目录，不再使用 C:/Users/root/.codex/visualizations。
- 可视化报告统一放 build/reports；验收产物放 build 下专用目录；需要版本管理的说明文档仍放 docs。build 已被 Git 忽略，禁止把含敏感运行信息的旧验收脚本批量提交。
- 当前审查报告已从 C 盘迁至 build/reports/panel-readonly-review；2026-10-18 历史产物迁至 build/reports/panel-history-20261018。以后读取修复计划使用新位置，不再依赖旧 C 盘链接。

## 2026-11-04：终端纯数字输入不可见（优先修复）

- 用户确认普通命令行输入123也不显示。生产Chrome/web03实际复现：numericInput=1234567890、numericOutput=1234567890、renderedDigits=false；证据 build/terminal-before/result.json 和 terminal.png。
- 根因是 frontend/src/api/terminal.ts 对已经解码的TunnelFrame.payload再次JSON.parse：数字/null/布尔等合法JSON文本变成非字符串后丢弃，引用文本也会被改写。终端输出必须按原始文本传给xterm，不可根据正文是否像JSON猜编码。
- 修复前12个对应字符回归失败；修复后18个终端测试通过，保留Direct SSH output envelope和非字符串帧边界。旧测试中自行JSON.stringify(payload)的双重编码不是实际Agent协议，已改为真实字符串帧。
- 优先单独发布终端修复；R09远端复核及清理认领等改动仍在工作树，不能用工作树前端生成混进本次发布。使用deploy/build-release.sh从已提交快照构建，随后deploy_delta.sh部署。
- 终端修复0943b98e已推送并实际部署v1.1.0-0943b98e-r292；前端84文件345测试通过。生产Chrome/web03复测numericInput/numericOutput均1234567890且renderedDigits=true，截图与JSON在build/terminal-after-r292。已退出本次测试新建的shell，没有重置用户已有终端。
- 已迁移本项目两批C盘历史产物共20815文件，合计约2.27GiB，C盘原目录均不存在；新位置均在build/reports。构建临时目录也可用build/tmp（GOTMPDIR/TMP/TEMP），不要再把报告写回Codex默认C盘目录。

## R09 后台复核和清理协调（已发布 r293）

- objstore.Inspector：S3只HEAD、SFTP只Lstat，检查存在/普通文件/字节数，不读取备份正文。Offsite后台每10分钟到期复核、失败2分钟复核；全轮最多20对象/30秒，每目标最多4对象，目标轮转避免长期饥饿。HTTP Summary不做网络请求。
- 复核复用持久化UpdatedAt/NextAttemptAt及CAS所有权；在途、超过30分钟未确认、出现复核错误的副本不计保护；上传超过24小时仍按既定新鲜度排除。错误不会清空原上传时间/对象键，后续复核恢复可消警，手工重传可用。
- 协调修复：远端清理必须先认领CopyDeleting再Remove，旧快照不能先删除后发现CAS失败；清理租约到期可在重启后继续，失败保留租约和错误。前端使用原有Badge主题显示复核失败/清理中，并禁止在上传/清理时点重试；无UI框架改动。
- 定向备份/对象存储/API/web/应用中心测试均通过；新增SQLite关闭重开、复核/清理认领、旧快照保护、清理重启、远端删除/恢复/不可达、HEAD无正文回归。
- 新增真实loopback SSH/SFTP客户端传输：创建/读写/元数据/删除、断线不发布半成品、加密口令轮换后重建Offsite仍能取回旧/新副本。服务端使用内存文件系统，不得写成生产真实异地灾备完成。
- 当前复核只证明存在与字节数；同尺寸内容损坏仍由取回时的完整SHA256/认证解密检查拦截。生产尚无异地目标，不能把隔离测试替代实际目标/断电灾备验收。

## 2026-11-05：继续剩余缺口

- r293 v1.1.0-ab152f34-r293 已部署并推送；Chrome基础32项通过，生产异地targets/copies均0。用户明确没有目标，不创建虚假目标；真实异地灾备验收保留待条件具备。
- 终端验收固化为 acceptance/browser/run-terminal-echo.mjs（环境变量凭据、独立shell、不回车执行数字、结束清理自己的输入/会话）；r293实际1234567890传输和显示通过。
- R18补充真实256MiB镜像I/O门禁：完整校验读取268435460字节、259ms、CPU约266ms；可信身份列表10次共4ms、读取0字节、RSS约10MiB。CPU计数0表示低于Windows计时分辨率，不表示无CPU开销。共享测试计数器迁到internal/testfixture/processmetrics，Linux交叉编译通过；不增加生产采样或后台负担。
- R14实际WordPress实装发现不可达镜像源优先且可等待30分钟。仅本次任务8f9aeadf-cc6a-4c0f-9c30-08e7b84b21e9已取消；清理任务d7150c87-5e4d-4656-b656-936c0fd4556a成功100%。软件任务取消必须使用/api/v8/software/tasks/{id}/cancel。
- 新修复保留原有白名单镜像源/daemon回退；有界探测只调整顺序；90秒拉取无进度切换，正常下载保留30分钟上限。实际生成Bash脚本6个场景及子进程退出回归通过，待发布并升级独立web03 Agent后再次实际安装。不得用生产业务主机/物理主机做安装测试。
- web03 MySQL现有root密码未知，一次请求级连接探测失败后停止；不能将旧.125凭据默认为当前.126或实验机凭据，更不能猜密码/读取保险库绕过授权。
- R15补充已复现并修复：BackupCenter先Quiesce再RestoreConfiguration，旧实现调用拒绝stopped的UpdateConfig导致恢复失败。新内部恢复路径要求admin/主机授权、stopped、无活动动作，持有共享操作锁；只接受模板公开字段，原子ReplaceConfig，保留Vault和秘密引用，不启动部署。普通UpdateConfig停止限制保持。停止恢复、秘密/未知字段拒绝、非管理员、锁冲突和运行中拒绝回归通过；应用/备份相关包及vet通过。此补充须独立发布，不能混记已在r294。

## r294 / r295 实际发布与验收

- 886f2f7f（镜像源/实际I/O门禁）已部署r294；4170f801（静默配置恢复）已部署r295，两提交已推送Gitee。r295实际health/runtime版本一致、schema27、DB/MCP健康；前端哈希仍87130c6e，未变UI。点测面板MemoryCurrent约45.5MiB、可用525MiB，仅为点测。
- web03仅本测试主机Agent升级到r294+616f716a27，Agent与Docker broker/软件helper重启完成、在线；r295显示Agent代码指纹相同无需再次升级。Agent升级/面板发版应串行，避免活动下载的目标版本/校验清单在发版时变化。
- r295 Chrome基础验收32项PASS_REAL，build/remaining-r295-browser-final/summary.json；首次漏传release manifest导致身份比对失败是工具配置错误，已按实际发布包清单重跑，不能忽略失败直接报过。基础页面检查不等于深层写入/恢复完成。
- r295终端实际数字输入、收到回显和渲染均通过，build/terminal-echo-r295-checked/result.json；冷启动连同输入约13.7s。前两轮加载超时未计成功；独立HTTP下载xterm.js约8.1s/35KiB每秒。专项工具补domcontentloaded导航、加载时序、失败截图/模块时序；60s诊断等待不等于性能预算放宽。
- 验收脚本多次重新登录触发后端15次/10分钟限流（429），不要重启/改安全设置绕过；长任务应在同一会话轮询。当前WordPress验收助手仅登录一次、复用会话，结束只清理本次375be609-e002-42f1-88af-fc96032122c4的资源。
- 补充服务层真实SQLite恢复测试：通过触发器让公开字段写入失败，验证整笔回滚和秘密引用保留；随后成功恢复，关闭/重开数据库并重建服务，停止状态/恢复值/秘密引用仍正确。build/restore-config-sql.log通过；不等于远端磁盘恢复实测。
- 浏览器验收脚本把TEMP/TMP/TMPDIR设为本项目build/tmp/browser；需要先mkdir，Playwright不会自动创建缺失的临时目录根。默认报告也改到build/browser-acceptance，依赖从脚本位置解析，支持从frontend调用npm验收命令；不改系统环境变量。

## R14补充：软件取消与任务中心终态冲突

- 实际WordPress375be609-e002-42f1-88af-fc96032122c4在验收等待上限后取消，native软件记录cancelled/TASK_CANCELLED，中央任务却failed/任务中心状态同步失败。卸载purge任务c6dd46de-bbcc-4260-ad26-589e12ba3f7f成功100%，已安装清单恢复仅k3s/nodejs。
- 根因：中央状态机要求running→cancelling→cancelled，软件取消仍同步running，未持久镜像取消意图，最终cancelled转移被拒；旧progress快照也可能倒退。修复按权威软件记录读取状态、持久镜像cancelRequested、正确使用cancelling，恢复遗漏中间态；冲突最多重读3次。中央源取消回调承认cancelling，不再错误返回409。中央同步失败也继续取消本软件任务的本地worker。
- 实际SQLite回归先红（中央仍running/CancelRequested=false），后绿；覆盖停止前取消、运行中取消、旧快照和进程丢失中间态。变更仅影响软件源同步及该源取消确认，不放宽TaskCenter公共状态机；正常进度多一次本地有界读取，不新增定时器/网络请求。待发布r296及短任务实际取消验收。

## r296 最终读回（2026-11-05 SGT）

- 52363fbb已推送并实际部署v1.1.0-52363fbb-r296，schema27，DB/MCP健康，前端哈希87130c6e不变。以下r284–r295段落为历史快照，不能用旧的待发布状态覆盖本节结果。
- Chrome基础32项PASS_REAL，build/remaining-r296-browser/summary.json；终端独立新shell数字输入/回显/显示通过，build/terminal-echo-r296/result.json。内存点测MemoryCurrent=48742400（46.5MiB）、可用540MiB，仅点测。
- 新取消缺陷真实验收两路均通过：任务中心ffcdd94a-e875-42e3-8859-6101355397d7、软件模块7c1e435e-5fed-470e-8e74-18a88619189e均在下载阶段取消；native/central均cancelled且CancelRequested=true。清理任务a61c668f-0943-4a48-87ea-fe0d296b48fa及054b63f1-381d-4a16-b4ee-4ef41675a588均success，实验主机安装清单前后仅k3s/nodejs。证据build/remaining-cancel-r296.json及任务页截图。
- 完整WordPress安装仍未通过：此前镜像分层下载未在本次有界窗口完成，已取消并purge；旧测试历史中央failed/nativecancelled是修复前证据，未强改历史记录。没有清理共享Docker镜像缓存。
- 仍须明确保留的实际验收：用户无异地目标；千表CRUD缺独立数据库凭据；K8s/AppCenter完整故障恢复、PostgreSQL/组授权/MFA完整权限矩阵和全部工作区/多Agent长时间容量未证明。回归/32个读页面检查不能冒充这些验收完成。

## 2026-11-04：19 项审查问题修复

- 范围：按仓库外 `panel-readonly-review/repair-plan.md` 顺序实施 R14、R02、R01、R03、R04、R19、R08、R13、R15、R06、R05、R07、R09、R17、R16、R10、R18、R11、R12，另跟踪 U01。
- 保持现有 UI 框架、主题令牌与模块协作；每项记录源码、测试、部署、真实验收，不能混记完成状态。
- 旧交接文档位于被 Git 忽略的 `ops-review/HANDOFF.md`，内容停留在 r147，不能据此判断当前版本。本轮起点经生产 `/health` 核实为 `v1.1.0-d993566e-r284`，schema 27。
- 发布入口为 `ops-review/release/release3.sh`，先核对脚本与最新运行目录。发布需提交源码，构建脚本从提交归档，未提交变更不会进入包。
- Windows PowerShell 默认找不到 SSH；使用 `C:/Program Files/Git/usr/bin/ssh.exe`。Shell 工具以进程内 PATH 加入 Git usr/bin、bin，不修改系统 PATH。
- Python 标准库脚本用 `python -S -X utf8`，避免用户 site-packages 中旧编码 `.pth` 加载失败。
- Go 测试在 Windows 有平台跳过；Shell 应额外在目标 Linux `/bin/sh`、Bash 检查。杀毒软件可能移除安全扫描样本，样本缺失不能算覆盖通过。
- 生产面板主机仅 2GB，无 swap；本轮起点约 514MB 可用。构建与压力/故障注入不在生产机执行；生产仅有界实际功能验证。
- 生产 web02 业务主机不用于安装/破坏测试；使用独立验收资源，失败清理只作用于本次创建的资源。

| 问题 | 源码/验证 | 部署/实际验收 |
|---|---|---|
| R14 | 1038ad84；Go全量与504份脚本解析通过 | r285；Adminer实装HTTP200及卸载通过，WordPress任务仍需核实/清理 |
| R02/R01/R03/R04/R19 | a449da7d；权限及TCP回归通过 | r286；有界实际API/TCP验证通过，完整矩阵仍有待验项 |
| R08/R13/R15/R06 | 0c1a7e0e；故障恢复回归、前端331测试通过 | r287已部署；完整实际故障验收未关闭 |
| R05/R07/R09及R06补充 | e9deaabf/0899ad28/dd6077b4；后端相关包及331前端测试通过 | r288发布中，尚未记录最终版本/真实验收 |
| R17/R16/R10/R18/R11/R12/U01 | 待继续 | 未完成 |

新增注意：Git sh 的 POSIX 模式和 Linux Bash 对参数展开中引号的解析不同；Shell 脚本不能只用开发机 `sh -n` 判定通过。内网穿透的 Agent 连接不会通过后续 SetDeadline 延长已开始的 Receive，空闲判断使用双向共享活动时间，不能据此误断单向传输。


## 2026-11-04 恢复批次发布前更新

- 权限批次 a449da7d 已部署 r286。生产实际 API 验证目标只读拒绝、授权到期启动拒绝、撤销后恢复拒绝、密码限制的浏览器/Token 一致性；临时用户/传输/映射已清理。AI 策略损坏和账户查询失败采用故障回归，不能写成生产故障注入完成。
- R19 实际 Agent SSH TCP 流验证：停用后现有连接 EOF、活动归零、重新启用恢复，测试映射删除完成。
- R14 Adminer 真安装成功，终端请求 HTTP200，卸载成功；WordPress 含数据库安装任务 a0d12de8-a6fb-47a4-b971-1970635cf05b 待核实最终结果并清理。
- R08 保留加密密钥版本及历史口令取回；R13 缩容前持久恢复日志；R15 加密配置前态/保留任务编号/失败补偿及重启对账；R06 全 SFTP 生命周期超时取消。均已实现，本批待部署实际验收。
- R15 暂时拒绝已停止应用更新运行配置，提示先启动，避免补偿意外启动原本停止的应用；这项行为限制须后续验收明确记录。
- 本批前端 84 文件/331 测试通过。Go 全量第一次失败仅新增中文提示英文映射及生成契约，已补充；API/契约/嵌入资源定向重跑通过，其他包全量已通过。
- 生成契约后需再次运行 contractgen，当前生成器同次进程编译的旧 registry 会进入 api-contract.js；manifestgen 在最终所有 assets 写完后运行，避免并发生成导致哈希不匹配。


## r287 已部署及后续备份批次

- r287 实际发布完成：v1.1.0-0302a5d5-r287；上传首次SSH被关闭后自动重试成功，包完整性验证、升级完成、HTTP302入口恢复。源码及资产已成功推送 Gitee feature/v1.1-development 至0302a5d5。
- Git 默认代理导致TLS握手断开；本轮用单次命令 http.proxy=、schannel、HTTP/1.1 推送成功，未关闭证书校验、未改全局配置。
- R05 已实现：持久化条件认领、2分钟租约/40秒续租、过期uploading恢复、旧执行者最终状态隔离、稳定副本编号。注意 failed→pending 的人工复制入口也必须走CAS，禁止无条件SaveCopy覆盖租约。
- R07 已实现：取回存储级互斥、大小+512MB准入余量、逐写容量/输出上限、独立临时文件、校验后发布，失败保留原文件。跨进程的共享卷容量仍依赖实时空间复核，未宣称全局预留。
- R09 已收紧：只统计健康启用目标的24小时内成功副本；面板覆盖必须匹配最新本地灾备包；查询失败/无近期副本警告，前端禁止零副本绿灯。远端对象外部删除的实时发现未补，不能宣称持续验证远端存在性。
- R06 补充：SSH及SFTP初始化绝对15秒握手预算；取消后独立5秒连接清理自己的临时文件，清理失败精确对象路径随错误保留。
- 后端backupcenter/objstore/API/web/contract相关包通过；前端84文件331测试及构建通过；这批尚未生产验收。R17/R16/R10/R18/R11/R12/U01仍未完成。


- R05补充复核：人工失败重试统一CAS；清理条件删除且排除uploading；续租10秒截止，发布前重新持有租约。SFTP无POSIX覆盖时仅复用字节大小与SHA256均相等的已有对象。
- CUA浏览器恢复调用返回browser.user unavailable，尚未完成本批真实页面验收。不得把后台API或构建结果代替浏览器验收。


## r288 生产读回（2026-11-04 11:33 SGT）

- 实际生产 /health: v1.1.0-d81ffb2e-r288，commit d81ffb2ee41a174954c1ce0cb206ad4e2ee0aef3，schema27，status ok、database/mcp true；发布器 upgrade complete 与入口HTTP302确认。
- Go全量 go test -p4 -count=1 -timeout12m ./... 本次exit0，未跳过嵌入资产检查。后端定向go vet通过，前端84文件331测试及构建通过。
- 生产offsite targets/copies实际200，当前无目标/无副本，summary准确给no_offsite/零上传/未保护；这不等于真实SFTP/轮换/断线恢复验收。
- WordPress实装失败原因Agent离线。仅本次新建测试安装执行卸载purge，任务 e430028a-f5e4-4755-880a-d71bd1ad5519 实际success100%，消息确认已卸载并删除数据；不计为含数据库安装通过。
- 浏览器重新绑定已有标签页后恢复，r287主机列表实际加载5台；r288后完整浏览器场景仍待继续。
- 现有13项已有修复源码，不代表13项全部生产验收通过；剩余R17/R16/R10/R18/R11/R12和U01未修，下一步从R17继续。尚不可报19项完成。


## 2026-11-04 本轮提交（先提交，暂停发布）

- R17 已提交882a5b11及资产9e1a4ef3：版本化单元/真实进程探测，实际连接成功优先。r289构建成功，但SSH在握手前断开，未发布；生产仍r288。
- R16 本轮源码：持久化registry claim与前态快照；原插件与MCP分别恢复；依赖校验先于移除；Get传播DB读取错误；claim后取快照；补偿校验owner/期限；MCP锁等待有界；10秒周期对账、MCP/部署入口隔离待协调插件。新增SQLite重开、失败补偿、重启恢复、依赖阻止卸载回归。
- R10 本轮源码：表名包含/精确服务端查询、100行分页、total/hasMore；新增Agent能力database.tables.paged，旧Agent明确要求升级。前端沿用现有库名入口与共享主题组件，补分页/精确匹配控制。
- R18 本轮源码：列表只读取文件身份元数据，下载校验结果复用；冷启动/变化文件单并发后台校验，2分钟预算；创建VM的完整哈希校验保留。新增变更失效回归。尚无生产大镜像性能实测。
- R12 本轮源码：普通字典文案改写，必要Agent/注册安全提示/官方产品名以精确键、精确语言文本及理由登记例外；检查器仍运行，文本变化需复核。同步更新旧词典插值测试预期。
- U01 补强：同一身份后台刷新失败保留已加载的数据和错误，账户/主机切换仍按原有身份边界清空；不宣称已复现和根治窄屏现象。
- R11实际性能门禁尚未实现；完整19项生产验收尚未关闭。本轮按用户“先把代码提交上去”暂停后续开发和部署。
- 登录故障核实：代理全局+TUN时TCP立即EOF；同机切DIRECT时/health与/login均200，生产server-panel/nginx均active，仍r288。Mihomo DIRECT探测成功，证明本次已观测失败来自所选代理路径。普通Windows New-NetRoute被访问权限拒绝，未生效；后改合法Mihomo API给生产IP添加TUN route-exclude-address、Windows系统代理例外，保留global/TUN/system proxy开启。持久Merge.yaml与verge.yaml已备份；随后现有生产账号登录及受保护offsite接口200。浏览器完整登录尚待复验，不把API结果混成浏览器验收。
- 后台SSH隧道曾被自动审批拒绝，随后使用单次只读SSH检查完成诊断，没有建立该隧道。

## 2026-11-04：r290 落地与 R11 缺口补齐

- r290 实际发布完成，版本 v1.1.0-d483c63d-r290；HTTP302、认证 runtime 200、schema27 读回一致。生产插件测试仅创建 repair-r290-*，安装/启用/停用/详情读回通过并已删除本次资源。
- 本轮 Go 全量 `go test -p4 -count=1 -timeout12m ./...` exit0（AI 包约296秒不是卡死）；前端84文件333测试及 typecheck 通过。
- R11 已加入真实浏览器 HostsPage/查询 hook 和 loopback HTTP→service→SQLite 的隔离门禁，接入 Integration/Full。记录真实请求、取消、旧响应、React 提交/耗时/堆、后端并发/分配/RSS/I/O。明确不把静态计划或隔离数据写成真实 Agent 压测，详细边界见 docs/acceptance/2026-11-04-measured-performance.md。
- U01 三宽度390/768/1440实际页面刷新503回归：保留10/100/500条记录且显示错误；不声称原始偶发现象所有触发条件已找到。
- 发布坑：只用 MSYS2_ENV_CONV_EXCL=VITE_APP_BASE_PATH;VITE_ASSET_BASE 保护环境变量；不要设置 MSYS_NO_PATHCONV=1，否则桌面签名工具收到 /c/Users/... 无法读密钥。失败包不部署，使用新 staging 目录恢复，不删除活动锁。
- 浏览器验收旧脚本宽泛匹配“登录”会误点“账号登录”页签；需精确按钮名称并等待 /app 路由。React 路由必须等实际内容挂载：桌面用 data-active-pane=true，移动端用 main，不能在 domcontentloaded 立即取空 body 判失败。HTTP 验收采用独立浏览器可选直连参数，不修改全局代理；HTTPS 不再关闭证书验证。
- r291 已实际发布：v1.1.0-a7c056bd-r291，commit a7c056bd9b6a34e2de44bc78c33d9dbf493f0d04；源提交已推送 Gitee。升级校验/入口302、认证 runtime/health、schema27正常。新增门禁只在开发/验收运行；前端 hash 与 r290 相同，产品 UI 无更改。
- 最新 Chrome 独立验收实际32项 PASS_REAL，证据 build/r291-browser/summary.json；覆盖账号登录/退出、运行身份、各模块页面渲染、监控实时状态、AI浮窗、浏览器存储键和768/1280/1366/1920宽度。只是基础读操作验收，不能写成数据库CRUD、K8s变更、灾备恢复或远程桌面实际全部功能验收。
- 脚本另外两个误判已修：监控默认在“看板”，需点击“实时”再检查对应状态；AI浮窗可能已打开，不能盲点切换关闭；退出要等待登录路由。最新工具修正与部署记录单独提交，未改产品行为。
- r291 健康读回 panel cgroup MemoryCurrent=67407872（约64.3MiB），可用内存521MiB；点测不能代替压测。完整19项实际验收仍未关闭，特别是异地目标/SFTP/轮换、远端对象删除持续检测、K8s与AppCenter故障恢复、旧Agent升级后的千表CRUD、大镜像I/O、全工作区性能。

## 2026-11-06 AI 等待优化候选（r304 发布前）

- 普通短对话精简系统说明；主机操作、长历史、历史摘要、未完成 todo 保留完整说明。可用工具、权限、确认和审计入口保持原链路。追踪仅新增上下文档位及初始文本字节数，不保存正文。
- 综合诊断优先已有 host_diagnose，专项证据仍可按需发现。不能把少调用当成诊断完整性证明。
- 自动连接重试、HTTP重试、完整但不合法回复纠正共享整轮3次额外预算；成功的工具轮次不计重试。已配置备用模型预留同一预算的一次，避免预算耗尽使已有备用功能失效。
- 请求发出后断线/客户端等待超时、流缺少DONE视为结果不确定，停止自动重发和自动切备用；完整DONE但缺少finish reason仍走有界协议纠正。http.Client会包装超时，须在请求上下文保留发送状态。
- 故障回归保留不确定结果、共享预算、备用模型、取消等待、真实HTTP上传后超时、断流不执行工具、摘要安全边界；六包go test及AI/API go vet通过。此前失败记录保留在build/ai-next；对话范围测试原消息时间设为明确较早以消除夹具排序抖动，未改生产消息排序。
- r303基线：生产直连同一上游最小181字节请求三次3.561/18.294/6.447秒；面板短对话3.501/2.713/5.251秒。仅固定提示/模型/低推理/输出上限，payload不完全相同且分批，不能推断队列与模型内部耗时或稳定加速。
- 本条为发布前记录，尚未部署r304、尚未完成这一轮生产验收，不得标记全部通过。

## 2026-11-06 r304 生产验收完成记录

- 源码9c16b9af0b130f55bceab92e427c78a755916a47已推送Gitee feature/v1.1-development；发布包门禁通过，r304实际升级完成，health/ready读回版本、schema28及前端原哈希一致。
- Chrome9项页面验收通过，包含低/极高真实请求、刷新保持、非法档位0上游、1440/390菜单、主机列表及无页面错误。能力选择读取此前实测缓存，本轮没有重新跑能力探测。
- 真正已发送请求点击停止198ms后台结束、活动运行0、一次上游请求且无自动重试；不能据此推断网关内部计算和计费停止。
- 短对话输入19113→9713字节（-49.2%）；r303三样本3.501/2.713/5.251秒，r304为12.824/3.113/2.191秒。长尾仍在上游，不能宣称稳定加速。
- web03只读综合诊断一次对比56.967→27.916秒、4→3模型轮次、12→2工具调用（host_diagnose及host_exec）；取证范围因模型不同，不当成质量等价或全部查询冗余证明。工具发现两轮成功加载备份定义，0实际业务工具执行。
- 全部自建对话已删除、没有残留运行；临时生产最小探针/root/incoming/ai-next-direct已删除。验收后进程内存44.7MiB是点测，不是压测。
- 完整实测及边界：docs/acceptance/2026-11-06-ai-next-optimization.md；本地HTML build/reports/ai-next-acceptance-20261106.html；日志都位于项目build/ai-next。上游内部排队归因、稳定P95、大并发及历史全部缺口没有因此关闭。

## 2026-11-06 面板逐模块只读审查

- 基线源码77169153、生产r304。审查报告：docs/reviews/2026-11-06-module-review.md；交互HTML：build/reports/module-review-20261106.html；37项模块/客户端覆盖记录，不能理解为全部源码逐行或全部真实业务矩阵已验。
- 本轮发现10项问题：最后管理员并发保护、MFA挑战并发消费、Redis切库草稿未隔离/切键旧响应、MySQL恢复验证目标缺失、数据库旧表写后刷新、证书异步主机错配与错误吞没、全局路由被自动主机选择覆盖、通知隐藏状态跨账号、Windows测速测试计时断言不稳定。逐项区分源码确认、隔离适配器复现和生产页面复现；没有生产破坏性操作。
- 全局上下文生产真实复验：无已选主机时K8s/任务/审计/告警/安全跳转主机概览，AI/apps/settings控制组保留路由。后续修复应区分自动上下文恢复与用户主动进入主机，不能继续逐个补遗漏白名单。
- 探针使用Go overlay和提取原TS函数，都在build目录，未修改产品或已有测试源。提取函数的伪API复现不是原生Redis/数据库生产CRUD验收。
- 本轮前端88文件369测试通过。后端全量第一次误用Windows自带WSL bash，改进程PATH至Git bash后operations单包通过；全量第二次仍失败于security测速断言，20次复测5次失败，禁止报全量通过。
- 原浏览器脚本不识别--direct，应使用PANEL_ACCEPTANCE_NO_PROXY=1；默认清单/默认旧hostId会制造版本/监控误判，不能写为生产故障。失败证据与后续自建真实身份/模块记录均保留。
- 生产异地目标/副本均0，不能实际验灾备；/dev/kvm不存在，VM容量503且页面明确未启用，属环境限制。MCP65项AVAILABLE是注册状态，不代表65项都真实调用。本轮未收费调用模型或发外部通知。
- 额外风险分别登记：映射持久身份写死admin需核实创建者撤回语义、通知8槽无持久排队重试、远程桌面alpha通道首帧判定。未把这些写成已生产复现漏洞；未更改生产配置或部署。

## 2026-11-06 逐模块修复候选（发布前）

- MR01–MR10及RK01–RK03已实现修复源码；本条尚不代表生产发布/全部业务验收完成。保留Warm stone样式、既有组件及权限审计链路。
- 管理员写事务先取得数据库锁后读/计数；SQLite双服务回归通过；真实生产PostgreSQL仅在本次mr_repair_*独立schema测试并发禁用/降级/删除，三项均只允许一次成功，剩1管理员，schema及临时二进制已清理，未触碰真实账号。
- MFA有效挑战在验证前原子领取；Redis按连接/DB/键隔离草稿与读取响应；数据库写操作按表/凭据身份作废旧刷新；恢复验证先精确确认目标库，再连接目标读取元数据；不把库存在等同完整备份内容一致。
- 证书列表沿用共享查询与ErrorNotice，保留同主机已有数据；自动主机协调不再改全局URL；通知本地状态按面板源与账号隔离；测速测试控制回环延迟，业务指标未修改。
- 通知加密持久队列限制256项/2MiB、8并发、20秒请求、最多4次投递；空闲每5秒读一次。单实例至少一次语义，异常重启可能重复；Done闭包不跨进程保留，不能宣称exactly-once或所有事件状态跨重启自动回填。真实文件数据库重开投递及12条突发/503重试/停用阻止投递回归通过。
- 穿透每次建连及活动流每5秒复查当前创建者身份/主机授权，撤权关闭监听与连接；不是逐包查库。VNC首帧等待实际绘图矩形及flush，RDP等渲染同步，避免alpha=255误判；真实远端画面仍需验收。
- Go全量通过；前端90文件371测试及typecheck通过；Chrome真实组件+隔离API三场景通过；测速20次通过。浏览器夹具两次失败分别是Redis/表按钮名称定位错误，最终改精确选择器后通过，保留失败日志。
- 工具坑：Add File在已有路径可能覆盖文件。restore_target_test.go曾被覆盖，已按HEAD完整恢复，新测试另命名restore_verify_target_test.go；写文件前先检查存在。Windows Python使用UTF-8；Go operations测试进程PATH优先Git bash避免WSL bash。新改动及门禁日志在build/module-repair，未写C盘。

## 2026-11-06 r305 已落地 / RDP 首帧补强候选

- r305源码dc69192e已推送并实际升级；health/ready、schema28、前端哈希读回一致，web01/web03 Agent升级通过。生产36导航入口、15主机入口、8全局路由检查0 JS异常、1440/390无文档横向溢出。短等待的内容不足须延长等待复查，不能以字数阈值直接判空白Bug。
- 原生Redis已通过生产Chrome→API→web03 Agent验证：延迟真实A回复不覆盖B、B保存成功、切db14→15清草稿且新库/旧键未误改；全部本次临时键删除。保存值没有额外确认弹窗；首次脚本错误等待弹窗超时，清理完成后修正脚本复验通过，保留失败记录。
- 生产隔离PostgreSQL通知测试：加密队列关闭连接重开后12成功/13HTTP、峰值8，1次503重试；0外部接收人，独立schema及二进制已清理。生产通知页删除/恢复与面板+账号范围存储通过；未执行真实双账号切换。
- 收尾发现RDP Client.onsync在display.flush完成前触发，且仅size/sync不是真实画面。补强为观察可见图层绘图指令并等待实际flush；不把光标负图层算桌面。真实Guacamole+原生WebSocket黑图像回归与noVNC同类回归通过，补强源码尚待r306部署。本次不能只改文档将RDP标为通过。
- 真实Windows桌面新连接、原生MySQL完整备份恢复、SQL写入切表全矩阵、生产映射撤权和双账号切换仍未完整验收。相应修复的隔离测试不冒充这些实测。

## 2026-11-06 r306 最终读回与交付

- r306实际部署完成：v1.1.0-6889775c-r306，运行源码6889775c79ae521c0caf8aabd233bfaf3951d055已推送Gitee；health/ready、schema28、前端哈希1848abb6e00bf4101b3f94df24a267e0ec4a9bb093d14975b19c39742f8159b6一致。桌面签名更新入口实际2.0.306；不是已安装客户端升级成功证据。
- 最终前端91文件372测试、typecheck、Chrome5项定向回归全部通过，含真实Guacamole与noVNC协议/绘图、Redis、切表、证书异步。浏览器profile临时目录与报告均在项目build。Go全量此前通过，后端业务未再修改，MFA测试补有界失败并复跑3次通过。
- r306 Chrome重新检查36导航入口、15主机入口+K8s/VM复查、8全局路由，0 JS错误、1440/390无文档横向溢出。远程桌面主机子路由应是/hosts/:id/desktop；旧脚本remote-desktop后缀可能落默认页，本次改正并实读。K8s读取偶有加载等待，不以短等待字符数判空白；本次host复查真实集群内容已读取。
- 最终内存约52.8MiB、TasksCurrent=9；20次loopback串行health P50=1.977ms、P95=7.169ms；仅点测不是容量/稳定P95承诺。虚拟机503为无KVM环境限制，未标功能通过。
- 本轮13项修复源码已部署；原生Redis、隔离生产PostgreSQL并发/通知投递及生产通知页面验证通过，临时资源全部清理。原生MySQL完整恢复、原生SQL切表写矩阵、真实双账号切换、生产映射撤权、真实Windows新桌面连接仍未完整执行，不能将修复部署与这些业务验收混为一谈。
- 完整记录docs/acceptance/2026-11-06-module-repair.md；HTML build/reports/module-repair-20261106.html，已验证1440/390布局和搜索筛选。原始日志在build/module-repair。r305原生数据验收记录保留，r306补强RDP后重新部署/验收，不因文档提交重建运行时。

## 2026-11-06 Windows 删除后重新接入修复（发布前）

- 本机实际 ServerPanelAgent 为 r174，仍读取已删除 host-fd2c6c98 的配置和 HTTPS8443；新主机为 host-b2631f0d。常驻服务没有跟随新接入生效，不能把一次测试连接成功视为持续在线。
- 已校验 r306 发布包和 Windows exe SHA；管理员修复注册返回502，脚本恢复原程序/受保护配置并重启旧服务。进一步直接在生产中继确认409 DUPLICATE_DEVICE_IDENTITY：旧主机删除后中继仍持有同物理设备的旧绑定。此次502真实来自生产注册端点，不能误归因代理。
- 候选修复：中继冲突返回仅授权控制面可见的旧身份；面板确认旧主机已删除才允许一次精确重绑定；离线/禁用的现有主机不允许抢占；原机器身份不匹配拒绝，旧凭据和会话撤销。注册为低频操作，无心跳额外查询。
- 安装命令传播子进程失败，finally清理脚本；未知OS不再走Linux账户脚本；桌面账户组件按主机隔离。接入指南添加管理员PowerShell卸载服务/当前程序/当前凭据命令，保留备份和第三方VNC。卸载命令仅做语法解析，不对真实机器执行。
- 定向relay/web/desktopaccounts全部测试和vet、前端91文件372测试/typecheck/文案检查通过。尚未发布，本条不代表生产或真实Windows桌面通过。
- 中继是独立服务，不包含在现有标准面板包中；只更新面板不会更新中继，需独立不可变构建、备份服务配置及可回滚部署。

## 2026-11-06 Windows r307 生产实际验收

- cc8325dc 已推送并实际发布r307；独立中继从r39另行更新到不可变r307目录，覆盖文件90-r307.conf，原unit和二进制保留；带CA验证/ready实际成功。不能只发面板包而漏发中继修复。
- 本机Agent已r174→r307并重绑host-b2631f0d。Chrome实际接收1920×1080当前Windows屏幕，连接1.633秒、页面首帧约1.5秒，显示12秒后主动断开；Windows账户3项，11:18→11:20指标时间前进，非stale/noData，服务PID11708持续运行。
- 启动时11:15:54一次SCM恢复事件仍保留，尚未读受保护日志确认具体退出原因；不可把存在HTTPS迁移代码直接写成已确认原因。维修脚本仅短暂Running就写success，结果里曾Stopped；最终以后续真实服务、持续指标和桌面画面为验收依据，不能信脚本标志替代健康检查。
- Windows卸载命令已在真实接入指南1440/390页面可见，沿用主题，语法检查通过，未卸载真实主机。临时令牌文件已删除。指南保留备份/第三方VNC，重新接入获取新命令。
- 后端三包完整测试/vet与前端91/372、typecheck、文案门禁通过。health20点测P50=2.181ms/P95=6.378ms，面板约50.2MiB、中继8.6MiB、Agent25.3MiB，只是点测。
- 更广泛的注册提交后中继失败导致令牌消费而凭据未交付，跨服务原子补偿仍未实现；本轮设备冲突根因与恢复已关闭，不等于所有注册故障恢复闭环。真实主机未再次删除/重建验收，重绑保护分支为原生回归；干净Windows全新安装/真实卸载/已安装桌面客户端升级未执行。
- 详情 docs/acceptance/2026-11-06-windows-agent-rejoin.md，证据build/windows-rejoin。所有本轮产物仍在项目目录。

## 2026-11-06 远程桌面高帧率/全屏/文件互传进行中（未提交未发布）

- 用户新需求：稳定60–120fps、最低可行延迟、原生全屏、文件复制粘贴/上传下载、可靠键鼠；保持面板风格和跨模块一致性。任务尚未完成，不能只交性能参数或UI按钮。
- 当前生产/本机Agent仍r307，基线文档见Windows重接入验收。当前物理AMD显示器1920×1080@60Hz；不能用重复帧报120真实帧。
- 未提交候选已修改 internal/rfbserver/server.go/screen_windows.go/desktop_windows.go：连续更新+Fence三帧有界在途；取消唤醒读线程防控制队列满导致退出挂死；断线释放键鼠；编码4并发全局准入、256行条带和RGBA复用；按真实显示刷新率30–120调度，默认60；使用Timer绝对下一捕获时点避免ticker抖动减半帧率。
- 同机基准1080p全动态编码38.508611ms/8.56MB分配 →11.217889ms/0.630MB，4路JPEG编码；不是60fps生产证明。小区域约0.299→0.286ms。原始日志build/desktop-performance。新performance_test.go/continuous_test.go包含基准、原生协议三帧阻塞及ACK恢复、关闭队列释放、键鼠释放、独立JPEG条带顺序解码回归，定向3遍通过。
- 前端未提交：RemoteDesktopPage修正全屏样式误把悬浮条拉到满屏；全屏只跟踪自身且处理Promise失败，WebView2已有原生窗口全屏回调可复用；新增懒加载原文件管理器传输入口，隐藏时维持传输；粘贴本地文件进入该主机的待上传列表，用户选目录后上传；RDP同样捕获文件粘贴；FileManager原样式新增clipboardFiles可选props与非编辑区文件paste事件。typecheck/文案检查通过，尚未浏览器验证候选。
- 尚需继续：Windows原生文件剪贴板CF_HDROP双向（不能把现在的传输入口冒充Explorer原生互拷）、VNC文本CtrlV的时序/键鼠全面验证、真实FPS与输入到画面延迟/资源占用实测、原生全屏/传输Hash/取消/重连与跨模块回归、提交Gitee、r308或下一个可用号生产部署及WindowsAgent升级（需用户OS UAC）。没有发布或升级候选。
- 建议原生文件剪贴板走已有认证files WebSocket新增clipboard.read/write，保留allowed-roots和审计；Windows服务session0不能直接碰用户剪贴板，可复用desktop-helper的SYSTEM控制台session启动/一次性token本机IPC，增加受限clipboard模式。不要把任意文件读取塞进RFB文本通道或修改noVNC vendor。RFB标准files格式仍预留未定义，不能假称兼容。
- 涉及文件：internal/agentclient/operations.go的file与brokerServes、protocol.FileRequest已有Paths；agenttunnel/browser.go已审计file操作，新增动作要明确记录。desktop_builtin_windows.go的spawnDesktopHelper/RunDesktopHelper可加显式mode；rfbserver gdiScreen/followScreen可加FilesClipboard接口。UI沿用现有FileManager capabilities与requestFile。
- 已查官方RFB扩展规范及微软DesktopDuplication（GPU后续备选）；最终若引用外部事实需链接对应官方源。仅编码优化不承诺公网/高动作负载稳定P95。

### 远程桌面候选进展（仍未发布）

- 原生文件剪贴板现在已有候选实现：Agent files通道clipboard.read/write，Windows helper显式--clipboard-files模式、一次性token与10秒/64KiB IPC；文件路径始终在Agent allowed-roots内校验，最多64项/48KiB路径；文件内容仍走原上传下载通道。Linux明确不支持，不假装native。file audit新增明确操作名。
- rfbserver/file_clipboard_windows.go 使用CF_HDROP与宽字符串，文本写剪贴板修复为隐藏message-only窗口owner；TestNativeClipboardInIsolatedWindowStation实跑通过（独立子进程/窗口站，不读取不修改用户真实剪贴板），覆盖原生文件列表及中文文本。
- FileManager的desktopClipboard参数仅桌面入口开启；可复制选择文件到远程系统剪贴板、读取远程Explorer复制的文件列表并下载，本地文件粘贴上传全部成功后写入远程文件剪贴板。若只部分上传成功不把未完成项复制成成功；仍需生产Hash/实际Explorer粘贴验证。
- 原生客户端新增saveCopy桥接，只能复制同窗口同面板已完成下载的文件ID；不是JS给任意路径。完成文件记录上限128，过滤目录/符号链接/不存在文件；boot capabilities.clipboardFiles令旧客户端不显示无效按钮。新增CF_HDROP编码与窗口/面板隔离测试；desktop全测试通过。desktop全vet失败于既有unsafe.Pointer告警，新增file_clipboard.go没有告警；不能报desktop全vet通过。
- VNC新增显示每秒完成绘图更新统计（多JPEG条带一帧只计一次，不以rAF冒充流帧率），无额外health轮询；测试覆盖只计完整绘图及忽略resize。懒加载的文件管理器通过PageBarSlotContext强制内联工具条，避免污染原桌面页标题栏。
- 当前候选测试：frontend原91文件372先通过，新增VNC统计测试后需重跑全量（预期373）；后端rfbserver/agentclient/agenttunnel全包通过，Agent/root目标包vet通过；desktop全测试通过。完整原生WebView2/生产/实际FPS尚未执行，不可标全需求完成。

## 2026-11-06 r308 已部署（按用户要求先上线）

- 源提交 aceb549c73694fed86d1c8b19afddaba9402384d 已推送Gitee；完整发布包SHA256 a29d5e33136bf33aa2ace13ea418b3307e115124378408b522f8cf7fe3bd9b29。实际生产切换v1.1.0-aceb549c-r308，/health、/ready、认证/runtime的版本/提交/schema28一致，前端hash7a2dcadb2bad58c033a846fcc1b21d91504fe13727865949f16d427129f25566一致。
- 用户已手动允许UAC；本机Windows Agent通过离线已校验包升级r307→r308，保留host-b2631f0d身份和配置，原程序及受保护配置备份留存；12秒连续Running后，生产后续心跳读回r308、online、relayOnline和desktopReady=true。发布脚本也发起Agent升级，最终以运行二进制和实际心跳为准，不把任务accepted当升级完成。
- 桌面签名更新入口实际2.0.308，SHA256 6affb497c1c8488bfabbe1a8b557f30b4576f0af80e1b6474d290f7d6eb26e8a。已安装原生客户端是否已更新仍未验证；exe VersionInfo.ProductVersion固定2.0.0，不能据此判断真实build版本。
- 前端当前全量91文件373测试通过；本轮root后端相关包及desktop测试此前通过。desktop全vet的既有unsafe.Pointer告警仍存在，不能写全量vet通过。
- 真实生产20次loopback health点测P50=2.117ms、P95=2.452ms，panel cgroup54,579,200字节、relay9,531,392字节；本机Agent工作集26,042,368字节，PID25804运行。只是部署后健康/空闲资源点测，不是视频负载或60–120FPS证明。
- 本次仅完成上线及运行检查。真实60–120fps、输入到画面延迟、全屏与完整文件互拷/Hash/取消/恢复场景尚未完成生产验收。此前时间标记测量因专用窗口不可见而无有效样本，不能把0或空结果写为性能结论。
- 证据build/desktop-performance/deploy.log、agent-deploy-result.json、deployment-check.json、deployment-performance.json、frontend-tests-final.log。独立中继仍r307；此次未改relay源码，未无故重启中继。

## 2026-11-06 安全中心逐功能只读审查

- 审查范围34个Security Center API路由、46种批量动作、29组功能。生产r308：Chrome8页签可切换、0页面JS异常，HTML报告实际导出；Windows与web03加固两项新只读扫描成功。不得把页面打开、报告读取或任务accepted称为危险写入功能已验收。
- 确认Windows报告8项问题/3高危，但统一主机总览仍正常100分0事件：CollectWindows只存报告，不Record统一事件。隔离Go overlay复现该遗漏、修复后问题不消失仍成功、复查错误被忽略、报告保存失败被吞、第三方AV仅注册名即通过，共5个探针。探针PASS表示缺陷复现，不是修复通过。未修改产品代码或UI。
- 生产只输入未提交备注复现EventDrawer A草稿带入B；未提交状态/备注。异步晚响应回切为源码风险，未生产写入复现。Windows全部修复确认文案承诺开防火墙，但后端明确安全排除；不可直接移除断网保护来对齐文案。
- web01初轮precheck/resources各500，后续复查均200(1018ms/3840ms)：属于已发生的间歇性故障，根因未定，不应继续报告持续不可用或将恢复等同修复。web03预检17.859秒为单样本，不是P95。4台Linux均无ClamAV/fail2ban/Trivy；不等于内置guard或容器配置检查不可用。
- 完整internal/api测试通过；internal/security两项失败仍未解决。Guard测试已有fake sshd，不能误写缺mock；Windows/Git Bash PATH/路径待排查。Webshell部分恶意fixture被本地AV删除，剩余fixture也空ROOT，不能全部归因AV，不得关闭杀毒来通过测试。
- 排除一个错误猜测：生产release.Version实际包含+fingerprint，与已更新Agent一致。不要把“release不带fingerprint导致升级必超时”写成已确认缺陷。旧defect-probes.log保留失败假设，确认依据是defect-probes-confirmed.log。
- Go overlay不修改仓库测试；PowerShell需把-overlay=...json完整引用，避免参数被拆断。后续TEMP/TMP/GOTMPDIR均用项目build/tmp；报告/证据均在项目目录。未执行防火墙、策略、补丁、安装卸载、杀进程、隔离删除、Windows修复与外部通知。
- 报告docs/reviews/2026-11-06-security-center-review.md；HTML build/reports/security-center-review-20261106.html。12项缺陷/运行缺口/性能观察分开标证据，1440/390无文档横向溢出、筛选可用。原始build/security-review-20261106/live-api.json含敏感主机安全信息，仅本地留存，不公开上传。

## 2026-11-06 安全中心修复候选（尚未部署）

- S01–S09候选已补Windows统一事件、验证修复结果、持久化错误、WSC健康与未知覆盖、Webshell空格/截断和事件抽屉隔离。预检合并并发/15秒快照、单次6秒元数据读取；只读丢连接只重试1次，写入不重试。API区分连接/超时/结果不完整并记录request_id。
- Windows爆破日志修复后不会消失，不能单纯按历史次数判封禁失败；改为核验ActiveStore中的启用入站阻断规则与目标IP，且三个防火墙profile均启用。未真实封禁来源。
- web02真实ClamAV/fail2ban安装失败：Alibaba Linux4用了EPEL9，分别缺OpenSSL3.4符号和Python3.9 ABI。不能替换系统库强装。候选安装器对alinux4排除EPEL并禁止为未知发行版猜测EPEL ABI，保留原发行版源。web03仍在安装验证中。面板主机仅约506MB可用，不运行重型AV扫描。
- 本条是候选记录，不代表12项生产关闭；后续部署和真实验收见docs/acceptance/2026-11-06-security-center-repair.md。历史web01两次500无底层日志，不把诊断/恢复补强冒充已证明历史根因。

### 安全中心追加修复候选（r309后）

- 真实安装验证进一步发现ClamAV失败结果仍可能展示“未发现恶意文件”、Trivy子命令失败被管道掩盖，以及镜像未复扫就关闭旧CVE。新增扫描完成标记、病毒库就绪状态、Trivy有界执行/截断/错误状态，保留未验证旧CVE；全部新增失败分支有回归。
- ClamAV更新原来引用未定义$L，改用hostlimit的$SPL；包管理器仅限制下载超时/重试，不对RPM事务硬超时杀进程。Web03安装网络等待超过10分钟后停止本次重试壳，仅对已核验会话中的dnf发送SIGINT；最后会话无进程、done=143，无SIGKILL。不能把部分安装的clamav二进制称为病毒库和查杀可用。
- Web03 Aliyun镜像空响应；官方Rocky HTTPS元数据有实际200/校验成功，2个.repo中对应URL改为官方HTTPS，原件保存在/var/lib/server-panel/security/repo-repair-r309-2。首次验证失败时已原样回滚。源联通仍有间歇超时，未证明组件完整安装。
- Windows实际r309重扫成功，总览risk/49分/7事件；Webshell7文件完整完成，备注与延迟响应隔离通过，1440/390无文档溢出。未知探针模拟分支显示不完整，防火墙批修排除提示与Trivy列实测通过。r309历史证据build/security-repair-20261106/production.json/windows-ui.json。
- 本机Gitee直连SChannel/OpenSSL均握手失败，经已有生产SSH仅监听本机127.0.0.1:18088的SOCKS转发后HTTPS推送成功，TLS验证未关闭；任务结束关闭该临时SSH会话。Windows写入shell文件会产生CRLF，API提交前规范为LF；Playwright导航用domcontentloaded，不以全部资源load超时判断登录失败。

### 组件虚拟RPM名称实证与修复

- web03实际已有clamav、clamav-freshclam 1.4.6；rpm -q clamav-update报告未安装，但rpm -q --whatprovides clamav-update正确返回clamav-freshclam。原安装器以包名验证虚拟Provides，导致原本已经满足的依赖仍进入EPEL回退。已通过可复现失败测试锁定，改为--whatprovides；不通过替换系统库绕过ABI冲突。
- freshclam --help实际不提供connect/receive-timeout CLI参数，不应臆造参数；签名更新改为hostlimit范围内timeout180（仅更新下载，不对RPM安装事务硬杀），扫描前更新同样有界。r310已经上线扫描失败/病毒库状态UI；此次补丁仍需后续发布。
- 浏览器验收ClamAV位于主机详情“安全组件”，Trivy位于“入侵防护”；不能停留默认“扫描与记录”就断言目标卡片丢失。Trivy状态span含分隔符和时间，不能用整段exact文字定位。模拟报告先于真实tools加载时，要等待tools状态到达再断言病毒库警告。

## 2026-11-06 安全中心 r311 最终交付

- 运行版本v1.1.0-440b2707-r311，源码440b27079e7249db00bfd29e6b15115f5404291e已推送Gitee；schema28，前端400db5bb141919a4468526502e4dab69d67aaee1377ee28762cd2223b0e5adbe与不可变清单一致。源码发布后文档补充不重建生产。
- 最新Windows扫描a97debbf-2b2f-46b0-b15e-778f8a621862、Webshell扫描af7e6a31-211a-462c-a946-1fa74ab20dfe真实成功；Windows总览risk/49分/7事件（2高危）。不是执行了Windows加固。事件草稿、模拟晚响应、未知覆盖、ClamAV失败不绿色、Trivy失败不声称完成均经真实生产页面验证；受控状态请求拦截，不写生产事件状态。1440/390无文档溢出、0 JS页面异常。
- web03 ClamAV1.4.6与fail2ban安装任务均done，但clamavReady=false、fail2banActive=false、fail2banPanel=false、Trivy=false。必须区分程序安装、病毒库就绪、服务运行、策略启用，不将可选能力全部标可用。r311签名更新受180秒限制，本轮安装约193秒结束，没有重现虚拟包回退循环。
- ClamAV公开daily.cvd探测403，原生签名下载未完成；Trivy官方v0.76.2元数据与SHA已取得，但web03从release-assets.githubusercontent.com下载TLS握手失败，备用SSH代理路径连接也超时。校验前未安装任何二进制，下载临时目录由脚本清理；不关闭TLS验证/不改用来源不明镜像。相关环境缺口保留。
- web01旧500时段日志证实restricted Docker broker于04:50:16UTC重启，与resources500同秒，支持升级窗口关联；原请求底层错误缺失，不能写成唯一根因已证明。CentOS7 journalctl旧版本不接受UTC后缀，使用TZ=UTC配合不带后缀的--since/--until。恢复/错误分类与诊断已补强，保留观察项。
- 后端security/api/cmd/panel全量通过，相关vet通过；前端91文件373/typecheck/文案门禁通过。9类Webshell签名经stdin原生grep全覆盖，Trivy真实shell失败worker测试和虚拟RPM提供者红绿回归通过。未生产执行防火墙/SSH/加固、文件清除/进程终止，不以隔离回归冒充这些动作实测。
- 当前签名桌面更新包2.0.311已发布；已安装客户端是否更新未验证，旧客户端需要更新才能获得嵌入UI修复。Windows Agent代码指纹未变，无需再次要求UAC。独立中继未变更。
- 最后健康资源点测panel54,886,400字节/8任务，health20样本仅为点测；预检web03首次6.531秒（6秒缓存查询上限），缓存78/61ms。不能宣称稳定P95或全盘扫描性能。
- 记录docs/acceptance/2026-11-06-security-center-repair.md，HTML build/reports/security-center-repair-20261106.html，15行逐项证据与边界；HTML1440/390和筛选验证通过。构建临时目录、报告、npm缓存均在项目目录。一次缓存mv被Windows临时拒绝，经校验绝对路径后PowerShell Move-Item成功复用已构建内容，未关闭杀毒。

## 2026-11-07 生产迁移进行中（尚未切换）

- 用户授权将旧生产192.0.2.30整体迁往华为云203.0.113.10，保留数据库、所有项目持久数据/依赖、连接配置；新环境完整验收后才允许旧机关机。旧生产目前r311，仍正常运行，未进入最终停写或关机。
- 旧机含PostgreSQL16.4、Prometheus2.53.2、guacd1.5.5三个Docker容器，独立r307中继、Agent/brokers、K3s1.36.5及1.4GB监控PVC。除数据库外需迁移凭据加密密钥、信任CA、录屏、备份、部署目录、Agent安装备份及K3s状态和卷。
- 旧机/root/panel-migration-20261107已有27MB preflight-database.dump、database-globals.sql、Docker固定镜像归档319MB、K3s镜像归档194MB。在线初备不替代最终停写备份。迁移脚本与非公开证据位于项目build/migration-20261107，不将密钥/数据库归档提交仓库。
- 用户先前新机Debian11随后两次重装；最新明确改为Ubuntu24.04（IP不变）。先前新机文件/依赖准备全部作废，必须重查。旧机prestage后台复制因重装Broken pipe已结束，不得误认为迁移完成。
- 2026-11-07本轮Ubuntu重装后root密码认证本机直连与旧机转连均被拒绝；已向用户请求确认root密码及SSH登录策略，未重复猜密码。新机端口22可达，旧机三服务active。
- 重装会变更SSH主机密钥，必须在确认实际新机身份后更新迁移专用known_hosts，保留StrictHostKeyChecking=yes。曾因Python repr经shell printf添加了错误authorized_keys换行；已定位，此后改SFTP直接写真实换行。新系统重装后需重新授权临时迁移公钥。
- 旧机出站带宽有限，rsync用压缩并从已传文件续传；数据复制任务必须检查实际退出码，不能因最后echo成功覆盖rsync失败。必须先完成新机恢复与逐表内容哈希、文件哈希、Agent重连、真实登录、K3s/PVC、性能验收，再停旧机；不要在新机未就绪时改远端Agent。

### Ubuntu24.04 迁移恢复准备（仍未切换）

- root登录已由用户确认恢复，实际核验Ubuntu24.04.4/x86_64，IP203.0.113.10；重装后的新SSH主机密钥已重新核验并固定在迁移专用known_hosts。临时迁移密钥只在忽略的build目录和旧机root私有位置，迁移收尾需撤除旧机临时授权/转发，不提交任何凭据。
- 新机原生Docker29.1.3/Nginx1.24/Compose2.40.3就绪；PostgreSQL16.4、Prometheus2.53.2、guacd1.5.5三个镜像均经现有K3s配置中的Daocloud镜像源下载，严格核对与旧机原始镜像ID相同，TLS验证始终开启。避免重复传319MB镜像档案。
- 27MB初备SHA05b15797098308b5a07e193a7c985f5b313267c7e405aa65044e2a1dfde1c93f已在新PostgreSQL真实恢复，134张业务表。此为恢复流程预检，不是最终停写一致性证明。新面板服务尚未启动，避免两个控制面同时执行任务。
- K3s8个原始镜像均按旧机不可变manifest digest取得，重建导入包SHA2a278adb95f46203b7b6bff5a8e54ccb1e5a8d56a6211f39545f0bc992045827。保留旧节点名vm-0-9-opencloudos以匹配PVC节点亲和性，后续新节点地址172.31.0.98；尚未恢复启动集群。
- 新机增加2GB持久swap且swappiness10，仅作为2GB小规格主机的内存峰值保护，需在最终性能验收查看真实内存/换页，不以安装完成代替稳定性证明。
- 五台原主机已全部在线。四台远端迁移脚本已stage但未执行/未改地址；等新机/ready的status=ready且commit440b2707才换IP并重启，保留原hostId/agentId/凭据/受保护配置备份。注意/health status是ok，而/ready是ready；已修正脚本并对四台重新stage成功。
- 临时SSH循环的坑：while read遍历文件时，内嵌SSH默认会吞掉余下stdin，必须对该SSH显式</dev/null。首次历史备份循环只处理1项的日志不能算通过；已修正，逐目录增量复制继续中，最终以677文件哈希核对为准。
- Ubuntu原有用户组GID与旧机冲突，不可循环find/chgrp造成二次映射；新配置脚本一次读取每个文件原uid/gid后原子映射到新账号。仅在所有数字ID复制/校验结束后执行一次。
- 尚待：全部持久文件/历史备份与PVC复制、最终停写/逻辑全备、逐表哈希/序列、文件清单一致、证书签发/新地址配置、K3s恢复、所有Agent实际重连、浏览器/功能/性能验收、桌面保存地址切换、旧机最终关机及独立验证。不要提前执行final-snapshot.sh或启动远端watcher。

### 用户缩减范围：旧机K3s不迁移（优先于上述K3s计划）

- 用户2026-11-07明确要求“旧主机的k3s不用迁移了 其他数据完整迁移”。现排除旧机K3s二进制/服务/CA节点配置、集群状态、本地监控PVC。面板PostgreSQL中的历史集群记录和其它远端集群管理数据仍完整保留；旧机Slave_k3s应注明未迁移，不能伪报新机集群在线。
- 更新prestage、final-snapshot、new-final-restore、file-manifest和浏览器验收范围，移除所有旧机K3s/PVC恢复要求。新机已删除本任务预放的K3s文件和临时镜像namespace引用，k3s未启动/未启用，旧机原集群未改变。
- 为避免中断正在传输的备份，停止旧prestage父循环但保留当前/var/lib/server-panel的rsync子进程3369522；resume-without-k3s.sh等待该精确进程完成后，继续无K3s的新prestage清单。不能误启动原带PVC的prestage循环。
- Agent安装历史169目录/677文件增量复制已实际结束（INSTALLER_HISTORY_COMPLETE），正在做677文件SHA256完整校验；不可仅据循环结束即宣布字节一致。初备逐表SHA256脚本已在新库实跑134表成功，正式校验仍需最终停写快照。
- 12:54 SGT给用户预计剩余30–45分钟，正式停写约5–10分钟；该时间是带宽估算，不能代替验收门禁或超时便关闭旧机。

## 2026-11-07 生产迁移最终交付（当前生产基线）

- 新生产已切换到 **http://203.0.113.10:8080**，Ubuntu24.04.4 LTS/x86_64，主机panel-host；业务仍v1.1.0-440b2707-r311、schema28、前端400db5bb141919a4468526502e4dab69d67aaee1377ee28762cd2223b0e5adbe。业务代码/UI未重写。以后运维使用新IP；旧192.0.2.30已执行systemctl poweroff，旧22/8080从本机和新机均不可达，不能继续使用旧部署脚本默认地址。
- 最终停写快照134业务表/776046行；新机恢复后逐表行数与内容SHA256、全schema dump、序列值均与旧机完全一致。业务运行后的正常监控/登录新增及明确地址迁移字段不与冻结快照混比。
- 2348项文件清单、2077核心文件/2730508292字节全部一致（0缺失/差异/多余），677个Agent历史文件另行全部SHA256通过。项目历史日志22文件逐个校验，相关journald和Nginx历史压缩档案也已完整保留。
- 保留原加密密钥和其它环境值，只有两个Relay URL环境项改为新IP；UID/GID已按新Ubuntu同名用户一次映射，2348项归属验证0错误。三个容器镜像/环境/命令/挂载/权限/健康检查/重启策略逐项一致。原生Docker29.1.3、Nginx1.24、Compose2.40.3为Ubuntu适配版本。
- 按用户最终范围排除旧机K3s及PVC，新机未安装/启用旧k3s；数据库中旧集群历史条目标为“旧机，未迁移”，其它远端集群数据保留。不得把排除项写成迁移通过。
- 新IP中继使用原CA签发新SAN证书，无关闭TLS校验；临时强制新机自身Agent走RelayOnly，实际root命令成功、认证失败0且收发计数前进，随后已恢复原传输配置。全部5台Agent新IP在线、远程命令成功。
- Chrome真实登录、13页面、1440/390无溢出、0 JS/HTTP500；旧机关机后再次真实文件上传/读取/下载内容一致并清理，Windows真实1920×1080画面约1.7秒连接、持续10秒后正常断开。此项不是60–120FPS长期性能承诺。
- 新机已真实重启一次，bootid由0b3237b3-dca7-467d-9fdd-1ab053044fb6变为8af13627-8422-439e-b252-b477aee3736b；面板、中继、Agent/brokers、3容器、全部项目路径监听/定时器自启正常，5Agent自动重连，failed units=0。
- 桌面客户端实际2.0.311，保存新IP并实读新登录页（网关localhost20005，保留原面板ID以保留本地状态关联）。完整账号登录由Chrome完成；不伪称已代填桌面客户端密码。Windows窗口WGC截图超时/点击几何不可用，停止UI输入后通过受保护配置切换并仅重启本任务新开的客户端；未修改产品UI代码。
- 性能20串行loopback health：中位1.19ms/最大5.90ms，服务cgroup约115MiB（不等同RSS），主机可用内存约1.1GiB、swap0、磁盘约27GB；仅点测非长时容量压测。
- 新机/root/panel-migration-20261107（root私有）保留final-database.dump、final-cluster.sql、configuration-secrets.tar.gz、prometheus-data.tar.gz、全部校验清单与报告、历史日志档案；含秘密不提交Git。对外URL/自动运维链接改新IP，旧公网地理缓存失效；业务历史记录保留。
- 临时Windows SYSTEM迁移任务已删除，主机配置备份保留；旧机临时转移私钥在关机前删除。新机root密码登录已实测，随后仅撤销本次临时授权公钥，并删除本地build中的migration_key。没有留下临时SOCKS代理；未来SSH凭据由用户在本对话提供，不写入此文档。remote.py new已支持临时MIGRATION_PASSWORD环境变量。
- 验收报告docs/acceptance/2026-11-07-production-migration.md，HTML build/reports/migration-acceptance-20261107.html，已验1440/390布局；原始证据build/migration-20261107。不是把历史未解决功能缺口全部标记修复。

### 本轮迁移工具坑（后续不要重踩）

- systemd Type=simple的start完成并不保证socket已监听；新Relay首次立即curl曾connection refused，稍后两个地址均正常。已补有限重试，不能直接归因云公网IP回环不支持。
- 旧版release在旧机已被裁剪部分安装脚本；本地原包预置虽SHA256SUMS相同，仍多21项文件。只删除新机本次预置且旧机不存在的精确路径，重新实际生成文件清单后才通过。不能用包清单通过替代现场文件全集比较。
- 本地默认终端一次CreateProcess系统找不到路径；工作区与SSH程序均存在，改用显式C:/Windows/System32/WindowsPowerShell/v1.0/powershell.exe及绝对workdir恢复，不当作生产故障。
- 重新安装/启动客户端前应先检查其现有窗口和配置时间；本轮客户端配置在13:20:21旧进程退出保存后已为空，本任务13:21:40才重新打开，不能无证据归因为本次迁移丢失面板配置。所有配置切换前均保留项目内备份。

## 2026-12-31 AI 助手与 MCP 调度审查

- 本地报告和对照日志在 build/ai-flow-review/index.html，补丁在同目录 change.diff，基准提交 c8a05d1a。构建目录被 Git 忽略，清理前另存需要的证据。全库扫描 5,026 个源码、配置和测试文件，31 份契约共 1,059 条路由，未发现方法与路径完全相同的定义。深入审阅集中在 AI、主机执行、MCP 和桌面续跑。接口定义数量和 SSE 进度事件数都不能代表真实执行次数。
- 复现时模型每轮更换 call ID，旧调度仍一直执行。现在原生和 JSON 路径共用当前回答最近 6 轮的请求与结果指纹，相同证据第二次提醒，再请求已停滞的操作则转一次总结。对单次检查的动态采样和无进展任务另设限制。有效变化、编辑后重新验证、用户插话和明确连续采样要放行。待办文案、空搜索、耗时、随机审计 ID 和 usedAt 不应掩盖重复证据。仅比较时忽略噪声，真实回执和审计保留。改参数或超出窗口的重复仍可能发生。
- 同批只合并白名单中的相同内置读取，保留每个模型调用 ID 的回执，真实执行和卡片各记一次。命令、写入、审批及外部或个人 MCP 业务请求不共享结果。切换工作区或变更后重新划分读取批次。依赖待审批变更的测试、构建和回读要等审批通过。审批计划绑定原工作区。
- 工作区查询用一次 JOIN，按用户、会话、主机和最长目录边界匹配。面板选择优先。没有显式选择时，识别到新的常见 Linux 项目绝对路径要先打开，失败不能沿用旧目录。注意 /srv/shop新版、引号包裹的空格路径和紧跟冒号的路径。路径猜测只覆盖部分根目录，歧义时用界面选定项目。ws_open 成功后同批读写可立即使用实际返回的工作区。只有需要文件数及容量时才传 inventory:true。
- 普通主机检查优先 host_diagnose，专项走对应工具。代码开发不预采集无关指标。只采信在线且时间有效的 Agent 心跳。即时 Snapshot 不写历史和触发告警，保留定时采集。后台任务等待用一次有界远端脚本，仍占用一个连接。按需加载外部或个人工具目录，执行和提交审批时重新检查权限。
- 无 Mcp-Session-Id 也需复用初始化。HTTP 按服务配置复用 5 分钟，并发合并握手，独立取消等待，共用初始化最多 20 秒。普通 tools/call 收到 404 禁止自动重放。遇到过期会话只允许目录从第一页重建一次。HTTP 和桌面 stdio 都要检查重复游标和重名工具。目录并发最多 4 路，隔离用户、角色和配置，避免旧请求覆盖新配置。
- 排查按 requestId 串联 tool_read_merged、tool_repeat_warning 和 tool_repeat_stopped，分别计数模型请求、initialize、tools/list 与 tools/call。桌面自动接续要检查令牌和操作内容，已拒绝或失败的操作不得再次自动弹窗，切换会话、主机或事件流失败时停止续跑。前端重连沿用原请求 ID，未发现 rounds_exhausted 自动重发。
- 隔离回放中，同一主机重复查询由 9 次模型请求、8 次 MCP 执行降至 4 次、2 次。8 个并发 MCP 请求只握手 1 次，业务仍执行 8 次。临时项目实际打开、读、改、测试、回读共 5 次执行，7 个调用 ID，3 次模拟模型请求。12,000 文件列表单次样本 293.54 ms、46,208 字节。65 项工具筛选由 66 次取目录和 4,290 次查状态降至 1 次和 65 次。样本不代表生产延时。
- 本机验收用 go test -p 4 ./... -count=1 -timeout 6m、go vet ./...、go run ./cmd/contractgate、go run ./cmd/v8onlygate，182 个含测试包通过，另有 18 个无测试文件。7 包关键用例通过 -race。desktop 目录 go test -count=1 . 和 go vet -unsafeptr=false . 通过。frontend 类型、Lint、337 文件共 1,218 项测试、构建和体积预算通过。入口 179/195 KB，中文 492/520 KB，英文 495/520 KB。Chrome 离线回放 6 组真实 Hook 与模拟 SSE、WebView 操作。
- Windows 验收时将 Git 的 usr/bin 和 bin 依次放在临时 PATH 前部，避免误用系统同名命令。PSModulePath 使用机器级路径。Git Bash 不支持 Linux 的 ps -o pgid，term_test.go 仅在 Windows 模拟该查询，未修改 Linux 终端脚本。大目录用例需 IDE_FILES_BASH=1 单跑。Windows ConPTY 关闭时须持续排空输出，进程仅等待一次。另 5 个依赖环境的主机工具用例未在本机执行。Linux amd64 的面板、Agent 和主模块测试代码通过交叉编译。未在 Linux 运行全量测试，未做真实主机或计费模型验证、生产压测或部署。

## 2026-12-31 r551 发布前补充

- 工作流创建时间必须统一 UTC 并保留九位小数。可变精度的 RFC3339Nano 直接按字符串排序会把 .1Z 排到 .1001Z 后面，同一时刻还需可排序的 ID。审批与占用步骤均校验版本和最新计划，不能重放已占用的操作。工作流关闭仅改变流程状态，已执行的资源变更不会自动恢复。
- 工作流栏按当前会话只读最新一条，用工具完成事件刷新。接口增加 limit 后须更新 internal/aitools/query_params_gen.go。数据库备份仅管理员可用，验收要匹配回执中的主机、库名、引擎、ID 和摘要。验收停止服务时 failed 和 unknown 都不能当作 inactive。
- scripts/ci.sh 仅在工作树干净时写入 build/ci-pass。存在与版本无关的本地资料时，在同一提交的独立工作树做完整验收。发布脚本末尾有部署操作，要求先推送时分开构建和部署，检查远端主分支及自动部署状态后再切换服务器。
