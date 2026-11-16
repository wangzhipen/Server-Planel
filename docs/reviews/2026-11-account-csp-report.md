# 账号计划最后一批：CSP 默认拦截（2026-11-16）

提交：`6f866e18 feat(security): enforce the Content Security Policy by default …`

## 改了什么

- 内容安全策略（CSP）的默认模式从“只报告”改成“拦截”。
- `PANEL_CSP` 的取值：
  - `report-only`：退回只报告；
  - `off`：关闭；
  - 其他任何值（包括没设置、拼错）都按拦截处理，拼错也不会让防护变弱。
- 拦截模式下仍然会把违规上报到 `/csp-report`，并在面板日志里记录 `csp violation: …`。
- 文档 `docs/archive/security.md` 已同步。

## 为什么可以放心切换（只读核对）

- 生产机的 `/etc/server-panel.env` 里早已设置 `PANEL_CSP=enforce`，现在线上实际就是拦截模式。
- 从 2026-11-07 迁到新服务器起，`server-panel` 服务日志里没有任何 `csp violation` 记录。
- 所以这次改的是代码里的默认值：以后新装的面板，以及没设这个变量的环境，也都是拦截模式。生产机的行为不变。

## 验证

- 新增测试：没设置、空格、拼错（`enforced`、`REPORT_ONLY`、`yes`）都输出拦截策略，并且不带只报告的头；`report-only` 和 `off` 仍然生效。
- 用本机测试服务器，在默认（拦截）模式下逐页打开：
  - 登录页：所有内联脚本都带 nonce，控制台没有 CSP 报错；
  - 忘记密码页、重置密码页、邀请页：没有缺 nonce 的脚本，也没有 onclick 一类的内联事件。
- 登录页的 Passkey 脚本从本站 `/login/passkey.js` 加载，符合 `script-src 'self'`。
- 本批新增的前端页面（Passkey 卡片等）没有内联脚本。React 主应用在生产上一直以拦截模式运行，没有违规记录。

## 出问题时怎么回退

在生产机的 `/etc/server-panel.env` 里设置 `PANEL_CSP=report-only`，然后重启 `server-panel`。这一步会改生产配置，需要时我会先问你。

## 账号计划状态

A1–A7 和 CSP 全部完成。接下来按约定统一 CI、发布 r393 并推送。
