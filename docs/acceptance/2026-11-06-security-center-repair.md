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
