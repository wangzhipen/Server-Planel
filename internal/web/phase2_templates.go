package web

// terminalTemplateClean renders the V4 Web Shell page with the original
// Server Panel terminal card visuals (css/styles.css + css/v3.css own every
// rule). The unified productionLayout shell supplies the topbar, navigation,
// host selector and icon hydration; this template contributes only the
// <main> content plus the xterm runtime scripts, and no inline styles.
const terminalTemplateClean = `<main>
<section class="card terminal-card">
<div class="terminal-header">
<div class="terminal-title">
<h2><span data-ui-icon="terminal" aria-hidden="true"></span>Web Shell</h2>
<span class="terminal-status" id="terminalStatus" data-v4-terminal-status>未连接</span>
</div>
<div class="terminal-actions">
<button class="btn btn-secondary btn-sm terminal-action icon-label" type="button" data-v4-terminal-disconnect title="断开当前会话" disabled><span data-ui-icon="stop" aria-hidden="true"></span><span>断开</span></button>
<button class="btn btn-secondary btn-sm terminal-action icon-label" type="button" data-v4-terminal-clear title="清空当前终端输出" disabled><span data-ui-icon="clear" aria-hidden="true"></span><span>清屏</span></button>
<button class="btn btn-secondary btn-sm terminal-action icon-label" type="button" data-v4-terminal-copy title="复制当前选中的终端内容" disabled><span data-ui-icon="copy" aria-hidden="true"></span><span>复制</span></button>
<button class="btn btn-secondary btn-sm" type="button" data-ai-analyze="cpu" title="AI 分析 CPU 异常">AI·CPU</button>
<button class="btn btn-secondary btn-sm terminal-action icon-label" type="button" data-v4-terminal-reconnect title="重新连接当前会话" disabled><span data-ui-icon="refresh" aria-hidden="true"></span><span>重连</span></button>
<button class="btn btn-secondary btn-sm terminal-action icon-label" type="button" data-v4-terminal-fullscreen title="切换终端全屏"><span data-ui-icon="fullscreen" aria-hidden="true"></span><span>全屏</span></button>
</div>
</div>
<div class="terminal-context" id="terminalContext">{{if .Selected}}<span>主机 <b>{{.Selected.Name}}</b></span><span>地址 <b>{{.Selected.Address}}</b></span><span class="terminal-context-state" data-v4-terminal-context-state>等待连接</span>{{else}}选择一台服务器开始使用{{end}}</div>
<div class="terminal-container" id="terminalContainer">{{if and .Selected .TerminalURL}}<div class="terminal-session-pane" data-v4-terminal data-host-id="{{.Selected.ID}}" data-terminal-url="{{.TerminalURL}}" data-terminal-transport="{{.TerminalTransport}}"></div>{{else}}<div class="terminal-placeholder" id="terminalPlaceholder">
<span class="terminal-placeholder-icon" data-ui-icon="terminal" aria-hidden="true"></span>
<p><strong>尚未打开终端会话</strong>从顶栏选择服务器后打开 WebShell。</p>
<p class="sub">需要先完成 SSH 连接测试；每个主机使用独立会话。</p>
</div>{{end}}
</div>
</section>
</main>{{if and .Selected .TerminalURL}}<script src="/static/vendor/xterm/lib/xterm.js"></script><script src="/static/vendor/xterm-addon-fit/lib/addon-fit.js"></script><script src="/static/js/terminal-runtime-clean.js"></script>{{end}}`
