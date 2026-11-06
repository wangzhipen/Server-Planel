# 安全中心逐功能审查（2026-11-06）

结论：安全中心并非每项都完整可用。存在Windows风险汇总遗漏、修复误报成功、报告持久化错误被忽略、杀毒状态误判和跨事件备注残留等问题；若干能力因依赖未安装尚不可用。此次完成代码审查、读取验证与两项只读扫描，不等同所有改变主机状态的功能都已生产验收。

## 范围与证据

生产基线r308（aceb549c），5台主机。首轮82次GET有2次500，后续同接口恢复200。8个页签真实切换、HTML报告真实下载、0页面JS异常。Windows/系统加固两项新扫描到达success。5个内存数据库/模拟主机探针成功复现缺陷；这些PASS表示缺陷复现成立，不是产品修复通过。全量internal/api测试通过，internal/security仍有2个失败，不能报告全绿。

源码入口：34个Security Center路由，46种批量动作。前端security-center-page及各security-*子模块，后端internal/api/security*与internal/security。

未修改产品代码、UI或安全策略；新增只读扫描报告和任务记录，登录/登出产生审计记录。没有执行安装卸载、补丁、防火墙/SSH/加固下发、封禁、进程终止、文件处置或Windows修复。

## 缺口清单

|编号|优先级|问题|证据|
|---|---|---|---|
|S01|P1|Windows 风险未进入统一事件、评分及待修复链路|生产复现 + 隔离复现|
|S02|P1|Windows 修复成功判定不可靠|隔离复现|
|S03|P2|Windows 报告保存失败被吞掉|隔离复现|
|S04|P1|第三方杀毒软件存在保护状态误判|隔离复现 + 源码确认|
|S05|P2|Windows 部分探针失败没有覆盖率说明|源码确认|
|S06|P2|Webshell 对含空格的网站目录处理错误|源码确认|
|S07|P2|Webshell 扫描上限与结果完整性未显式披露|源码确认|
|S08|P2|“全部一键修复”确认文案与实际范围不符|源码确认|
|S09|P2|事件处理备注跨事件残留|生产页面复现，无提交|
|S10|P2|web01 预检和资源读取出现过间歇性500|生产发生，后续恢复；根因未定|
|S11|运行缺口|部分安全能力没有安装依赖，实际不可用|生产组件清单|
|S12|性能|组件预检出现较长等待|生产采样|

### S01 Windows 风险未进入统一事件、评分及待修复链路

P1 · 生产复现 + 隔离复现

Windows 本轮检查发现8项、3项高危；总览却为正常、100分、0事件。CollectWindows只保存报告，不生成统一事件；Postures按事件评分。Windows风险因此不能完整参与统一治理。

定位：internal/security/windows.go:218；internal/security/posture.go:66

建议：先把Windows检查结果接入事件生命周期、去重与恢复关闭，再统一评分和报告。

### S02 Windows 修复成功判定不可靠

P1 · 隔离复现

模拟修复命令退出成功，但SMB1问题保持不变，仍返回“已修复1项”；复查直接报错时也返回成功。没有验证目标问题是否消失。

定位：internal/security/windows_fix.go:135

建议：分别记录执行、复查及目标项验证；复查失败或问题仍在，不得把任务标记成功。

### S03 Windows 报告保存失败被吞掉

P2 · 隔离复现

关闭内存数据库后调用CollectWindows仍返回nil错误；实际报告未落库也可被上层任务判为成功。

定位：internal/security/windows.go:234

建议：传播持久化错误，并保留可定位的任务失败原因。

### S04 第三方杀毒软件存在保护状态误判

P1 · 隔离复现 + 源码确认

仅av.products有产品名、Defender实时保护为0，就会通过第三方杀毒检查。未验证产品启用状态或有效性；当前生产未证明安装了失效第三方杀毒。

定位：internal/security/windows.go:45；internal/security/windows.go:135

建议：采集产品状态与可确认的实时保护能力；无法验证时显示未知，不应直接通过。

### S05 Windows 部分探针失败没有覆盖率说明

P2 · 源码确认

探针使用SilentlyContinue，缺失部分字段时对应防火墙、UAC、SMB等检查可能被跳过；报告没有完整的未检测清单，只有OS存在即可返回报告。不能把没有发现问题等同全部项目已检测。

定位：internal/security/windows.go:38

建议：逐项区分通过、风险、未知、不适用；总览展示覆盖率和关键探针失败。

### S06 Webshell 对含空格的网站目录处理错误

P2 · 源码确认

nginx/Apache根目录按第二列解析，find $(cat roots)再次进行未引用的单词拆分。含空格的合法站点路径会被截断或拆散，导致漏扫；本轮未在生产创建这种站点。

定位：internal/security/scans.go:49

建议：用可靠的配置路径解析与逐根目录有引用的扫描；无有效根目录时停止并报告未覆盖。

### S07 Webshell 扫描上限与结果完整性未显式披露

P2 · 源码确认

扫描只处理小于3MiB、最多50000个候选脚本，每条规则最多输出100个命中；报告无截断/跳过计数或完整性状态，note也未说明上限。这些上限有性能价值，但不应呈现为无遗漏扫描。

定位：internal/security/scans.go:59；internal/security/scans.go:83

建议：保留资源边界，增加部分完成、跳过原因与数量；按目录分批或分页继续扫描。

### S08 “全部一键修复”确认文案与实际范围不符

P2 · 源码确认

前端明确包含开启防火墙；后端all明确排除firewall以防断网。当前属于用户确认范围不准确，不能直接删除后端安全保护。

定位：frontend/src/pages/security-host-panel.tsx:88；internal/security/windows_fix.go:149

建议：准确列出将执行和需单独确认的项目；防火墙继续单独操作并确认连通性。

### S09 事件处理备注跨事件残留

P2 · 生产页面复现，无提交

在事件A输入未提交备注、关闭后打开事件B，B输入框仍出现AUDIT_UNSAVED_NOTE_A。EventDrawer状态未按事件ID重置；异步回调也缺少当前事件身份校验，存在晚响应回切风险，后者未做生产写入复现。

定位：frontend/src/pages/security-center-page.tsx:324

建议：事件ID切换重置草稿与忙状态；所有异步结果校验请求及事件身份。

### S10 web01 预检和资源读取出现过间歇性500

P2 · 生产发生，后续恢复；根因未定

首轮两个GET分别500 host service unavailable；复查预检200/1018ms，资源200/3840ms。不能列为持续不可用，也不能把恢复等同根因解决。

定位：internal/security/lifecycle.go:111；internal/security/resources.go:385

建议：关联request_id、Agent连接和执行错误；区分临时断连、权限、命令失败并提供可重试状态。

### S11 部分安全能力没有安装依赖，实际不可用

运行缺口 · 生产组件清单

4台Linux均未安装ClamAV和fail2ban，Trivy也均不存在；只有web02有Lynis，web02/web03有rkhunter。病毒扫描、fail2ban自动封禁、容器镜像漏洞扫描不能标为已启用。内置容器配置检查不依赖Trivy。

定位：internal/security/tools.go；build/security-review-20261106/live-api.json

建议：按主机用途选择安装并真实验证，监测守护服务/病毒库/源可用性；安装会消耗CPU、内存、IO和网络，不能在审查中擅自全量安装。

### S12 组件预检出现较长等待

性能 · 生产采样

首轮web03预检约17.859秒。单次串行样本，不是稳定P95；预检受主机命令、包管理器和连接耗时影响。

定位：internal/security/lifecycle.go:44

建议：保留超时，展示阶段和真实错误；合并并缓存不易变化的包信息，避免多卡片重复采集。

## 逐功能验收矩阵

|模块|能力|状态|边界/证据|
|---|---|---|---|
|待修复|风险分类、明细、AI入口、批量修复|页面/读取可用；完整性有缺陷|S01遗漏Windows；AI入口本轮未发起模型/执行；批量变更未执行。|
|主机安全总览|分组、主机状态、评分、进入主机|页面可用；Windows评分错误|S01生产复现；不能以100分判断Windows安全。|
|Windows安全|基线、威胁、账户、端口、更新检查|真实只读扫描完成|任务e47edea9-fdb2-4cf0-a8e7-43b9cebd34f7成功；8项问题、3高危。|
|Windows修复|单项及全部修复|存在缺陷；真实变更未执行|S02/S03/S04/S05/S08；模拟不代表真实修复通过。|
|SSH与登录安全|检查、报告、策略下发|读取有真实历史报告；写入未验收|策略预览/应用/新连接验证按源码审查；未改sshd。|
|防火墙与端口|检查、策略下发、连通性保护、回滚|读取有真实历史报告；写入未验收|源码有备份、验证、确认/超时回滚；未变更规则。|
|系统加固|检查、下发、回滚|新检查完成；下发/回滚未执行|web03任务4b9d3dfc-5ff6-43e4-8c20-b01ff443e8c4成功。|
|漏洞与更新|软件更新、漏洞报告、补丁与复测|读取可用；安装未执行|没有安装生产补丁或重启业务；不能认定补丁闭环通过。|
|完整性与进程|基线、变更、可疑进程、反弹Shell|报告读取；基线/处置未执行|首次建基线本身会写入；未做全量扫描或杀进程。|
|网站入侵日志|日志规则、来源与事件|读取已有报告；新攻击样本未注入|报告有数据不证明覆盖所有日志格式和轮转场景。|
|Webshell|目录扫描、报告、文件处置|存在覆盖缺陷|S06/S07；隔离/恢复/永久删除仅源码审查，未处置生产文件。|
|容器安全|危险配置与镜像漏洞|配置检查有报告；镜像CVE缺依赖|全4台Trivy未安装，不能标容器镜像漏洞扫描可用。|
|Lynis|基线扫描与建议|部分主机可用|web02已安装3.1.7并有报告；其他Linux未安装。|
|Rootkit Hunter|检测及报告|部分主机可用|web02/web03已安装1.4.6并有报告；其余未安装。|
|ClamAV|快扫、全扫、病毒库、文件处置|当前未启用|4台Linux都未安装；未真实执行扫描与隔离链路。|
|fail2ban|策略、jail、刷新、封禁、解封、服务管理|当前未启用|4台Linux未安装；不能把面板自带guard封禁与fail2ban混为一项。|
|主机防护guard|IP封禁、端口关闭、监控文件、新来源登录|配置读取；风险动作未执行|源码校验白名单/SSH保护；未封禁真实地址、关闭端口或更改监控。|
|网站防篡改|站点清单、启停、规则|配置读取；启停未执行|实际写保护、合法发布兼容和回滚未真实验收。|
|站点优化与测速|优化策略、外网测速|源码审查；未执行|优化改变配置，测速消耗公网带宽；没有运行。|
|资源监控|CPU/内存/进程与IO采样|多数读取正常；web01曾失败后恢复|S10/S12；点测不能证明长期采集稳定性。|
|安全事件|列表、筛选、分页、详情、备注|读取可用；备注隔离有缺陷|S09生产页面复现；处理/忽略/重开和批处理未提交。|
|安全报告|7日报告、摘要、HTML导出|导出真实完成；内容完整性不足|导出security-report-export.html；S01影响Windows风险汇总；自动发送未触发。|
|策略管理|SSH/防火墙/加固版本与预览|3类策略读取；保存/下发未执行|版本冲突、应用和回滚有源码/既有回归覆盖，不是本轮生产变更验收。|
|组件管理|状态、预检、安装/升级/修复/卸载|状态读取；生命周期未执行|依赖缺口S11；没有为验收而安装/卸载真实防护组件。|
|Agent版本管理|版本、升级任务、结果|版本读取正常；升级未执行|web01/web02/web03仍r300，Windows与panel r308；不把accepted任务当升级成功。|
|白名单|IP/网段/规则/路径/Hash及主机范围|读取正常；增删未执行|源码检查范围及校验；未降低生产防护或放行风险文件。|
|防护设置|自动扫描时间、范围、自动封禁、周报|读取正常；保存/定时触发未执行|当前自动扫描开启、03:00、周报开启；配置存在不等于实际通知送达。|
|权限与审计|认证、管理员权限、危险动作记录|匿名401实测；源码鉴权存在|未使用独立非管理员账号做全接口撤权矩阵；不能宣称完整RBAC验收。|
|布局与错误|8页签、窄屏、JS错误|限定范围通过|Chrome8页签均切换；0页面JS异常；390宽文档无横向溢出；未逐个展开全部危险弹窗。|

## 测试失败与性能边界

- TestGuardHelperBuildsRules：伪造sshd仍未被脚本正确识别，助手按保护逻辑拒绝关端口。测试包含fake sshd，不应误写“缺少mock”。Windows/Git Bash PATH分隔符兼容性待定位。
- TestWebshellScanFindsBackdoorsNotNormalCode：本地杀毒移除了部分恶意样本；剩余fixture也返回ROOT空/FILES0，脚本环境与路径待排查。不能全部归因杀毒，也不能由此断言生产该功能全坏。
- web01首次precheck/resources 500；复查分别200、1018ms/3840ms。web03首次预检17.859秒。未开展压测、全盘扫描或并发安装；不是P95或容量承诺。
- 优先顺序：S01/S02/S04 → S03/S05/S08/S09 → S06/S07 → 追踪S10并处理S12 → 按需补依赖S11，再安排隔离写入验收。

## API清单

|名称|方法|路径|
|---|---|---|
|security.overview|GET|/api/v8/security/overview|
|security.periodReport|GET|/api/v8/security/report|
|security.events|GET|/api/v8/security/events|
|security.event|GET|/api/v8/security/events/{eventId}|
|security.eventStatus|POST|/api/v8/security/events/{eventId}/status|
|security.whitelist|GET|/api/v8/security/whitelist|
|security.whitelistAdd|POST|/api/v8/security/whitelist|
|security.whitelistDelete|DELETE|/api/v8/security/whitelist/{entryId}|
|security.tools|GET|/api/v8/security/hosts/{hostId}/tools|
|security.resources|GET|/api/v8/security/hosts/{hostId}/resources|
|security.speedtest|POST|/api/v8/security/speedtest|
|security.siteOptimize|POST|/api/v8/security/sites/optimize|
|security.tamper|GET|/api/v8/security/hosts/{hostId}/tamper|
|security.tamperAction|POST|/api/v8/security/hosts/{hostId}/tamper|
|security.agents|GET|/api/v8/security/agents|
|security.policies|GET|/api/v8/security/policies/{kind}|
|security.policySave|POST|/api/v8/security/policies/{kind}|
|security.policyPreview|GET|/api/v8/security/policies/{kind}/preview|
|security.batch|POST|/api/v8/security/batches|
|security.components|GET|/api/v8/security/components|
|security.precheck|GET|/api/v8/security/hosts/{hostId}/precheck|
|security.toolInstall|POST|/api/v8/security/hosts/{hostId}/tools/{tool}/install|
|security.scan|POST|/api/v8/security/hosts/{hostId}/scans|
|security.report|GET|/api/v8/security/hosts/{hostId}/reports/{tool}|
|security.fail2banSetup|POST|/api/v8/security/hosts/{hostId}/fail2ban/setup|
|security.fail2banRefresh|POST|/api/v8/security/hosts/{hostId}/fail2ban/refresh|
|security.fail2banBan|POST|/api/v8/security/hosts/{hostId}/fail2ban/ban|
|security.jobs|GET|/api/v8/security/jobs|
|security.job|GET|/api/v8/security/jobs/{jobId}|
|security.fileAction|POST|/api/v8/security/events/{eventId}/file|
|security.guard|GET|/api/v8/security/hosts/{hostId}/guard|
|security.guardAction|POST|/api/v8/security/hosts/{hostId}/guard|
|security.settings|GET|/api/v8/security/settings|
|security.settingsSave|PUT|/api/v8/security/settings|

## 批量动作清单

|动作|名称|
|---|---|
|tools|检测组件状态|
|lynis|安全基线检查（Lynis）|
|clamav-quick|病毒快速扫描（ClamAV）|
|clamav-full|病毒全盘扫描（ClamAV）|
|install-lynis|安装 Lynis|
|install-clamav|安装 ClamAV|
|install-fail2ban|安装 fail2ban|
|install-rkhunter|安装 Rootkit Hunter|
|fail2ban-setup|应用防爆破策略（fail2ban）|
|fail2ban-refresh|读取封禁状态（fail2ban）|
|precheck|安装前预检|
|ssh|SSH 与登录安全检查|
|policy-ssh|下发 SSH 策略|
|firewall|防火墙与端口暴露检查|
|policy-firewall|下发防火墙策略|
|fw-rollback|恢复防火墙到上次变更前|
|vuln|漏洞与安全更新检查|
|patch|安装安全更新（完成后复测）|
|integrity|文件完整性与进程检查|
|integrity-accept|确认当前状态为完整性基线|
|fullscan|服务器安全扫描（全部检查）|
|hardening|系统加固检查|
|policy-hardening|下发系统加固|
|hardening-rollback|回滚系统加固|
|weblog|网站访问日志入侵检测|
|webshell|网站目录 Webshell 扫描|
|rkhunter|Rootkit 检查（Rootkit Hunter）|
|container|容器安全检查|
|agent-upgrade|升级 Agent 到面板版本|
|windows|Windows 安全检查|
|windows-fix|Windows 一键修复（完成后复查）|
|upgrade-lynis|升级Lynis|
|repair-lynis|修复重装Lynis|
|uninstall-lynis|卸载Lynis|
|upgrade-clamav|升级ClamAV|
|repair-clamav|修复重装ClamAV|
|uninstall-clamav|卸载ClamAV|
|upgrade-fail2ban|升级fail2ban|
|repair-fail2ban|修复重装fail2ban|
|uninstall-fail2ban|卸载fail2ban|
|upgrade-rkhunter|升级Rootkit Hunter|
|repair-rkhunter|修复重装Rootkit Hunter|
|uninstall-rkhunter|卸载Rootkit Hunter|
|start-fail2ban|启动fail2ban|
|stop-fail2ban|停止fail2ban|
|restart-fail2ban|重启fail2ban|

## 证据文件

- build/security-review-20261106/live-api.json / live-api.log：82个读取结果，含敏感主机安全信息，仅本地留存，不公开。
- ui-and-scans.json / ui-and-scans-final.log：页签、新扫描、评分反例。
- recheck.json：间歇性接口复查、跨事件未提交备注复现。
- tests.log：完整包测试失败记录；defect-probes-confirmed.log：5个已确认隔离复现。
- overlay.json与windows_overlay_test.go：Go overlay复现，不修改仓库测试代码；defect-probes.log含一次错误的Agent版本假设断言，已排除，不能引用为缺陷。生产release与Agent版本实际均包含fingerprint。
- security-report-export.html：真实导出；hosts-security.png：生产主机安全页面。

后续仍需在授权隔离目标验收危险写入闭环、失败/回滚与跨模块影响，不能将本报告视为全功能通过。
