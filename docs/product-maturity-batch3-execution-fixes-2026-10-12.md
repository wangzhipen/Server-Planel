# 第三批真实执行缺口修复

本记录是代码检查点，第三批尚未收尾。生产 Panel/专用 Agent/broker 当前为 `8163a5b`，schema27；维护 CLI 来自 `fd1f9ef`。本文修改尚未发布，不将文档 HEAD 当作运行版本。

## 直接证据与修复

- 普通受管容器的管理员镜像策略已保存，但 Panel 在创建前仍使用旧 acceptance 镜像白名单，返回400且未创建任务。正常 profile 改为检查安全引用语法，由 broker 继续校验管理员精确批准；旧 acceptance profile 保持封闭白名单。未批准镜像、危险端口/挂载等 broker 边界不放宽。
- 软件任务行和首条事件原来分别提交。导入序列落后导致事件冲突时留下 pending 源任务；现在同一事务写入。故障注入回归验证失败不留任务，恢复后仅有一个 created 事件。已存在历史失败记录不改写。
- Compose 正式 Task Center retry 返回500。PostgresStore 继承的 SQLite CreateRetry 使用 `BEGIN IMMEDIATE`，兼容桥不会转换该语句。新增 PostgreSQL 专用实现，通过父任务行锁原子查询/预留子任务，跨客户端重复请求只得到一个孩子，另一用户不能预留父任务。
- 在独立、可丢弃 PostgreSQL 数据库实际运行8并发客户端回归，通过并清理该数据库。证据：`acceptance-results/product-maturity-batch3-2026-10-11/postgres-retry-integration.json`；没有操作生产业务表。
- 下载失败现在区分 DNS、TLS证书、响应头超时、连接失败、响应前断流、取消及来源策略拒绝；仅输出固定类别，不反射签名URL或原始错误。显式保持HTTP/2协商。诊断探针证明官方GET可成功，尚不能据此确定此前安装任务响应头失败的全部原因，必须由正式安装再次核验。
- broker 的 image pull 保留既有固定错误分类，避免把网络/限流/空间错误全部折叠成 generic failure。

## 当前真实结果

- 默认软件 Supervisor：通过产品安装、真实版本3.4.0-1.el7及inventory核对；导入序列显式维护后通过产品卸载。保留初次卸载失败记录。
- Docker：普通名称创建，受限非root运行、独立端口；真实HTTP、日志、停止、启动、重启和删除通过。初始验收命令使用不存在的httpd applet，随后依据日志改用镜像提供的Nginx；另一脚本将`Up`误当成应返回`running`，修正断言并恢复原容器查询，没有重复创建。缓存镜像实际为1.13.12，不代表较新Nginx已通过。
- 观察时一次Docker读取HTTP502，随后有界只读恢复为200；未将失败观察自动重放为写操作，历史根因未确定。
- 指定Compose2.39.4正式安装曾在三次请求后失败，原系统1.18.0未替换；retry接口修复未发布。Compose项目及App两种卸载策略仍未验证通过。
- 本地受影响Go包通过；生产视觉、设备体验和所有软件模板的适用性不据此宣称通过。

后续集中运行最终候选门禁并发布，再恢复同一失败任务的正式重试，继续Compose/App链；不为每项小改动重复部署。VMLab仍暂停，web01未部署Panel。
