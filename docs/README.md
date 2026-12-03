# Server Panel 文档

## 给使用者

| 文档 | 内容 |
|---|---|
| [安装](install.md) | 从空服务器到登录、接入第一台主机、收到第一条通知 |
| [升级与回滚](upgrade.md) | 面板内一键升级、命令行升级、回滚 |
| [备份与恢复](backup-restore.md) | 面板自身备份、业务备份、异地副本、从备份恢复 |
| [迁移到新服务器](migration.md) | 整体搬迁，Agent 自动改连 |
| [用异地备份重建面板](panel-rebuild.md) | 面板服务器整台丢失时，从异地副本在新机器上恢复；面板异地恢复演练 |
| [单点登录](sso.md) | 用 OIDC（Keycloak、Entra ID 等）或 LDAP / AD 登录面板，角色映射，本地管理员兜底 |
| [故障排查](troubleshooting.md) | 打不开、登不上、主机离线、收不到通知、升级失败 |
| [用户手册](manual/README.md) | 每个模块怎么用 |
| [Agent 安全说明](agent-security.md) | Agent 在主机上能做什么、不能做什么 |
| [架构概览](architecture.md) | 组成、数据位置、安全边界 |

## 给开发者

- [交付解决方案](delivery-solution-2026-11-10.md)、[交付优化计划](delivery-optimization-plan-2026-11-10.md)、[交付成熟度评审](delivery-maturity-review-2026-11-10.md)：当前的路线图。
- `docs/updates/`：按日期记录的功能更新说明。
- `docs/acceptance/`：实测记录。
- `docs/archive/`：已完成阶段的计划、验收报告和旧版文档，仅供查阅。
