# 剩余缺口修复与实际验收

## 已提交和实际发布

生产版本：`v1.1.0-4170f801-r295`。代码已推送Gitee的`feature/v1.1-development`。

| 本轮变更 | 提交 | 检查与结果 |
|---|---|---|
| 可达镜像源优先，拉取90秒无进度切换，保留daemon和其他镜像源回退 | 886f2f7f | 6个实际生成Bash执行场景通过，含无curl连通性、拉取失败、卡住子进程退出；market/marketrun/vmlab/API相关测试通过；r294已部署 |
| 真实镜像I/O/CPU门禁，共享操作系统测试计数器 | 886f2f7f | 256MiB真实文件完整校验与10次列表对比；performance:gate全部通过，含3规模实际浏览器；Linux交叉编译通过 |
| 备份恢复配置不会启动停止的应用 | 4170f801 | 修复前复现冲突；修复后公开配置原子恢复、秘密引用不变；非管理员/运行中/锁冲突/秘密字段拒绝；普通配置编辑停止限制保留；相关3包及vet通过；r295已部署 |

生产Chrome基础32项通过。终端实际`1234567890`发送、回显、显示全部通过。前端哈希与r293一致，框架、样式、字体没有变化。生产面板内存点测约45.5MiB，可用约525MiB，未在生产执行重型压力测试。

证据均在项目`build`下：`remaining-r295-browser-final/summary.json`、`terminal-echo-r295-checked/result.json`、`remaining-performance-final.log`、`restore-config-before.log`、`restore-config-final.log`、`remaining-r295-production-health.log`。

服务层实际SQLite补充：插入触发器拒绝单字段写入时整笔回滚；成功恢复后关闭/重开数据库、重建服务，仍保持停止和正确公开配置/秘密引用。`restore-config-sql.log`通过。验收脚本的浏览器临时文件改到项目`build/tmp/browser`，不修改系统环境。

## 不可混为已完成的验收

| 范围 | 当前证据 | 尚缺 |
|---|---|---|
| 异地灾备、口令轮换、断线恢复 | r293元数据后台复核和清理认领已部署；SQLite重开及真实loopback SFTP传输通过 | 用户没有实际异地目标；不能称真实异地灾备完成 |
| 数据库千表/精确查询/CRUD | 分页搜索源码及回归已部署 | 独立实验机原生数据库凭据未知，不能使用猜测密码或操作业务库替代验收 |
| K8s与应用恢复 | 持久日志、失败补偿、配置恢复等回归通过 | 实际独立负载故障、重启和完整备份恢复链路 |
| 权限完整矩阵 | 已有实际API拒绝及TCP连接收回；其余有对应故障回归 | PostgreSQL、新旧与组授权、MFA/Token/AI完整真实矩阵 |
| 全工作区性能 | 10/100/500条主机浏览器、HTTP/SQLite及256MiB镜像真实I/O门禁 | 所有工作区和真实多Agent长时间容量验收 |

WordPress仅使用独立web03的本次安装资源。镜像源已实际优先选择dockerproxy.net并进入分层下载；等待上限后仍未下载完成，取消并purge。本次卸载任务c6dd46de-bbcc-4260-ad26-589e12ba3f7f成功100%，已安装清单恢复仅k3s/nodejs。未通过完整多容器安装验收。

收尾发现并修复取消状态分歧：native软件记录cancelled，中央却failed。根因是漏掉cancelling状态与取消意图，中央公共状态机拒绝running直接进入cancelled。新增SQLite回归复现，修复保留中央状态机、用权威源记录和有界冲突重读同步，覆盖旧快照和恢复遗漏中间态。待r296实际部署和短任务取消验证后补最终结果。
