# Server Panel V5 Linux Full Productization Roadmap

基线：`main` / V4.1.0。目标是将 Server Panel 升级为面向个人和小团队的 Linux 主机全生命周期管理平台。

## 约束

- 后端继续使用 Go 全栈；不引入 Node/Python 后端。
- 保持 V4 的 CSS、JS 和页面结构，仅增加能力；最终功能完成后再统一整理前端。
- Windows Agent 与 Remote Desktop 暂停；优先完成 Linux 能力。
- AI 助手随模块同步增强，默认只读，禁止自动执行危险命令。
- 测试 Linux 环境 `198.51.100.20` 仅用于开发验收，不部署正式版本。
- 不复制宝塔/1Panel UI 或商业逻辑，不改生产数据。

## 阶段

| 阶段 | 交付 |
| --- | --- |
| 0 | 连接测试 Linux 环境，采集 OS、CPU、Memory、Disk、Network、Service、Process、Docker、Kernel、Package |
| 1 | Linux Host Dashboard：系统信息、实时指标、1h/6h/24h/7d 历史监控 |
| 2 | Files：搜索、批量上传/下载、目录大小、预览、文本编辑、权限查看、安全删除保护；AllowedRoots 不变 |
| 3 | Software Center：apt/yum/dnf 搜索、安装、卸载、升级、版本查看；所有执行进入 Task Center 并由 Agent 执行 |
| 4 | Services：systemd 列表、启动/停止/重启、开机启动、日志；禁止任意 systemctl 输入 |
| 5 | Processes：列表、CPU/Memory 排序、详情、安全终止；禁止危险 kill |
| 6 | Cron：查看、创建、修改、删除、执行记录、命令审核 |
| 7 | Network Center：网卡、IP、端口、连接、DNS、路由，与 Ports 结合 |
| 8 | Security Center：SSH 配置、弱密码、端口风险、系统更新、登录记录；只读检测优先 |
| 9 | Docker Center：状态、容器、启停重启、日志、镜像、网络、Volume；不做 Kubernetes |
| 10 | Database Center：MySQL/PostgreSQL/Redis 状态、连接信息、备份恢复；禁止明文密码 |
| 11 | Backup Center：文件/数据库备份、定时策略、恢复验证 |
| 12 | 应用部署中心：模板化 Docker Compose（Nginx、MySQL、Redis、WordPress 等） |
| 13 | System Log Center：系统、SSH、Service、Application 日志，支持关键词/时间/等级 |
| 14 | AI Ops：读取 Monitoring、Logs、Services、Processes、Docker、Security，输出原因、风险和建议；每模块提供只读 AI 入口 |
| 15 | 模块权限：服务端控制 member 的查看/执行边界，保持 V4.2 权限模型 |
| 16 | Audit：记录软件、服务、Docker、备份恢复等动作，禁止敏感信息入审计 |
| 17 | 每阶段执行 Go 测试、vet、build、race、node check、真实 Linux 与浏览器 Smoke |
| 18 | 所有功能完成后再做 JS/CSS/组件统一整理，不改变现有视觉风格 |
| 19 | 最终通过 install/upgrade/rollback/backup 完成正式生产部署，发布 v5.0.0 |

## Git 与验收

- 开发分支：`feature/v5-linux-product`；不直接修改 `main`。
- 每阶段独立提交，提交信息使用 `feat(v5): ...`，修复使用 `fix(v5): ...`。
- 每阶段必须区分：真实执行、静态检查通过、环境阻塞、未执行。
- 最终目标：Linux 主机、文件、软件、服务、进程、Docker、数据库、备份、安全、日志、AI、权限和任务中心完整可用，无 P0/P1 漏洞，可真实验收并部署。
