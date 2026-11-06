# 安全中心修复与生产验收（进行中）

本轮基于审查报告S01–S12，保留现有Warm stone布局与组件。此文档初稿记录候选实现，不代表部署验收完成。

|问题|候选改动|当前边界|
|---|---|---|
|S01|Windows报告生成统一事件、按稳定指纹去重与自动恢复关闭|待生产重新扫描核验|
|S02|命令、复查和目标问题验证分离；未验证不返回成功|隔离回归覆盖未变化、断连、未知和真实消除；爆破封禁按实际规则验证|
|S03|报告保存与事件同步错误向上返回|失败回归通过|
|S04|使用WSC防病毒健康查询，不以产品名称判断保护有效|待真实Windows采集；无健康结果显示未知|
|S05|覆盖缺失清单、保留未知探针对应旧风险、旧报告提示重扫|待生产UI核验|
|S06|网站根路径和扫描文件列表保留空格|真实shell含空格目录回归通过|
|S07|有界枚举/匹配与大文件跳过显式记录；部分扫描不关闭旧事件|完整性标记和无根目录回归通过|
|S08|批量修复排除防火墙并修正文案及计数|单独防火墙确认机制保留|
|S09|按事件ID挂载抽屉，卸载后回调不覆盖当前事件|待生产备注和延迟响应验证|
|S10|断连只读有界重试，明确503/504/502与request_id日志|历史两次500根因日志不足，不能宣称已确认根因|
|S11|组件清单补Trivy与Windows不适用状态；开展真实安装|web02安装已失败，原因是Alibaba Linux4与通用EPEL ABI不符；安装器停止猜测ABI；web03正在验证|
|S12|预检一次包管理器调用、6秒缓存查询超时、同主机请求合并与15秒快照|待生产性能比较；不是容量保证|

初始回归已按旧代码复现Windows错误后再修复。相关后端三包全测与vet通过，前端91文件373测试、类型检查通过。最后少量覆盖提示/预检终止标记需复验。源码不包含任何生产凭据，原始安全数据仅保存在项目build。

参考：[WscGetSecurityProviderHealth](https://learn.microsoft.com/en-us/windows/win32/api/wscapi/nf-wscapi-wscgetsecurityproviderhealth)、[Alibaba Cloud Linux4发布记录](https://www.alibabacloud.com/help/en/alinux/product-overview/alibaba-cloud-linux-4-image-release-notes)。后者列出Python3.11和OpenSSL3.0系列，不能推断其兼容EPEL9包。


## r309实际验收与追加补强

r309已部署，源码d0975fdaa3648ac8588675ed3f0a258604f71bb9，schema28，前端hash87614a41c0e793441e0bb1bd87c13e2157eb2ac14fcee75674dabe59f3108788与本地发布清单一致。Windows新检查task=d589ba08-2144-4f5d-9064-cef8b6190cf0成功，实际总览49分/7事件/2高危；WSC防病毒健康=0、无未知探针。Web03 Webshell task=3c31016c-f834-4710-b813-38813faea52c成功，7个脚本、覆盖完整。不能把两次扫描的风险数量不同写成已经执行Windows安全加固。

生产Chrome备注隔离、模拟晚响应、未知探针分支、批修防火墙提示与Trivy列均通过；宽1440/390无文档溢出，0页面JS异常。其他主机/AI/监控/数据库仅导航冒烟，不是完整业务回归；AI两个既有provider模型列表500仍有日志，不属于本轮安全中心修复结论。

预检实际web03首次3318ms，缓存75/72ms；web01首次346ms，缓存105/434ms，含网络抖动。20次loopback health点测P50=2.331ms/P95=2.835ms，panel43MiB/9任务。非容量或稳定P95承诺。

实际组件安装暴露了“程序安装”和“扫描就绪”必须区分：web02通用EPEL ABI冲突，web03源反复超时；web03已部分安装clamav，但clamav-update/fail2ban未完成。已安全停止本次长时间下载重试，未强杀RPM事务。追加修复ClamAV失败绿色提示、病毒库就绪状态、Trivy失败/截断与旧CVE保留；后端三包全测/vet、前端91/373与类型检查再次通过。尚待下一版本生产验证。

[Trivy CLI超时参数](https://trivy.dev/docs/latest/references/configuration/cli/trivy_image/)；限制每镜像2分钟，每次10镜像和500条样本，截断显示不完整，不自动关闭未完整复扫的旧CVE。
