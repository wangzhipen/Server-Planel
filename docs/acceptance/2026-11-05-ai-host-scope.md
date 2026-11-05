# 已有AI对话切换主机修复

2026-11-05。应用源码a1017298，生产v1.1.0-a1017298-r300，schema28。

原因：frontend/src/pages/ai-assistant-page.tsx 的 changeScope 在修改范围后直接调用 newConversation，清空items和conversationId，因此已有会话回到新对话视图。旧对话记录仍在数据库；后端的会话主机绑定也使只删除前端reset不足以继续对话。

修复：

- 同一会话PATCH主机范围，保留原会话ID、历史、草稿与待发送附件；失败保持原范围，不新增会话。
- hostId省略表示不修改范围，显式空字符串表示全部主机。切换目标继续通过HostAccessResolver权限校验。
- 范围与边界说明同事务保存；历史确认卡片失效，旧主机的长任务清单不跨边界自动恢复。确认令牌原有目标绑定保持不变。
- 切换请求进行中禁止重复切换/发送，切走当前会话后迟到响应不会重置新页面；重命名不覆盖主机范围。
- 沿用现有ScopePicker、note和禁用状态样式，没有修改字体、配色或布局框架。每次切换为一次事务，不新增后台轮询。

验证：

- 前端全套87文件365测试通过；typecheck、构建、发布包校验通过。
- 相关service/ai、api、web、server整包通过；AI核心Conversation/Todo/Context/Repair定向回归通过。新增保留历史/全范围/跨用户拒绝/重命名/旧清单边界回归。
- 生产Chrome六项真实验收全部通过，包含两次真实模型回答：已有对话回答、另一主机保留历史草稿附件、不存在目标拒绝、切回全部主机、刷新重开、继续提问使用原ID和正确hostId。
- 三次切换PATCH网络耗时约82.82/77.26/88.08ms，仅少量交互采样，不作长期负载结论。
- 页面脚本错误0，测试会话已删除。没有执行主机写命令、改变生产主机配置或修改UI框架。

构建首次因Windows缓存目录重命名权限失败，没有部署该失败产物。验证缓存绝对路径在项目build/cache/react内，用原生Move-Item完成同一缓存目录重命名后重新构建、校验并部署成功。

证据：build/ai-scope/browser/result.json、browser/accepted.png、frontend-final.log、backend-final.log、scope-boundary.log、deploy-r300.log。原生Windows进程交互与多面板同时修改同一会话未执行，不标通过。

权限证据边界：生产负例使用不存在的hostId验证403/404拒绝和范围不变；对既有主机无权限的情况由服务层denyingHostAccess回归覆盖，本轮未创建生产受限账号冒充实际多角色验收。
