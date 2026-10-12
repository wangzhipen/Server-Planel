package web

// v8LoginTemplate is the only browser login surface. It stays server-rendered
// so unauthenticated users can sign in before loading the app.
const v8LoginTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <meta name="referrer" content="same-origin">
  <title>登录 · Server Panel</title>
  <script>(()=>{let mode='system';try{const stored=localStorage.getItem('server-panel-theme');if(['light','dark','system'].includes(stored))mode=stored}catch{};const apply=()=>document.documentElement.classList.toggle('dark',mode==='dark'||mode==='system'&&matchMedia('(prefers-color-scheme: dark)').matches);apply();matchMedia('(prefers-color-scheme: dark)').addEventListener('change',apply)})();</script>
  <style>
    :root{font-family:Inter,"PingFang SC","Microsoft YaHei","Segoe UI",system-ui,sans-serif;font-synthesis:none;text-rendering:optimizeLegibility;-webkit-font-smoothing:antialiased;--ink:#111a33;--muted:#5e6a85;--line:#dfe4ef;--surface:#ffffff;--page:#f4f6fb;--accent:#4f5bea;--accent-2:#8b5cf6;--danger:#c4321f;--focus:#5b67f0;--panel:#0b1022;color:var(--ink);background:var(--page)}
    *{box-sizing:border-box}body{margin:0;min-width:320px;min-height:100vh;background:var(--page)}
    .shell{min-height:100vh;display:grid;grid-template-columns:minmax(0,1.08fr) minmax(400px,.92fr)}
    .brand{position:relative;overflow:hidden;min-width:0;display:flex;flex-direction:column;justify-content:space-between;gap:40px;padding:clamp(32px,5vw,64px);color:#e8ebff;background:radial-gradient(60% 50% at 15% 10%,#4f5bea55 0,transparent 70%),radial-gradient(50% 45% at 90% 85%,#8b5cf640 0,transparent 70%),linear-gradient(160deg,#121935 0%,var(--panel) 60%)}
    .brand::before{content:"";position:absolute;inset:0;background-image:linear-gradient(#ffffff0a 1px,transparent 1px),linear-gradient(90deg,#ffffff0a 1px,transparent 1px);background-size:44px 44px;mask-image:radial-gradient(80% 70% at 30% 30%,#000 30%,transparent 80%);-webkit-mask-image:radial-gradient(80% 70% at 30% 30%,#000 30%,transparent 80%);pointer-events:none}
    .brand>*{position:relative}
    .brand-mark{display:flex;align-items:center;gap:12px;font-size:14px;font-weight:700;letter-spacing:.14em;color:#fff}.mark-icon{width:40px;height:40px;border-radius:12px;display:grid;place-items:center;color:#fff;background:linear-gradient(135deg,var(--accent),var(--accent-2));box-shadow:0 10px 24px -8px #4f5beacc,inset 0 0 0 1px #ffffff33}
    .brand h1{max-width:560px;margin:0 0 14px;font-size:clamp(30px,3.4vw,46px);line-height:1.15;letter-spacing:-.03em;font-weight:720;color:#fff}.brand h1 span{background:linear-gradient(120deg,#a5b4ff,#d8b4fe);-webkit-background-clip:text;background-clip:text;color:transparent}
    .brand-copy{max-width:500px;margin:0;color:#b6bddb;font-size:15px;line-height:1.8}
    .features{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px;max-width:620px;margin:28px 0 0;padding:0;list-style:none}.features li{padding:14px;border:1px solid #ffffff14;border-radius:14px;background:#ffffff08;backdrop-filter:blur(6px)}.features b{display:block;margin-bottom:4px;font-size:13px;color:#fff}.features span{font-size:12px;line-height:1.55;color:#9aa3c7}
    .terminal-art{width:min(100%,560px);border:1px solid #ffffff1c;border-radius:16px;overflow:hidden;background:#070b19cc;box-shadow:0 30px 70px -30px #000}.terminal-bar{height:36px;padding:0 14px;display:flex;align-items:center;gap:7px;border-bottom:1px solid #ffffff12;color:#8790b5;font-size:11px}.dot{width:9px;height:9px;border-radius:50%;background:#ff5f57}.dot:nth-child(2){background:#febc2e}.dot:nth-child(3){background:#28c840}
    .terminal-body{padding:16px 20px 18px;color:#c9d1f0;font:12.5px/1.9 "JetBrains Mono","Cascadia Code",ui-monospace,Consolas,monospace}.prompt{color:#8b9bff}.ok{color:#4ade80}.warn{color:#fbbf24}.dim{color:#6b7398}.caret{display:inline-block;width:7px;height:14px;margin-left:2px;vertical-align:-2px;background:#a5b4ff;animation:blink 1.1s steps(2) infinite}
    @keyframes blink{50%{opacity:0}}
    .brand-footer{color:#7f88ad;font-size:12px}
    .login-column{display:flex;align-items:center;justify-content:center;padding:clamp(24px,5vw,64px)}
    .login-card{width:100%;max-width:410px}.login-badge{display:inline-flex;align-items:center;gap:6px;margin-bottom:18px;padding:4px 10px;border:1px solid #4f5bea33;border-radius:999px;background:#4f5bea0f;color:var(--accent);font-size:12px;font-weight:600}.login-badge i{width:6px;height:6px;border-radius:50%;background:#22c55e;box-shadow:0 0 0 3px #22c55e33}
    .login-heading{margin:0 0 8px;font-size:28px;line-height:1.25;font-weight:720;letter-spacing:-.025em}.login-subtitle{margin:0 0 26px;color:var(--muted);font-size:14px;line-height:1.6}
    .form-error{display:flex;gap:8px;margin:0 0 16px;padding:11px 13px;border:1px solid #f5c2bb;border-radius:12px;background:#fff4f2;color:var(--danger);font-size:13px;line-height:1.55}
    .field{display:grid;gap:7px;margin:16px 0}.field label{font-size:13px;font-weight:600}.field input{width:100%;height:46px;padding:0 14px;border:1px solid #cfd6e4;border-radius:12px;background:var(--surface);color:var(--ink);font:inherit;font-size:14px;outline:none;transition:border-color .15s,box-shadow .15s}.field input:hover{border-color:#aeb8ce}.field input::placeholder{color:#97a1b6}.field input:focus{border-color:var(--focus);box-shadow:0 0 0 4px #5b67f022}
    .password-wrap{position:relative}.password-wrap input{padding-right:74px}.password-toggle{position:absolute;top:50%;right:6px;transform:translateY(-50%);border:0;border-radius:8px;background:transparent;color:var(--muted);padding:7px 10px;font:inherit;font-size:12px;font-weight:600;cursor:pointer}.password-toggle:hover{background:#4f5bea12;color:var(--accent)}.password-toggle:focus-visible,.submit-button:focus-visible{outline:3px solid #5b67f055;outline-offset:2px}
    .submit-button{width:100%;height:48px;margin-top:8px;border:0;border-radius:12px;background:linear-gradient(135deg,var(--accent),var(--accent-2));color:#fff;font:inherit;font-size:15px;font-weight:650;letter-spacing:.02em;cursor:pointer;box-shadow:0 12px 26px -12px #4f5beacc,inset 0 1px 0 #ffffff30;transition:filter .15s,transform .15s,box-shadow .15s}.submit-button:hover:not(:disabled){filter:brightness(1.08);box-shadow:0 16px 30px -12px #4f5beae6,inset 0 1px 0 #ffffff30}.submit-button:active:not(:disabled){transform:translateY(1px)}.submit-button:disabled{opacity:.7;cursor:wait}
    .field-hint{font-size:12px;line-height:1.5;color:var(--muted)}.field-hint a{color:var(--accent);text-decoration:none;font-weight:600}.field-hint a:hover{text-decoration:underline}.field-error{color:var(--danger)}.field input[aria-invalid="true"]{border-color:var(--danger)}.login-card[aria-busy="true"]{cursor:progress}.submit-status{min-height:1.5em;margin:10px 0 4px;font-size:12px;color:var(--muted)}
    .form-footer{display:flex;align-items:center;gap:8px;margin:22px 0 0;padding-top:18px;border-top:1px solid var(--line);color:var(--muted);font-size:12px;line-height:1.6}
    @media(max-width:1080px){.features{grid-template-columns:1fr 1fr}.features li:last-child{display:none}}
    @media(max-width:850px){.shell{grid-template-columns:minmax(0,1fr) minmax(360px,1fr)}.features,.terminal-art{display:none}.brand{justify-content:center}}
    @media(max-width:680px){.shell{display:flex;flex-direction:column;min-height:100svh}.brand{gap:10px;padding:22px 20px 24px;justify-content:flex-start}.brand h1{margin:14px 0 6px;font-size:22px}.brand-copy{font-size:13px;line-height:1.6}.terminal-art,.features,.brand-footer{display:none}.brand-mark{font-size:13px}.mark-icon{width:34px;height:34px}.login-column{flex:1;align-items:flex-start;padding:26px 20px 30px}.login-heading{font-size:23px}.login-subtitle{margin-bottom:18px}}
    @media(max-width:380px){.login-column{padding:22px 14px}.field input{height:44px}}
    :root.dark{color:#e7eaf6;background:#090d1c;--ink:#e7eaf6;--muted:#9aa3c2;--line:#232a45;--surface:#0f1529;--page:#090d1c;--accent:#7c86ff;--focus:#8790ff;--danger:#ffb4a8}.dark .field input{border-color:#2c3555}.dark .field input:hover{border-color:#3d4870}.dark .field input::placeholder{color:#69739a}.dark .form-error{border-color:#6c3340;background:#2a1520}.dark .login-badge{border-color:#7c86ff40;background:#7c86ff14}.dark .password-toggle:hover{background:#7c86ff1f}
    @media(prefers-reduced-motion:reduce){*,*::before,*::after{scroll-behavior:auto!important;transition:none!important;animation:none!important}}
  </style>
</head>
<body>
  <main class="shell">
    <section class="brand" aria-label="Server Panel">
      <div class="brand-mark"><span class="mark-icon" aria-hidden="true"><svg width="20" height="20" viewBox="0 0 24 24" fill="none"><path d="M3 12h4l3-8 4 16 3-8h4" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span>SERVER PANEL</span></div>
      <div>
        <h1>服务器<span>运维工作台</span></h1>
        <p class="brand-copy">在一个清晰的工作区中连接主机、查看运行状态并管理日常运维任务。</p>
        <ul class="features" aria-label="核心能力">
          <li><b>多主机统一管理</b><span>SSH 直连与 Agent 双通道，资源树一键切换</span></li>
          <li><b>终端 · 文件 · 容器</b><span>Web 终端、文件管理、Docker 与 Compose</span></li>
          <li><b>AI 辅助诊断</b><span>只读分析与风险评估，危险操作需确认</span></li>
        </ul>
      </div>
      <div class="terminal-art" aria-hidden="true">
        <div class="terminal-bar"><span class="dot"></span><span class="dot"></span><span class="dot"></span><span style="margin-left:8px">workspace · hosts</span></div>
        <div class="terminal-body"><div><span class="prompt">$</span> server-panel status</div><div><span class="ok">●</span> hosts <span class="dim">·········</span> <span class="ok">online</span></div><div><span class="ok">●</span> tasks <span class="dim">·········</span> <span class="ok">healthy</span></div><div><span class="warn">●</span> backups <span class="dim">·······</span> <span class="warn">scheduled</span></div><div><span class="prompt">$</span><span class="caret"></span></div></div>
      </div>
      <div class="brand-footer">安全登录后继续使用已授权的运维功能</div>
    </section>
    <section class="login-column" aria-labelledby="login-title">
      {{if .MFAToken}}
      <form class="login-card" method="post" action="/login" autocomplete="off" data-mode="mfa">
        <span class="login-badge"><i aria-hidden="true"></i>两步验证</span>
        <h2 class="login-heading" id="login-title">输入验证码</h2>
        <p class="login-subtitle">账号 <strong>{{.Username}}</strong> 已开启两步验证，请输入身份验证器应用中的 6 位数字。</p>
        {{if .CredentialError}}<p class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{end}}
        <input type="hidden" name="mfa_token" value="{{.MFAToken}}">
        <input type="hidden" name="username" value="{{.Username}}">
        <div class="field"><label for="mfa-code">验证码</label><input id="mfa-code" name="code" type="text" inputmode="numeric" pattern="[0-9 ]{6,7}" maxlength="7" required autocomplete="one-time-code" placeholder="123456"></div>
        <button class="submit-button" id="login-submit" type="submit">验证并登录</button>
        <p class="field-hint"><a href="/login">返回重新输入账号密码</a> · 验证码 5 分钟内有效，丢失验证器请联系管理员重置。</p>
      </form>
      {{else}}
      <form class="login-card" method="post" action="/login" autocomplete="on">
        <span class="login-badge"><i aria-hidden="true"></i>控制台在线</span>
        <h2 class="login-heading" id="login-title">登录控制台</h2>
        <p class="login-subtitle">使用你的面板账号继续</p>
        {{if .CredentialError}}<p id="password-error" class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{else}}<span id="password-error" hidden></span>{{end}}
        <div class="field"><label for="username">用户名</label><input id="username" name="username" type="text" value="{{.Username}}" required autocomplete="username" autocapitalize="none" spellcheck="false" placeholder="请输入用户名" aria-describedby="username-help"><span id="username-help" class="field-hint">请输入已授权的面板账号</span></div>
        <div class="field"><label for="password">密码</label><div class="password-wrap"><input id="password" name="password" type="password" required autocomplete="current-password" placeholder="请输入密码" aria-describedby="password-error password-help"><button class="password-toggle" type="button" id="password-toggle" aria-label="显示密码" aria-pressed="false">显示</button></div><span id="password-help" class="field-hint" aria-live="polite"></span></div>
        <button class="submit-button" id="login-submit" type="submit">登录</button>
        <p class="submit-status" id="submit-status" role="status" aria-live="polite"></p>
        <p class="field-hint"><a href="/app">检查当前登录会话</a> · 网络失败时返回此页后可手动重试，不会自动重复登录。</p>
        <p class="form-footer"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M12 3 5 6v5c0 4.5 3 8.3 7 10 4-1.7 7-5.5 7-10V6l-7-3Z" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"/></svg>登录受到保护。请勿在共享设备上保存密码。</p>
      </form>
      {{end}}
    </section>
  </main>
  <script>
  (()=>{
    const form=document.querySelector('.login-card');
    if(form.dataset.mode==='mfa'){const code=document.getElementById('mfa-code');const button=document.getElementById('login-submit');code.focus();form.addEventListener('submit',()=>{button.disabled=true;button.textContent='正在验证…'});return}
    const password=document.getElementById('password');
    const toggle=document.getElementById('password-toggle');
    const submit=document.getElementById('login-submit');
    const username=document.getElementById('username');
    const status=document.getElementById('submit-status');
    let sending=false;
    const reset=()=>{const uncertain=sending;sending=false;submit.disabled=false;submit.textContent='登录';form.removeAttribute('aria-busy');status.textContent=uncertain?'上次提交结果不明，请先打开工作台确认会话；未登录时再手动提交。':''};
    window.addEventListener('pageshow',reset);
    [username,password].forEach(input=>{
      const help=document.getElementById(input===username?'username-help':'password-help');
      input.addEventListener('invalid',()=>{input.setAttribute('aria-invalid','true');help.textContent=input===username?'请输入用户名':'请输入密码';help.classList.add('field-error')});
      input.addEventListener('input',()=>{input.removeAttribute('aria-invalid');help.classList.remove('field-error');help.textContent=input===username?'请输入已授权的面板账号':''});
    });
    if(document.querySelector('.form-error'))password.focus();else if(!username.value)username.focus();
    toggle.addEventListener('click',()=>{const show=password.type==='password';password.type=show?'text':'password';toggle.textContent=show?'隐藏':'显示';toggle.setAttribute('aria-label',show?'隐藏密码':'显示密码');toggle.setAttribute('aria-pressed',String(show));password.focus()});
    form.addEventListener('submit',event=>{if(sending){event.preventDefault();return}if(!form.reportValidity()){event.preventDefault();return}sending=true;form.setAttribute('aria-busy','true');submit.disabled=true;submit.textContent='正在登录…';status.textContent='正在验证账号，请稍候'});
  })();
  </script>
</body>
</html>`
