package web

// v8LoginTemplate is the only browser login surface. It stays server-rendered
// so unauthenticated users can obtain a challenge before loading the app.
const v8LoginTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <meta name="referrer" content="same-origin">
  <title>登录 · Server Panel</title>
  <style>
    :root{font-family:Inter,"Segoe UI","Microsoft YaHei",system-ui,sans-serif;color:#152238;background:#f3f6fb;font-synthesis:none;text-rendering:optimizeLegibility;--ink:#152238;--muted:#68758b;--line:#dce3ed;--surface:#fff;--soft:#f6f8fc;--accent:#2463d3;--accent-hover:#1b52b7;--danger:#b42318;--focus:#4c88f4;--brand:#10233f;--brand-soft:#1d3b62}
    *{box-sizing:border-box}body{margin:0;min-width:320px;min-height:100vh;background:radial-gradient(ellipse at 12% 15%,#e7eef9 0,transparent 42%),var(--surface)}
    .shell{width:min(1240px,100%);min-height:100vh;margin:0 auto;padding:clamp(24px,5vw,72px);display:grid;grid-template-columns:minmax(0,1.1fr) minmax(360px,.9fr);gap:clamp(36px,7vw,112px);align-items:center}
    .brand{min-width:0;display:flex;flex-direction:column;justify-content:center}.brand-mark{display:flex;align-items:center;gap:13px;color:var(--ink);font-size:15px;font-weight:720;letter-spacing:.02em}.mark-icon{width:40px;height:40px;border:1px solid #cdd8e8;border-radius:12px;background:var(--surface);display:grid;place-items:center;color:var(--accent)}
    .brand h1{max-width:520px;margin:30px 0 12px;font-size:clamp(28px,3.3vw,42px);line-height:1.18;letter-spacing:-.035em;font-weight:680}.brand-copy{max-width:480px;margin:0;color:var(--muted);font-size:15px;line-height:1.8}.terminal-art{width:min(100%,520px);margin:34px 0 0;border:1px solid #284563;border-radius:14px;overflow:hidden;background:linear-gradient(145deg,#122741,#172f4d);box-shadow:0 20px 56px #10233f20}.terminal-bar{height:38px;padding:0 14px;display:flex;align-items:center;gap:7px;border-bottom:1px solid #ffffff18;color:#aabbd0;font-size:11px}.dot{width:7px;height:7px;border-radius:50%;background:#7892ad}.terminal-body{padding:20px 22px 22px;color:#c7d5e5;font:12px/1.9 ui-monospace,SFMono-Regular,Consolas,monospace}.prompt{color:#74b8ff}.tree-line{color:#80d3bb}.terminal-caption{margin-top:17px;color:#879db7;font:11px/1.5 Inter,"Segoe UI",sans-serif}
    .login-column{width:100%;max-width:420px;justify-self:end}.login-card{padding:clamp(24px,3.2vw,34px);border:1px solid var(--line);border-radius:16px;background:var(--surface);box-shadow:0 18px 52px #1522380d}.login-heading{margin:0 0 7px;font-size:23px;line-height:1.3;font-weight:680;letter-spacing:-.02em}.login-subtitle{margin:0 0 24px;color:var(--muted);font-size:13px;line-height:1.6}.form-error{margin:0 0 17px;padding:10px 12px;border:1px solid #f3c7c3;border-radius:9px;background:#fff5f4;color:var(--danger);font-size:13px;line-height:1.55}.field{display:grid;gap:7px;margin:17px 0}.field label,.captcha-label{color:var(--ink);font-size:13px;font-weight:620}.field input{width:100%;height:44px;padding:0 12px;border:1px solid #cbd5e2;border-radius:9px;background:var(--surface);color:var(--ink);font:inherit;outline:none;transition:border-color .15s,box-shadow .15s}.field input::placeholder{color:#96a1b1}.field input:focus{border-color:var(--focus);box-shadow:0 0 0 3px #4c88f426}.password-wrap{position:relative}.password-wrap input{padding-right:72px}.password-toggle{position:absolute;top:50%;right:8px;transform:translateY(-50%);border:0;background:transparent;color:var(--muted);padding:7px;font:inherit;font-size:12px;cursor:pointer}.password-toggle:focus-visible,.refresh-button:focus-visible,.submit-button:focus-visible{outline:3px solid #4c88f455;outline-offset:2px}
    .captcha-field{margin:18px 0 20px}.captcha-row{display:grid;grid-template-columns:minmax(0,1fr) 150px 38px;gap:8px;align-items:center;margin-top:8px}.captcha-input{min-width:0;height:44px;padding:0 12px;border:1px solid #cbd5e2;border-radius:9px;background:var(--surface);color:var(--ink);font:inherit;outline:none}.captcha-input:focus{border-color:var(--focus);box-shadow:0 0 0 3px #4c88f426}.captcha-image{display:block;width:150px;height:44px;object-fit:fill;border:1px solid var(--line);border-radius:8px;background:var(--soft)}.captcha-unavailable{width:150px;height:44px;border:1px dashed var(--line);border-radius:8px;display:grid;place-items:center;color:var(--muted);font-size:11px;text-align:center}.captcha-unavailable[hidden]{display:none}.refresh-button{width:38px;height:38px;display:grid;place-items:center;border:1px solid var(--line);border-radius:9px;background:var(--surface);color:var(--muted);cursor:pointer}.refresh-button:hover{background:var(--soft);color:var(--ink)}.captcha-hint{margin:7px 0 0;color:var(--muted);font-size:11px;line-height:1.5}.captcha-error{margin:7px 0 0;color:var(--danger);font-size:12px;line-height:1.45}.submit-button{width:100%;height:45px;border:0;border-radius:9px;background:var(--accent);color:#fff;font:inherit;font-size:14px;font-weight:650;cursor:pointer;transition:background .15s,transform .15s}.submit-button:hover:not(:disabled){background:var(--accent-hover)}.submit-button:active:not(:disabled){transform:translateY(1px)}.submit-button:disabled{opacity:.65;cursor:wait}.form-footer{margin:18px 0 0;color:var(--muted);font-size:11px;line-height:1.6;text-align:center}.brand-footer{margin-top:34px;color:var(--muted)}
    @media(max-width:850px){.shell{grid-template-columns:minmax(0,1fr) minmax(340px,.9fr);gap:28px;padding:28px}.brand h1{font-size:32px}.terminal-art{margin-top:24px}}
    @media(max-width:680px){body{background:var(--surface)}.shell{min-height:100svh;display:flex;flex-direction:column;justify-content:flex-start;gap:22px;padding:20px 18px 28px}.login-column{order:1;max-width:480px;margin:0 auto}.brand{order:2;width:100%;max-width:480px;margin:8px auto 0}.brand h1{margin:12px 0 6px;font-size:22px}.brand-copy{font-size:13px}.terminal-art{margin-top:14px}.terminal-body{padding:12px 16px;font-size:11px}.terminal-caption{display:none}.brand-footer{margin-top:15px}.brand-mark{font-size:14px}.mark-icon{width:34px;height:34px}.login-card{padding:24px 21px}.login-heading{font-size:21px}}
    @media(max-width:380px){.shell{padding:14px 12px 22px}.login-card{padding:20px 16px}.captcha-row{grid-template-columns:minmax(88px,1fr) 116px 36px;gap:6px}.captcha-image,.captcha-unavailable{width:116px;height:34px}.field input,.captcha-input{height:42px}}
    @media(prefers-color-scheme:dark){:root{color:#e6edf7;background:#0f1724;--ink:#e6edf7;--muted:#a3b0c2;--line:#2d3a4e;--surface:#141e2d;--soft:#192638;--accent:#4d8df0;--accent-hover:#3f7fe0;--danger:#ffb4ab;--focus:#75aaff}body{background:radial-gradient(ellipse at 12% 15%,#1a2c44 0,transparent 42%),var(--surface)}.mark-icon{border-color:#36465d}.field input,.captcha-input{border-color:#3a4960}.field input::placeholder{color:#8290a4}.form-error{border-color:#6c3b3e;background:#311f25;color:#ffb4ab}.captcha-image{border-color:#3a4960}.brand-footer{color:#a3b0c2}.terminal-art{box-shadow:0 20px 56px #0004}}
    @media(prefers-reduced-motion:reduce){*,*::before,*::after{scroll-behavior:auto!important;transition:none!important}}
  </style>
</head>
<body>
  <main class="shell">
    <section class="brand" aria-label="Server Panel">
      <div class="brand-mark"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><rect x="3.5" y="4" width="17" height="16" rx="3" stroke="currentColor" stroke-width="1.6"/><path d="m8 9 2.5 2.5L8 14M13 14h3" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span>SERVER PANEL</span></div>
      <h1>服务器运维工作台</h1>
      <p class="brand-copy">在一个清晰的工作区中连接主机、查看运行状态并管理日常运维任务。</p>
      <div class="terminal-art" aria-hidden="true">
        <div class="terminal-bar"><span class="dot"></span><span class="dot"></span><span class="dot"></span><span style="margin-left:7px">workspace · host</span></div>
        <div class="terminal-body"><div><span class="prompt">$</span> server-panel</div><div class="tree-line">├─ hosts</div><div class="tree-line">├─ workspace</div><div class="tree-line">└─ tasks</div><div style="margin-top:8px"><span class="prompt">$</span> _</div></div>
      </div>
      <div class="terminal-caption">统一查看主机、任务与服务状态</div>
      <div class="brand-footer">安全登录后继续使用已授权的运维功能</div>
    </section>
    <section class="login-column" aria-labelledby="login-title">
      <form class="login-card" method="post" action="/login" autocomplete="on">
        <h2 class="login-heading" id="login-title">登录控制台</h2>
        <p class="login-subtitle">使用你的面板账号继续</p>
        {{if .CredentialError}}<p id="password-error" class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{else}}<span id="password-error" hidden></span>{{end}}
        <div class="field"><label for="username">用户名</label><input id="username" name="username" type="text" value="{{.Username}}" required autocomplete="username" autocapitalize="none" spellcheck="false" aria-describedby="username-help"><span id="username-help" class="captcha-hint">请输入已授权的面板账号</span></div>
        <div class="field"><label for="password">密码</label><div class="password-wrap"><input id="password" name="password" type="password" required autocomplete="current-password" aria-describedby="password-error"><button class="password-toggle" type="button" id="password-toggle" aria-label="显示密码" aria-pressed="false">显示</button></div></div>
        <div class="captcha-field"><label class="captcha-label" for="captcha-answer">图形验证码</label><div class="captcha-row">
          {{if .CaptchaAvailable}}<input class="captcha-input" id="captcha-answer" name="captcha_answer" type="text" inputmode="text" pattern="[A-Za-z]{5}" maxlength="5" required autocomplete="off" autocapitalize="characters" spellcheck="false" aria-describedby="captcha-note captcha-error" placeholder="输入 5 个字母"><img class="captcha-image" id="captcha-image" src="/login/captcha?id={{.CaptchaID}}" alt="图形验证码，请识别图片中的 5 个字母"><span class="captcha-unavailable" id="captcha-unavailable-label" hidden>暂不可用</span><input type="hidden" id="captcha-challenge" name="captcha_challenge" value="{{.CaptchaID}}">{{else}}<input class="captcha-input" id="captcha-answer" name="captcha_answer" type="text" inputmode="text" maxlength="5" required autocomplete="off" aria-describedby="captcha-note captcha-error" placeholder="验证码不可用" disabled><img class="captcha-image" id="captcha-image" alt="图形验证码暂不可用" hidden><span class="captcha-unavailable" id="captcha-unavailable-label">暂不可用</span><input type="hidden" id="captcha-challenge" name="captcha_challenge" value="">{{end}}
          <button class="refresh-button" type="button" id="captcha-refresh" aria-label="刷新验证码" title="刷新验证码"><svg width="17" height="17" viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M20 7v5h-5M4 17v-5h5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/><path d="M5.6 9a7 7 0 0 1 11.8-2L20 9M4 15l2.6 2a7 7 0 0 0 11.8-2" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg></button>
        </div><p class="captcha-hint" id="captcha-note">输入图片中的 5 个字母；验证码限时有效且只能提交一次。</p><p class="captcha-error" id="captcha-error" role="status" aria-live="polite">{{.CaptchaError}}</p></div>
        <button class="submit-button" id="login-submit" type="submit" {{if not .CaptchaAvailable}}disabled{{end}}>登录</button>
        <p class="form-footer">登录受到保护。请勿在共享设备上保存密码。</p>
      </form>
    </section>
  </main>
  <script>
  (()=>{
    const form=document.querySelector('.login-card');
    const password=document.getElementById('password');
    const toggle=document.getElementById('password-toggle');
    const submit=document.getElementById('login-submit');
    const refresh=document.getElementById('captcha-refresh');
    const image=document.getElementById('captcha-image');
    const unavailableLabel=document.getElementById('captcha-unavailable-label');
    const challenge=document.getElementById('captcha-challenge');
    const answer=document.getElementById('captcha-answer');
    const error=document.getElementById('captcha-error');
    let sending=false; let imageURL='';
    toggle.addEventListener('click',()=>{const show=password.type==='password';password.type=show?'text':'password';toggle.textContent=show?'隐藏':'显示';toggle.setAttribute('aria-label',show?'隐藏密码':'显示密码');toggle.setAttribute('aria-pressed',String(show));password.focus()});
    form.addEventListener('submit',event=>{if(sending){event.preventDefault();return}if(!form.reportValidity())return;sending=true;submit.disabled=true;submit.textContent='正在验证…'});
    refresh.addEventListener('click',async()=>{refresh.disabled=true;error.textContent='正在获取新验证码…';try{const response=await fetch('/login/captcha/new',{method:'GET',cache:'no-store',credentials:'same-origin',headers:{'Accept':'image/png'}});if(!response.ok)throw new Error(response.status===429?'请求过于频繁，请稍后重试。':'验证码暂时不可用，请稍后重试。');const id=response.headers.get('X-Captcha-Challenge');if(!id)throw new Error('验证码响应无效，请重试。');const blob=await response.blob();const nextURL=URL.createObjectURL(blob);image.src=nextURL;try{await image.decode()}catch{URL.revokeObjectURL(nextURL);throw new Error('验证码图片加载失败，请稍后重试。')}if(imageURL)URL.revokeObjectURL(imageURL);imageURL=nextURL;image.hidden=false;unavailableLabel.hidden=true;image.alt='图形验证码，请识别图片中的 5 个字母';challenge.value=id;answer.disabled=false;answer.value='';submit.disabled=false;error.textContent='';answer.focus()}catch(err){error.textContent=err.message||'验证码暂时不可用，请稍后重试。'}finally{refresh.disabled=false}});
    image.addEventListener('error',()=>{error.textContent='验证码图片加载失败，请点击刷新后重试。';submit.disabled=true;answer.disabled=true});
    window.addEventListener('pagehide',()=>{if(imageURL)URL.revokeObjectURL(imageURL)});
  })();
  </script>
</body>
</html>`
