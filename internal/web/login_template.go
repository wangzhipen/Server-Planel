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
    :root{font-family:"PingFang SC","Microsoft YaHei","Hiragino Sans GB",Inter,"Segoe UI",system-ui,sans-serif;font-synthesis:none;-webkit-font-smoothing:antialiased;--ink:#2b2a26;--muted:#7c786e;--line:#e4e0d6;--surface:#fbfaf7;--page:#f3f1ec;--field:#ffffff;--field-line:#d9d4c8;--accent:#5b7f6a;--accent-ink:#ffffff;--accent-soft:#5b7f6a1a;--danger:#b5483b;--shadow:0 1px 2px rgba(60,50,30,.05),0 18px 40px -18px rgba(60,50,30,.18);color:var(--ink);background:var(--page)}
    :root.dark{--ink:#e6e2da;--muted:#a29c90;--line:#34312b;--surface:#22201c;--page:#191816;--field:#1d1b18;--field-line:#3c3831;--accent:#86ab95;--accent-ink:#13201a;--accent-soft:#86ab9524;--danger:#e6948a;--shadow:0 1px 2px rgba(0,0,0,.3),0 18px 40px -18px rgba(0,0,0,.6);color:var(--ink);background:var(--page)}
    *{box-sizing:border-box}body{margin:0;min-width:320px;min-height:100vh;background:var(--page)}
    .shell{min-height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:22px;padding:32px 16px}
    .brand{display:flex;align-items:center;gap:12px}.mark-icon{width:42px;height:42px;border-radius:13px;display:grid;place-items:center;color:var(--accent-ink);background:var(--accent)}
    .brand-name{display:grid;gap:2px}.brand-name b{font-size:16px;font-weight:650;letter-spacing:-.01em}.brand-name span{font-size:12.5px;color:var(--muted)}
    .login-column{width:100%;max-width:400px}
    .login-card{width:100%;padding:30px 30px 24px;border:1px solid var(--line);border-radius:20px;background:var(--surface);box-shadow:var(--shadow)}
    .login-badge{display:inline-flex;align-items:center;gap:6px;margin-bottom:14px;padding:3px 10px;border-radius:999px;background:var(--accent-soft);color:var(--accent);font-size:12px;font-weight:600}.login-badge i{width:6px;height:6px;border-radius:50%;background:var(--accent)}
    .login-heading{margin:0 0 6px;font-size:22px;line-height:1.3;font-weight:650;letter-spacing:-.015em}.login-subtitle{margin:0 0 20px;color:var(--muted);font-size:14px;line-height:1.6}
    .form-error{margin:0 0 14px;padding:10px 12px;border:1px solid color-mix(in srgb,var(--danger) 35%,transparent);border-radius:12px;background:color-mix(in srgb,var(--danger) 8%,transparent);color:var(--danger);font-size:13px;line-height:1.55}
    .field{display:grid;gap:6px;margin:14px 0}.field label{font-size:13px;font-weight:600}.field input{width:100%;height:44px;padding:0 14px;border:1px solid var(--field-line);border-radius:12px;background:var(--field);color:var(--ink);font:inherit;font-size:14px;outline:none;transition:border-color .15s,box-shadow .15s}.field input::placeholder{color:var(--muted);opacity:.8}.field input:focus{border-color:var(--accent);box-shadow:0 0 0 4px var(--accent-soft)}
    .password-wrap{position:relative}.password-wrap input{padding-right:70px}.password-toggle{position:absolute;top:50%;right:6px;transform:translateY(-50%);border:0;border-radius:8px;background:transparent;color:var(--muted);padding:7px 10px;font:inherit;font-size:12px;font-weight:600;cursor:pointer}.password-toggle:hover{background:var(--accent-soft);color:var(--accent)}.password-toggle:focus-visible,.submit-button:focus-visible{outline:3px solid var(--accent-soft);outline-offset:2px}
    .submit-button{width:100%;height:46px;margin-top:8px;border:0;border-radius:12px;background:var(--accent);color:var(--accent-ink);font:inherit;font-size:15px;font-weight:600;cursor:pointer;transition:filter .15s,transform .15s}.submit-button:hover:not(:disabled){filter:brightness(1.06)}.submit-button:active:not(:disabled){transform:translateY(1px)}.submit-button:disabled{opacity:.7;cursor:wait}
    .field-hint{font-size:12px;line-height:1.55;color:var(--muted)}.field-hint a{color:var(--accent);text-decoration:none;font-weight:600}.field-hint a:hover{text-decoration:underline}.field-error{color:var(--danger)}.field input[aria-invalid="true"]{border-color:var(--danger)}.login-card[aria-busy="true"]{cursor:progress}.submit-status{min-height:1.4em;margin:8px 0 2px;font-size:12px;color:var(--muted)}
    .form-footer{display:flex;align-items:center;gap:8px;margin:18px 0 0;padding-top:14px;border-top:1px solid var(--line);color:var(--muted);font-size:12px;line-height:1.6}
    .page-footer{color:var(--muted);font-size:12px}
    @media(max-width:680px){.shell{justify-content:flex-start;padding:28px 16px}.login-card{padding:24px 20px 20px;border-radius:18px}.login-heading{font-size:20px}}
    @media(prefers-reduced-motion:reduce){*,*::before,*::after{transition:none!important;animation:none!important}}
  </style>
</head>
<body>
  <main class="shell">
    <div class="brand" aria-label="Server Panel">
      <span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><path d="m12 3 8.5 4.5L12 12 3.5 7.5 12 3Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><path d="m3.5 12 8.5 4.5 8.5-4.5M3.5 16.5 12 21l8.5-4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
      <span class="brand-name"><b>服务器管理面板</b><span>轻量 · 简单 · 稳定</span></span>
    </div>
    <section class="login-column" aria-labelledby="login-title">
      {{if .MFAToken}}
      <form class="login-card" method="post" action="/login" autocomplete="off" data-mode="mfa">
        <span class="login-badge"><i aria-hidden="true"></i>两步验证</span>
        <h2 class="login-heading" id="login-title">输入验证码</h2>
        <p class="login-subtitle">账号 <strong>{{.Username}}</strong> 已开启两步验证，请输入身份验证器应用中的 6 位数字。</p>
        {{if .CredentialError}}<p class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{end}}
        <input type="hidden" name="mfa_token" value="{{.MFAToken}}">
        <input type="hidden" name="username" value="{{.Username}}">
        <input type="hidden" name="fp" value="">
        <div class="field"><label for="mfa-code">验证码</label><input id="mfa-code" name="code" type="text" inputmode="numeric" pattern="[0-9 ]{6,7}" maxlength="7" required autocomplete="one-time-code" placeholder="123456"></div>
        <button class="submit-button" id="login-submit" type="submit">验证并登录</button>
        <p class="field-hint"><a href="/login">返回重新输入账号密码</a> · 验证码 5 分钟内有效，丢失验证器请联系管理员重置。</p>
      </form>
      {{else}}
      <form class="login-card" method="post" action="/login" autocomplete="on">
        <span class="login-badge"><i aria-hidden="true"></i>面板运行正常</span>
        <h2 class="login-heading" id="login-title">欢迎回来</h2>
        <p class="login-subtitle">登录后管理你的服务器</p>
        {{if .CredentialError}}<p id="password-error" class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{else}}<span id="password-error" hidden></span>{{end}}
        <div class="field"><label for="username">用户名</label><input id="username" name="username" type="text" value="{{.Username}}" required autocomplete="username" autocapitalize="none" spellcheck="false" placeholder="请输入用户名" aria-describedby="username-help"><span id="username-help" class="field-hint">请输入已授权的面板账号</span></div>
        <div class="field"><label for="password">密码</label><div class="password-wrap"><input id="password" name="password" type="password" required autocomplete="current-password" placeholder="请输入密码" aria-describedby="password-error password-help"><button class="password-toggle" type="button" id="password-toggle" aria-label="显示密码" aria-pressed="false">显示</button></div><span id="password-help" class="field-hint" aria-live="polite"></span></div>
        <input type="hidden" name="fp" value="">
        <button class="submit-button" id="login-submit" type="submit">登录</button>
        <p class="submit-status" id="submit-status" role="status" aria-live="polite"></p>
        <p class="field-hint"><a href="/app">已登录？直接进入面板</a></p>
              </form>
      {{end}}
    </section>
    <p class="page-footer">请勿在共享设备上保存密码</p>
  </main>
  <script>(()=>{
    // Browser fingerprint for the Security Center: a hash of stable browser
    // traits, so a login from a new device can be flagged. Nothing here
    // identifies the person; it only distinguishes one browser from another.
    try{
      const n=navigator,sc=screen||{};
      const traits=[n.userAgent,n.language,(n.languages||[]).join(','),n.platform,n.hardwareConcurrency,n.deviceMemory,sc.width+'x'+sc.height+'x'+sc.colorDepth,Intl.DateTimeFormat().resolvedOptions().timeZone,n.maxTouchPoints].join('|');
      let h1=0x811c9dc5,h2=0x01000193;
      for(let i=0;i<traits.length;i++){const c=traits.charCodeAt(i);h1=Math.imul(h1^c,16777619);h2=Math.imul(h2^c,2246822507)}
      const fp=((h1>>>0).toString(16).padStart(8,'0')+(h2>>>0).toString(16).padStart(8,'0'));
      document.querySelectorAll('input[name="fp"]').forEach((input)=>{input.value=fp});
    }catch{}
  })();</script>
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
