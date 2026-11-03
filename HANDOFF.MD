# 修复交接记录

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
| R14 | 1038ad84；Go 全量通过，504 份脚本在 Linux sh/Bash 语法通过 | r285 已部署；web03 Agent 已到 r285，Adminer 实装下载镜像中，尚未关闭验收 |
| R02/R01/R03/R04/R19 | 权限批次修复与定向回归通过；双轴复核指出的 flags 读失败放行、Agent 单向流误判空闲已补齐 | 待部署/真实验收 |
| 其余 13 项 | 待开始 | 待执行 |

新增注意：Git sh 的 POSIX 模式和 Linux Bash 对参数展开中引号的解析不同；Shell 脚本不能只用开发机 `sh -n` 判定通过。内网穿透的 Agent 连接不会通过后续 SetDeadline 延长已开始的 Receive，空闲判断使用双向共享活动时间，不能据此误断单向传输。
