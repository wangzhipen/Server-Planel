# main 的 CI 门禁

目的：坏提交不进 main，进了也立刻有人知道，更不会被部署出去。起因：安装验收从 r470 起连续 5 次失败，因为提交直接推到 main、Install 工作流只在推送后跑，没人发现。

## 必过检查

| 工作流 | 检查（GitHub 上的名字） | 查什么 |
| --- | --- | --- |
| CI | `go`、`desktop`、`frontend`、`postgres` | Go 测试和 govulncheck、Windows 客户端测试和可靠性冒烟、前端类型/lint/单测、真实 PostgreSQL 上调遍所有接口和浏览器冒烟 |
| Install | `install (ubuntu-22.04)`、`install (ubuntu-24.04)` | 干净机器上真实安装、辅助程序在真实权限下、**镜像更新提醒和命令台账的端到端测试**、升级、回滚、卸载 |
| Upgrade drill | `drill` | **升级演练**：装上一个正式发布版本，造数据，再用和 Deploy 完全相同的方式（发布包 + `deploy/ci/remote-deploy.sh`，升级后检查开着）升到这次的代码，核对数据、配置、Agent 都还在 |

这三个工作流在每个 PR 上都跑，推到 main 时也跑（Install 在 main 上只在改了安装相关文件时跑）。

## 现在就生效的部分（不用改仓库设置）

- **不过检查不部署**：Deploy 的 gate 除了等 CI，还要求同一份代码的 Install（跑了的话）和升级演练都通过。紧急情况下手动运行 Deploy 时可以勾 `skip_install_checks` 跳过这两项，CI 仍然必须通过。
- **main 红了马上通知**：`main-gate.yml` 在 main 上的 CI、Install、升级演练每次跑完后检查一遍。任何一个失败，就开一个标题为 “main is red / main 没通过检查” 的 issue（已有就追加评论），GitHub 会给仓库所有者发邮件；全部恢复后自动关闭。

## 还没开的部分：分支保护（挡住直接推 main）

真正“坏提交进不了 main”需要 GitHub 的分支保护或规则集（ruleset）。**这个仓库是私有仓库，GitHub 免费账号不能给私有仓库开分支保护**（API 返回 “Upgrade to GitHub Pro or make this repository public”）。两种办法：

1. 账号升级 GitHub Pro（个人账号，按月付费），或
2. 把仓库改成公开。

开了以后的影响：

- **不能再直接推 main**。改动推到分支，开 PR，上面三个工作流全绿才能合并。
- 推荐在 PR 上打开 **Auto-merge**：开 PR 时点一下，检查全过就自动合并，不用守着。
- 本地用其他模型开发的流程要改成：`git push origin HEAD:改动名` → 开 PR（`gh pr create --fill`）→ 开 auto-merge（`gh pr merge --auto --squash`）。
- 一次 PR 要等最长那项检查跑完（升级演练和安装验收各约 20–40 分钟）。
- 可以选“所有者可绕过”：紧急时仍能直接推，但平时也照样能绕过，门禁就只靠自觉。默认不开。

确认后运行（需要仓库管理员权限的 `gh` 登录）：

```
bash scripts/enable-main-protection.sh
```

加 `--allow-owner-bypass` 允许所有者绕过；加 `--dry-run` 只打印要提交的规则。

## 在本地跑端到端测试

`scripts/e2e/panel_e2e.py` 只能在一次性机器上跑（会改面板配置、重启服务、建删容器），用法见文件开头。
