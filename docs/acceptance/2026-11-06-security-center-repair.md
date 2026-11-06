# 安全中心修复与生产验收（2026-11-06）

本轮代码修复已提交Gitee并部署r311，保持原UI框架与风格。Windows漏报、误报成功、备注串事件和扫描覆盖问题已修复验证。环境依赖仍未全部就绪，不能宣称安全中心全部能力已经真实验收通过。

## 发布与验证

- 生产版本：v1.1.0-440b2707-r311；源码：440b27079e7249db00bfd29e6b15115f5404291e；schema：28。
- 前端hash：400db5bb141919a4468526502e4dab69d67aaee1377ee28762cd2223b0e5adbe，与不可变发布清单一致。
- 源码已推送Gitee feature/v1.1-development；后续文档补充提交不改变运行版本。
- 后端internal/security、internal/api、cmd/panel全测通过，相关vet通过；前端91文件373测试、typecheck与文案检查通过。
- Windows/Webshell真实新扫描均success，8页签切换，1440/390无文档溢出，0页面JS异常。
- 桌面签名更新包2.0.311已发布；已安装客户端升级结果未验证。

## 逐项状态

|编号|状态|修复项|证据与边界|
|---|---|---|---|
|S01|已部署 · 生产验证|Windows统一事件与评分|真实重扫后risk、49分、7事件；报告、主机总览与待修复读取统一事件。|
|S02|已部署 · 故障回归|修复结果验证|问题未变化、复查失败/未知均不能报成功；验证消除后关闭事件。未对物理Windows执行真实加固。|
|S03|已部署 · 故障回归|报告持久化|数据库保存失败返回错误，不再误报成功。未破坏真实生产数据库测试。|
|S04|已部署 · 生产采集|防病毒状态|不再仅凭产品名判通过；真实WSC健康值0；名称不足以确认保护的回归通过。|
|S05|已部署 · 生产页面/模拟分支|检查覆盖|未知探针不算通过，不关闭未验证旧风险；旧报告需重扫。不完整报告UI受控模拟通过。|
|S06|已部署 · 原生shell回归|含空格的扫描路径|目录枚举和报告保留空格；生产普通目录7脚本扫描完成。生产未新建含空格业务站点。|
|S07|已部署 · 回归/生产读取|扫描完整性|披露大小、枚举、匹配上限，部分覆盖不自动关闭旧风险。本次生产coverageKnown=true/incomplete=false。|
|S08|已部署 · 生产页面验证|批量修复范围|确认文案及计数排除需单独确认的防火墙，保留后端断网保护。|
|S09|已部署 · 生产页面验证|备注与异步隔离|A草稿不进入B；拦截A的写请求模拟晚响应，B不被覆盖，真实事件状态写入0次。|
|S10|恢复补强已部署 · 继续观察|间歇性读取失败|只读断连有界重试、状态码分类及request_id诊断。web01 broker在04:50:16UTC重启，与原500同秒；缺少原底层错误，尚不能证明唯一根因。|
|S11|部分完成 · 环境能力未全就绪|依赖与组件安装|web03安装ClamAV/fail2ban完成；病毒库未就绪、fail2ban未启用策略、Trivy缺失均明确显示。web02 ABI兼容与源网络限制仍存在。|
|S12|已部署 · 生产点测|预检性能|合并请求、15秒快照、一次6秒缓存查询。本轮web03首次6531ms，缓存78/61ms；前轮首次1044ms。非稳定P95。|
|追加1|已部署 · 回归/生产页面|ClamAV失败显示|非0/1退出、空错误或旧未验证报告不显示无威胁；程序安装与病毒库就绪分开。|
|追加2|已部署 · 原生worker/生产页面|Trivy失败与旧CVE|原生shell中的fake Trivy失败被报告；失败/截断不判完成、不清除旧CVE。每镜像2分钟、最多10镜像。|
|追加3|已部署 · 真实查询/回归|RPM虚拟Provides|真实clamav-freshclam提供clamav-update，按--whatprovides核验，避免已安装仍回退。病毒库更新限时180秒并降低资源优先级。|

## 组件与环境最终状态

web03实读：ClamAV安装=True，病毒库就绪=False；fail2ban安装=True，运行=False，策略应用=False；Trivy安装=False。

|任务|终态|
|---|---|
|install-fail2ban|done|
|install-clamav|done|

- 安装任务done只表示程序安装，不表示病毒库就绪、服务运行或策略已应用。以上三种状态分开呈现；未自动启用SSH封禁。
- web02 Alibaba Linux4与通用EPEL9 Python/OpenSSL ABI不兼容；未替换系统基础库。
- web03已将两个.repo中Aliyun Rocky URL改为官方Rocky HTTPS并验证元数据；原件备份/var/lib/server-panel/security/repo-repair-r309-2。仍存在无关Docker源失败和下载波动。
- 本轮曾安全停止一个长时间下载重试壳，只对其所属dnf发送SIGINT，最后会话无进程/done143，没有SIGKILL包管理器。
- r311 ClamAV安装实测约193秒结束：程序已安装，病毒库更新受到180秒上限约束，未就绪状态保留。
- 原生防火墙/SSH/加固下发、恶意文件删除、进程终止等危险动作未在生产执行；隔离回归不冒充这些生产写入验收。
- 其他模块仅导航冒烟；AI两个既有provider模型列表500有日志，不属于本轮安全中心通过范围。

## 性能与兼容性边界

- 预检缓存15秒有采样时间，安装器仍独立进行资源准入，不以过期快照替代写前检查。
- 单次缓存/HTTP健康点测不是容量或稳定P95。重型扫描和包安装使用共享限流、最低优先级与可用内存份额；没有在约506MB可用内存的面板主机启动重型AV扫描。
- WSC不可用、旧报告缺少覆盖字段、Trivy失败和扫描截断均不直接认定为安全。

## 证据

- build/security-repair-20261106/production-r311.json：版本、页签、Windows评分、Webshell与备注/晚响应隔离。
- scanner-production.json：受控失败响应加载到真实生产页面，scanStatusWrites=0；病毒库未就绪警告可见。
- final-state.json：发布清单、组件及最终任务状态、桌面更新包。
- backend-r311.log、scanner-frontend-gate.log、package-provider-tests.log、trivy-worker.log、signature-stdin.log：完整或定向回归。
- Windows/Git Bash PATH已修正；杀毒移除的PHP/JSP样本未关闭杀毒强行恢复，额外用stdin验证9组签名规则。
- 所有原始安全数据只在项目build本地留存，不推送Gitee。

参考：[Windows安全健康查询](https://learn.microsoft.com/en-us/windows/win32/api/wscapi/nf-wscapi-wscgetsecurityproviderhealth)、[Alibaba Linux4官方信息](https://www.alibabacloud.com/help/en/alinux/product-overview/alibaba-cloud-linux-4-image-release-notes)、[Trivy CLI超时](https://trivy.dev/docs/latest/references/configuration/cli/trivy_image/)。


## 环境阻碍实证与收尾

ClamAV官方daily.cvd探测返回HTTP403；原生更新未完成，数据库就绪状态仍为false。Trivy官方v0.76.2发布信息及SHA256已取得，但主机到release-assets.githubusercontent.com的TLS握手失败，备用SSH代理下载也超时；没有安装未验证二进制。相关证据download-probe.json、trivy-install.json、signature-final-log.json。没有启用未知镜像或关闭证书验证。

最后loopback健康20次为毫秒级点测，panel内存54,886,400字节/8任务；完整性能数据production-performance-r311.log，不是容量承诺。报告HTML在1440/390无文档溢出，筛选正常。中间失败的部署/浏览器/下载尝试日志保留，最终结论以production-r311.json、scanner-production.json和final-state.json为准。
