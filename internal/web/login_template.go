package web

import _ "embed"

// The sign-in surface stays server-rendered so it works before the app
// loads. loginHead is shared by the sign-in page and the QR approval page.

// backdropCSS is the backdrop themes, the same file as the panel's
// frontend/src/styles/backdrops.css (TestBackdropsMatchThePanel).
//
//go:embed backdrops.css
var backdropCSS string

func loginHead(title string) string {
	return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <meta name="referrer" content="same-origin">
  <meta name="theme-color" content="#f3f1ec" media="(prefers-color-scheme: light)">
  <meta name="theme-color" content="#191816" media="(prefers-color-scheme: dark)">
  <meta name="format-detection" content="telephone=no">
  <meta name="sp-theme" content="{{.Theme}}">
  <title>` + title + `</title>
  <script nonce="{{.Nonce}}">(()=>{let mode='system';try{const stored=localStorage.getItem('server-panel-theme');if(['light','dark','system'].includes(stored))mode=stored}catch{};const apply=()=>document.documentElement.classList.toggle('dark',mode==='dark'||mode==='system'&&matchMedia('(prefers-color-scheme: dark)').matches);apply();matchMedia('(prefers-color-scheme: dark)').addEventListener('change',apply);window.__spTheme=(next)=>{mode=next;try{localStorage.setItem('server-panel-theme',next)}catch{};apply()};window.__spThemeMode=()=>mode;
    // The theme and accent chosen under Settings → Appearance; without a
    // choice of its own this browser follows the panel default.
    try{const panelTheme=(document.querySelector('meta[name="sp-theme"]')||{}).content||'stone';try{localStorage.setItem('server-panel-panel-palette',panelTheme)}catch{};const prefs=JSON.parse(localStorage.getItem('server-panel-preferences')||'{}')||{};const palette=['stone','ocean','graphite','sakura','forest'].includes(prefs.palette)?prefs.palette:panelTheme;if(palette&&palette!=='stone')document.documentElement.dataset.palette=palette;const backdrops={shanshui:'style',ins:'style',nature:'style',aurora:'gradient',dusk:'gradient',frost:'glass',neon:'glass',mountains:'scenery',waves:'scenery',blueprint:'pattern',topo:'pattern'};if(backdrops[prefs.backdrop]){document.documentElement.dataset.backdrop=prefs.backdrop;document.documentElement.dataset.backdropKind=backdrops[prefs.backdrop];const own={shanshui:['s5','s7'],ins:['i1','id4'],nature:['n5','nd1']}[prefs.backdrop];if(own){const lib=/^(s([1-9]|1[0-2])|sd[1-4]|i([1-9]|1[0-2])|id[1-4]|n[1-9]|nd[1-8])$/;const url=(v,d)=>{const c=/^custom-([0-9a-f]{32})$/.exec(v||'');return c?'/backdrop-photos/'+c[1]:'/static/backdrops/'+(lib.test(v||'')?v:d)+'.webp'};const s=document.createElement('style');s.textContent=':root{--bd-photo:url("'+url(prefs.photo,own[0])+'")}:root.dark{--bd-photo:url("'+url(prefs.photoDark,own[1])+'")}';document.head.appendChild(s)}}
    const accents={sage:['#5b7f6a','#86ab95'],blue:['#3f6fb5','#7fa6e0'],indigo:['#5a5fc4','#9a9de8'],teal:['#2f7f86','#6fb8be'],amber:['#a8742a','#d9aa62'],rose:['#b04f63','#e08c9c'],slate:['#55606e','#9aa5b3']};const legacy=!('palette' in prefs)&&prefs.accent==='sage';const pick=legacy?null:accents[prefs.accent];if(pick){const s=document.createElement('style');s.textContent=':root:root:root{--accent:'+pick[0]+';--accent-soft:'+pick[0]+'1f}:root.dark:root:root{--accent:'+pick[1]+';--accent-soft:'+pick[1]+'26}';document.head.appendChild(s)}}catch{}
  })();</script>
  <style>
    :root{font-family:"PingFang SC","Microsoft YaHei","Hiragino Sans GB",Inter,"Segoe UI",system-ui,sans-serif;font-synthesis:none;-webkit-font-smoothing:antialiased;--ink:#2b2a26;--muted:#7c786e;--line:#e4e0d6;--surface:#fbfaf7;--page:#f3f1ec;--field:#ffffff;--field-line:#d9d4c8;--accent:#5b7f6a;--accent-ink:#ffffff;--accent-soft:#5b7f6a1a;--danger:#b5483b;--warn:#a8742a;--ok:#4f8a5f;--shadow:0 1px 2px rgba(60,50,30,.05),0 18px 40px -18px rgba(60,50,30,.18);color:var(--ink);background:var(--page)}
    :root.dark{--ink:#e6e2da;--muted:#a29c90;--line:#34312b;--surface:#22201c;--page:#191816;--field:#1d1b18;--field-line:#3c3831;--accent:#86ab95;--accent-ink:#13201a;--accent-soft:#86ab9524;--danger:#e6948a;--warn:#d9aa62;--ok:#8cc49c;--shadow:0 1px 2px rgba(0,0,0,.3),0 18px 40px -18px rgba(0,0,0,.6);color:var(--ink);background:var(--page)}
    *{box-sizing:border-box}body{margin:0;min-width:320px;min-height:100vh;background:var(--page)}
    a{color:var(--accent)}
    .topbar{position:fixed;top:14px;right:16px;display:flex;gap:6px;z-index:2}
    .chip{height:32px;padding:0 11px;border:1px solid var(--line);border-radius:999px;background:var(--surface);color:var(--muted);font:inherit;font-size:12.5px;font-weight:600;cursor:pointer;display:inline-flex;align-items:center;gap:6px}.chip:hover{color:var(--accent);border-color:color-mix(in srgb,var(--accent) 40%,var(--line))}
    .shell{min-height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:20px;padding:56px 16px 28px}
    .layout{width:100%;max-width:980px;display:grid;grid-template-columns:1.05fr 1fr;border:1px solid var(--line);border-radius:24px;background:var(--surface);box-shadow:var(--shadow);overflow:hidden}
    .intro{position:relative;padding:36px 34px;background:linear-gradient(160deg,color-mix(in srgb,var(--accent) 13%,var(--surface)),var(--surface) 70%);border-right:1px solid var(--line);display:flex;flex-direction:column;gap:22px}
    .brand{display:flex;align-items:center;gap:12px}.mark-icon{width:42px;height:42px;border-radius:13px;display:grid;place-items:center;color:var(--accent-ink);background:var(--accent);flex:none}
    .brand-name{display:grid;gap:2px}.brand-name b{font-size:16px;font-weight:650;letter-spacing:-.01em}.brand-name span{font-size:12.5px;color:var(--muted)}
    .intro h1{margin:4px 0 0;font-size:24px;line-height:1.35;font-weight:650;letter-spacing:-.02em}.intro p.lead{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
    .features{display:grid;grid-template-columns:1fr 1fr;gap:10px;margin:0;padding:0;list-style:none}
    .features li{display:flex;gap:9px;align-items:flex-start;padding:10px 11px;border:1px solid var(--line);border-radius:14px;background:color-mix(in srgb,var(--surface) 75%,transparent);font-size:12.5px;line-height:1.5;color:var(--muted)}.features b{display:block;color:var(--ink);font-size:13px;font-weight:600}
    .features svg{flex:none;margin-top:2px;color:var(--accent)}
    .facts{margin-top:auto;display:grid;gap:7px;font-size:12.5px;color:var(--muted)}.facts div{display:flex;justify-content:space-between;gap:12px;padding-top:7px;border-top:1px dashed var(--line)}.facts b{color:var(--ink);font-weight:600;font-variant-numeric:tabular-nums}
    .dot{display:inline-block;width:7px;height:7px;border-radius:50%;margin-right:6px;vertical-align:1px;background:var(--ok)}.dot.warn{background:var(--warn)}
    .login-column{padding:34px 34px 26px;display:flex;flex-direction:column}
    .notice{margin:0 0 16px;padding:10px 12px;border:1px solid color-mix(in srgb,var(--accent) 35%,transparent);border-radius:12px;background:var(--accent-soft);font-size:13px;line-height:1.6;white-space:pre-line}.notice.warn{border-color:color-mix(in srgb,var(--warn) 45%,transparent);background:color-mix(in srgb,var(--warn) 12%,transparent)}
    .tabs{display:flex;gap:4px;padding:4px;margin:0 0 18px;border-radius:12px;background:color-mix(in srgb,var(--line) 55%,transparent)}.tabs button{flex:1;height:34px;border:0;border-radius:9px;background:transparent;color:var(--muted);font:inherit;font-size:13px;font-weight:600;cursor:pointer}.tabs button[aria-selected="true"]{background:var(--surface);color:var(--ink);box-shadow:0 1px 2px rgba(0,0,0,.08)}
    .login-heading{margin:0 0 6px;font-size:22px;line-height:1.3;font-weight:650;letter-spacing:-.015em}.login-subtitle{margin:0 0 16px;color:var(--muted);font-size:14px;line-height:1.6}
    .form-error{margin:0 0 14px;padding:10px 12px;border:1px solid color-mix(in srgb,var(--danger) 35%,transparent);border-radius:12px;background:color-mix(in srgb,var(--danger) 8%,transparent);color:var(--danger);font-size:13px;line-height:1.55}
    .field{display:grid;gap:6px;margin:13px 0}.field label{font-size:13px;font-weight:600}.field input{width:100%;height:44px;padding:0 14px;border:1px solid var(--field-line);border-radius:12px;background:var(--field);color:var(--ink);font:inherit;font-size:14px;outline:none;transition:border-color .15s,box-shadow .15s}.field input::placeholder{color:var(--muted);opacity:.8}.field input:focus{border-color:var(--accent);box-shadow:0 0 0 4px var(--accent-soft)}
    .password-wrap{position:relative}.password-wrap input{padding-right:70px}.password-toggle{position:absolute;top:50%;right:6px;transform:translateY(-50%);border:0;border-radius:8px;background:transparent;color:var(--muted);padding:7px 10px;font:inherit;font-size:12px;font-weight:600;cursor:pointer}.password-toggle:hover{background:var(--accent-soft);color:var(--accent)}.password-toggle:focus-visible,.submit-button:focus-visible,.chip:focus-visible,.tabs button:focus-visible{outline:3px solid var(--accent-soft);outline-offset:2px}
    .row{display:flex;align-items:center;justify-content:space-between;gap:10px;margin:4px 0 2px;font-size:13px;color:var(--muted)}.row label{display:inline-flex;align-items:center;gap:7px;cursor:pointer}.row input{accent-color:var(--accent);width:15px;height:15px}
    .link{border:0;background:none;padding:0;color:var(--accent);font:inherit;font-size:13px;font-weight:600;cursor:pointer}.link:hover{text-decoration:underline}
    .submit-button{width:100%;height:46px;margin-top:12px;border:0;border-radius:12px;background:var(--accent);color:var(--accent-ink);font:inherit;font-size:15px;font-weight:600;cursor:pointer;transition:filter .15s,transform .15s}.submit-button:hover:not(:disabled){filter:brightness(1.06)}.submit-button:active:not(:disabled){transform:translateY(1px)}.submit-button:disabled{opacity:.7;cursor:wait}
.submit-button.alt{background:transparent;color:var(--ink);border:1px solid var(--field-line)}
.sso-button{display:flex;align-items:center;justify-content:center;box-sizing:border-box;text-decoration:none}
    .secondary-button{background:transparent;color:var(--ink);border:1px solid var(--field-line)}
    .field-hint{font-size:12px;line-height:1.55;color:var(--muted)}.field-hint a{text-decoration:none;font-weight:600}.field-hint a:hover{text-decoration:underline}.field-error{color:var(--danger)}.caps{color:var(--warn);font-weight:600}.field input[aria-invalid="true"]{border-color:var(--danger)}.submit-status{min-height:1.4em;margin:8px 0 0;font-size:12px;color:var(--muted)}
    .help{margin:12px 0 0;padding:12px 13px;border:1px solid var(--line);border-radius:12px;background:var(--field);font-size:12.5px;line-height:1.7;color:var(--muted)}.help b{color:var(--ink)}.help code{padding:1px 5px;border-radius:6px;background:var(--accent-soft);color:var(--ink);font-size:12px}
    .qr-panel{display:grid;justify-items:center;gap:12px;text-align:center}.qr-box{position:relative;width:208px;height:208px;padding:12px;border:1px solid var(--line);border-radius:18px;background:#fff;display:grid;place-items:center}.qr-box svg{width:184px;height:184px}.qr-box .qr-mask{position:absolute;inset:0;border-radius:18px;display:grid;place-items:center;gap:8px;align-content:center;background:color-mix(in srgb,var(--surface) 92%,transparent);font-size:13px;color:var(--ink)}
    .qr-number{font-size:30px;font-weight:700;letter-spacing:.08em;color:var(--accent);font-variant-numeric:tabular-nums}.qr-steps{margin:0;padding:0 0 0 18px;text-align:left;font-size:12.5px;line-height:1.75;color:var(--muted)}
    .card-footer{margin-top:auto;padding-top:16px;border-top:1px solid var(--line);display:flex;flex-wrap:wrap;gap:6px 14px;color:var(--muted);font-size:12px;line-height:1.6}
    .page-footer{display:flex;flex-wrap:wrap;justify-content:center;gap:4px 14px;color:var(--muted);font-size:12px}.page-footer a{color:var(--muted);text-decoration:none}.page-footer a:hover{color:var(--accent)}
    .single{width:100%;max-width:420px;border:1px solid var(--line);border-radius:22px;background:var(--surface);box-shadow:var(--shadow);padding:30px}
    .choices{display:flex;gap:10px;justify-content:center;margin:14px 0}.choices label{position:relative}.choices input{position:absolute;opacity:0}.choices span{display:grid;place-items:center;width:72px;height:56px;border:1px solid var(--field-line);border-radius:14px;font-size:22px;font-weight:700;cursor:pointer;font-variant-numeric:tabular-nums}.choices input:checked+span{border-color:var(--accent);background:var(--accent-soft);color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}.choices input:focus-visible+span{outline:3px solid var(--accent-soft)}
    .kv{display:grid;grid-template-columns:auto 1fr;gap:6px 14px;margin:14px 0;padding:12px 14px;border:1px solid var(--line);border-radius:12px;font-size:13px}.kv dt{color:var(--muted)}.kv dd{margin:0;font-weight:600;word-break:break-all}
    .actions{display:grid;grid-template-columns:1fr 1fr;gap:10px}
    [hidden]{display:none!important}
    /* A backdrop theme chosen in the panel replaces the living background. */
    :root{--bd-a:var(--accent);--bd-p:var(--page)}
    html[data-backdrop] .bg{display:none}
    html[data-backdrop-kind="glass"] .layout,html[data-backdrop-kind="glass"] .single{background:color-mix(in srgb,var(--surface) 66%,transparent)}
` + backdropCSS + `
    /* Living background: slow aurora glows in the theme accent, a faint dot
       grid and a drifting node network. Calm by design; off for reduced motion. */
    .bg{position:fixed;inset:0;z-index:0;overflow:hidden;pointer-events:none}
    .bg .glow{position:absolute;border-radius:50%;filter:blur(64px);opacity:.75;will-change:transform}
    .bg .g1{width:46vmax;height:46vmax;left:-12vmax;top:-14vmax;background:color-mix(in srgb,var(--accent) 48%,transparent);animation:drift1 26s ease-in-out infinite alternate}
    .bg .g2{width:40vmax;height:40vmax;right:-14vmax;bottom:-16vmax;background:color-mix(in srgb,var(--accent) 26%,#7a8cff 14%);animation:drift2 32s ease-in-out infinite alternate}
    .bg .g3{width:28vmax;height:28vmax;left:42%;top:56%;background:color-mix(in srgb,var(--warn) 22%,transparent);opacity:.35;animation:drift3 38s ease-in-out infinite alternate}
    :root.dark .bg .glow{opacity:.38}
    .bg .grid{position:absolute;inset:0;background-image:radial-gradient(color-mix(in srgb,var(--ink) 16%,transparent) 1px,transparent 1.2px);background-size:26px 26px;-webkit-mask-image:radial-gradient(ellipse at 50% 45%,#000 0,transparent 72%);mask-image:radial-gradient(ellipse at 50% 45%,#000 0,transparent 72%);opacity:.5}
    .bg canvas{position:absolute;inset:0;width:100%;height:100%}
    @keyframes drift1{to{transform:translate(14vmax,10vmax) scale(1.12)}}
    @keyframes drift2{to{transform:translate(-12vmax,-9vmax) scale(1.08)}}
    @keyframes drift3{to{transform:translate(-18vmax,-14vmax) scale(1.2)}}
    .shell{position:relative;z-index:1}
    .topbar{z-index:3}
    .layout,.single{background:color-mix(in srgb,var(--surface) 84%,transparent);-webkit-backdrop-filter:blur(18px) saturate(1.2);backdrop-filter:blur(18px) saturate(1.2);animation:rise .6s cubic-bezier(.2,.7,.2,1) both}
    @keyframes rise{from{opacity:0;transform:translateY(14px) scale(.985)}}
    @media(max-width:880px){.layout{grid-template-columns:1fr}.intro{border-right:0;border-bottom:1px solid var(--line);padding:24px 22px;gap:16px}.features{display:none}.intro h1{font-size:19px}.login-column{padding:24px 22px 20px}.shell{justify-content:flex-start;padding-top:60px}}
    /* Panel themes (Settings → Appearance), mirrored from the app. */
    :root[data-palette="ocean"]{--page:#eef2f6;--surface:#f9fbfc;--ink:#1d2530;--muted:#5e6a79;--line:#d8dfe7;--field:#ffffff;--field-line:#bfc8d3;--accent:#2b6fba;--accent-ink:#ffffff;--accent-soft:#2b6fba1f;color:var(--ink);background:var(--page)}
    :root.dark[data-palette="ocean"]{--page:#101620;--surface:#171e29;--ink:#dfe6ee;--muted:#97a3b2;--line:#283141;--field:#131a24;--field-line:#374255;--accent:#5ca3eb;--accent-ink:#0d1726;--accent-soft:#5ca3eb26;color:var(--ink);background:var(--page)}
    :root[data-palette="graphite"]{--page:#f1f2f3;--surface:#fdfdfd;--ink:#1f2228;--muted:#60646c;--line:#d9dbdf;--field:#ffffff;--field-line:#bfc2c8;--accent:#257e7a;--accent-ink:#ffffff;--accent-soft:#257e7a1f;color:var(--ink);background:var(--page)}
    :root.dark[data-palette="graphite"]{--page:#131416;--surface:#1b1c1f;--ink:#e4e5e8;--muted:#9a9da4;--line:#2e3034;--field:#17181b;--field-line:#3f4247;--accent:#45c1b5;--accent-ink:#082120;--accent-soft:#45c1b526;color:var(--ink);background:var(--page)}
    :root[data-palette="sakura"]{--page:#f7f0f1;--surface:#fdf9fa;--ink:#30262a;--muted:#78676b;--line:#e9dadd;--field:#ffffff;--field-line:#d3c3c6;--accent:#bd4263;--accent-ink:#ffffff;--accent-soft:#bd42631f;color:var(--ink);background:var(--page)}
    :root.dark[data-palette="sakura"]{--page:#191416;--surface:#231c1f;--ink:#ecdfe2;--muted:#ab9aa0;--line:#372d31;--field:#1d1719;--field-line:#4a3f43;--accent:#e8889f;--accent-ink:#2a0f17;--accent-soft:#e8889f26;color:var(--ink);background:var(--page)}
    :root[data-palette="forest"]{--page:#f4f4ee;--surface:#fcfcf8;--ink:#1b2721;--muted:#59685e;--line:#dcdecf;--field:#ffffff;--field-line:#c3c6b3;--accent:#bf6c17;--accent-ink:#ffffff;--accent-soft:#bf6c171f;color:var(--ink);background:var(--page)}
    :root.dark[data-palette="forest"]{--page:#111814;--surface:#18211c;--ink:#e3e5d9;--muted:#9da293;--line:#29332e;--field:#141c18;--field-line:#3a4640;--accent:#ecaa48;--accent-ink:#271704;--accent-soft:#ecaa4826;color:var(--ink);background:var(--page)}
    .mobile-facts{display:none}
    /* Phones: the form comes first and fills the screen; 16px text keeps iOS
       from zooming into the fields; QR sign-in (meant for computers) hides. */
    @media(max-width:600px){
      body{-webkit-tap-highlight-color:transparent}
      button,a,label,input{touch-action:manipulation}
      .topbar{position:absolute;top:calc(env(safe-area-inset-top) + 12px);right:14px}
      .shell{padding:0;gap:0;justify-content:flex-start;min-height:100dvh}
      .layout{display:flex;flex-direction:column;border:0;border-radius:0;box-shadow:none;min-height:calc(100dvh - 46px);background:var(--surface)}
      .intro{padding:calc(env(safe-area-inset-top) + 16px) 18px 6px;gap:0;background:var(--surface);border-bottom:0}
      .intro > div:not(.brand),.intro .features,.intro .facts{display:none}
      .login-column{flex:1;padding:14px 18px 18px}
      .tabs,#qr-pane{display:none!important}
      #password-pane{display:block!important}
      .login-heading{font-size:24px}.login-subtitle{margin-bottom:12px}
      .field{margin:12px 0}.field input{height:50px;font-size:16px;border-radius:14px}
      .password-toggle{padding:10px 12px;font-size:13px}
      .row{margin:8px 0 4px;font-size:14px}.row input{width:18px;height:18px}.link{font-size:14px;padding:6px 0}
      .submit-button{height:52px;font-size:16px;border-radius:14px}
      .notice{font-size:13.5px}
      .card-footer{flex-direction:column;gap:4px}
      .mobile-facts{display:flex;flex-wrap:wrap;gap:4px 10px}
      .page-footer{padding:12px 16px calc(env(safe-area-inset-bottom) + 12px);background:var(--surface);width:100%}
      .single{border:0;border-radius:0;box-shadow:none;min-height:100dvh;padding:calc(env(safe-area-inset-top) + 24px) 18px calc(env(safe-area-inset-bottom) + 24px)}
      .choices span{width:84px;height:62px;font-size:24px}
      .actions .submit-button{height:52px}
    }
    @media(prefers-reduced-motion:reduce){*,*::before,*::after{transition:none!important;animation:none!important}}
  </style>
</head>`
}

const v8LoginBody = `
<body>
  <div class="bg" aria-hidden="true"><span class="glow g1"></span><span class="glow g2"></span><span class="glow g3"></span><span class="grid"></span><canvas id="bg-net"></canvas></div>
  <div class="topbar">
    <button class="chip" type="button" id="lang-toggle" aria-label="Switch language">EN</button>
    <button class="chip" type="button" id="theme-toggle" aria-label="Theme"><span id="theme-label">自动</span></button>
  </div>
  <main class="shell">
    <div class="layout">
      <section class="intro" aria-label="{{.PanelName}}">
        <div class="brand">
          <span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><path d="m12 3 8.5 4.5L12 12 3.5 7.5 12 3Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><path d="m3.5 12 8.5 4.5 8.5-4.5M3.5 16.5 12 21l8.5-4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
          <span class="brand-name"><b>{{.PanelName}}</b><span data-t="tagline">轻量 · 简单 · 稳定</span></span>
        </div>
        <div>
          <h1>{{if .Title}}{{.Title}}{{else}}<span data-t="hero">一个面板，管好你所有的服务器</span>{{end}}</h1>
          <p class="lead">{{if .Subtitle}}{{.Subtitle}}{{else}}<span data-t="lead">主机监控、网站与证书、数据库、应用一键部署、安全防护和 AI 运维助手，都在这里。</span>{{end}}</p>
        </div>
        <ul class="features">
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg><span><b data-t="f1">主机与监控</b><span data-t="f1d">实时指标、告警与历史趋势</span></span></li>
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg><span><b data-t="f2">网站与证书</b><span data-t="f2d">站点、反向代理、自动续期 SSL</span></span></li>
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><ellipse cx="12" cy="5.5" rx="7.5" ry="2.5"/><path d="M4.5 5.5v13c0 1.4 3.4 2.5 7.5 2.5s7.5-1.1 7.5-2.5v-13M4.5 12c0 1.4 3.4 2.5 7.5 2.5s7.5-1.1 7.5-2.5"/></svg><span><b data-t="f3">数据库与备份</b><span data-t="f3d">一键备份、校验与恢复</span></span></li>
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 3 4 7v10l8 4 8-4V7l-8-4Z"/><path d="m4 7 8 4 8-4M12 11v10"/></svg><span><b data-t="f4">应用一键部署</b><span data-t="f4d">软件市场、Docker 与 K8s</span></span></li>
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 3 5 6v6c0 4.2 3 7.6 7 9 4-1.4 7-4.8 7-9V6l-7-3Z"/><path d="m9 12 2 2 4-4"/></svg><span><b data-t="f5">安全中心</b><span data-t="f5d">防火墙、入侵检测、漏洞扫描</span></span></li>
          <li><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 3v3M12 18v3M3 12h3M18 12h3"/><circle cx="12" cy="12" r="5"/></svg><span><b data-t="f6">AI 运维助手</b><span data-t="f6d">诊断、修复，风险操作需你授权</span></span></li>
        </ul>
        <div class="facts" id="facts" data-server-time="{{.ServerTime}}">
          <div><span data-t="conn">连接</span><b>{{if .Secure}}<span class="dot"></span><span data-t="secure">HTTPS 加密</span>{{else}}<span class="dot warn"></span><span data-t="insecure">HTTP 未加密</span>{{end}}</b></div>
          {{if .ClientIP}}<div><span data-t="addr">你的地址</span><b>{{.ClientIP}}</b></div>{{end}}
          <div><span data-t="time">服务器时间</span><b><span id="server-clock">—</span> {{.Zone}}</b></div>
          {{if .Version}}<div><span data-t="version">面板版本</span><b>{{.Version}}</b></div>{{end}}
        </div>
      </section>

      <section class="login-column" aria-labelledby="login-title">
        {{if .Notice}}<p class="notice{{if .NoticeWarn}} warn{{end}}" role="note">{{.Notice}}</p>{{end}}
        {{if .MFAToken}}
        <form class="login-card" method="post" action="/login" autocomplete="off" data-mode="mfa">
          <h2 class="login-heading" id="login-title" data-t="mfaTitle">输入验证码</h2>
          <p class="login-subtitle"><span data-t="mfaLead1">账号</span> <strong>{{.Username}}</strong> <span data-t="mfaLead2">已开启两步验证，请输入身份验证器应用中的 6 位数字。</span></p>
          {{if .CredentialError}}<p class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{end}}
          <input type="hidden" name="mfa_token" value="{{.MFAToken}}">
          <input type="hidden" name="username" value="{{.Username}}">
          <input type="hidden" name="remember" value="{{if .Remember}}1{{end}}">
          <input type="hidden" name="fp" value="">
          <div class="field"><label for="mfa-code" data-t="code">验证码</label><input id="mfa-code" name="code" type="text" inputmode="numeric" enterkeyhint="go" maxlength="16" required autocomplete="one-time-code" autocapitalize="off" spellcheck="false" placeholder="123456"></div>
          <p class="field-hint"><button class="link" type="button" id="use-recovery" aria-pressed="false" data-t="useRecovery" data-alt="改用验证器上的验证码" data-label="恢复码">手机不在身边？改用恢复码</button></p>
          {{if .PasskeyMFA}}<p class="field-hint"><button class="link" type="button" id="passkey-mfa" hidden data-t="passkeyMFA">改用 Passkey 验证</button></p><p class="submit-status" id="passkey-status" role="status" aria-live="polite" hidden></p>{{end}}
          <button class="submit-button" id="login-submit" type="submit" data-t="verify">验证并登录</button>
          <p class="field-hint"><a href="/login" data-t="back">返回重新输入账号密码</a> · <span data-t="mfaHint">验证码 5 分钟内有效。验证器和恢复码都丢失时，请联系管理员重置两步验证。</span></p>
        </form>
        {{else}}
        {{if .QRLogin}}<div class="tabs" role="tablist"><button type="button" role="tab" id="tab-password" aria-selected="true" aria-controls="password-pane" data-t="tabPassword">账号登录</button><button type="button" role="tab" id="tab-qr" aria-selected="false" aria-controls="qr-pane" data-t="tabQR">扫码登录</button></div>{{end}}
        <div id="password-pane" role="tabpanel">
          <form class="login-card" method="post" action="/login" autocomplete="on">
            <h2 class="login-heading" id="login-title" data-t="welcome">欢迎回来</h2>
            <p class="login-subtitle" data-t="welcomeLead">登录后管理你的服务器</p>
            {{if .CredentialError}}<p id="password-error" class="form-error" role="alert" aria-live="polite">{{.CredentialError}}</p>{{else}}<span id="password-error" hidden></span>{{end}}
            <div class="field"><label for="username" data-t="user">用户名</label><input id="username" name="username" type="text" value="{{.Username}}" required autocomplete="username" enterkeyhint="next" autocapitalize="none" spellcheck="false" placeholder="请输入用户名" aria-describedby="username-help"><span id="username-help" class="field-hint" data-t="{{if .Directory}}userHelpDir{{else}}userHelp{{end}}">{{if .Directory}}面板账号或公司目录（LDAP）账号都可以{{else}}请输入已授权的面板账号{{end}}</span></div>
            <div class="field"><label for="password" data-t="pass">密码</label><div class="password-wrap"><input id="password" name="password" type="password" required autocomplete="current-password" enterkeyhint="go" placeholder="请输入密码" aria-describedby="password-error password-help"><button class="password-toggle" type="button" id="password-toggle" aria-label="显示密码" aria-pressed="false" data-t="show">显示</button></div><span id="password-help" class="field-hint" aria-live="polite"></span></div>
            <div class="row">
              <label><input type="checkbox" id="remember-user"><span data-t="rememberUser">记住用户名</span></label>
              <button class="link" type="button" id="forgot-toggle" aria-expanded="false" aria-controls="forgot-help" data-t="forgot">忘记密码？</button>
            </div>
            {{if .RememberOn}}<div class="row"><label><input type="checkbox" name="remember" value="1" id="remember-me" checked><span data-t="rememberMe">保持登录（关闭浏览器后仍然有效）</span></label></div>{{end}}
            <div class="help" id="forgot-help" hidden>
              {{if .MailReset}}<a href="` + forgotPasswordPath + `" data-t="forgotMail">通过邮箱重置密码</a><br>{{end}}
              <span data-t="forgotA">也可以请面板管理员在「设置 → 成员」中为你重置密码</span>{{if .Contact}}：<b>{{.Contact}}</b>{{end}}。<br>
              <span data-t="forgotB">管理员本人无法登录时，请在服务器上用面板管理工具重置：</span><br><code>sudo /opt/server-panel/current/server-panel-admin reset-password 用户名</code><br>
              <span data-t="forgotC">连续输错会按安全策略临时锁定当前地址，锁定期间请勿反复尝试。</span>
            </div>
            <input type="hidden" name="fp" value="">
            <button class="submit-button" id="login-submit" type="submit" data-t="signin">登录</button>
            {{if .Passkey}}<button class="submit-button alt" type="button" id="passkey-signin" hidden data-t="passkey">使用 Passkey 登录</button>{{end}}
            {{if .SSOName}}<a class="submit-button alt sso-button" id="sso-signin" href="` + ssoStartPath + `" rel="nofollow"><span data-t="ssoA">使用</span>&nbsp;{{.SSOName}}&nbsp;<span data-t="ssoB">登录</span></a>{{end}}
            <p class="submit-status" id="submit-status" role="status" aria-live="polite"></p>
          </form>
        </div>
        {{if .QRLogin}}
        <div id="qr-pane" role="tabpanel" hidden>
          <div class="qr-panel">
            <h2 class="login-heading" data-t="qrTitle">用已登录的手机扫码</h2>
            <div class="qr-box"><div id="qr-code" aria-label="QR"></div><div class="qr-mask" id="qr-mask"><span id="qr-mask-text" data-t="qrLoading">正在生成二维码…</span><button class="link" type="button" id="qr-refresh" hidden data-t="qrRefresh">刷新二维码</button></div></div>
            <div><div class="field-hint" data-t="qrPick">手机上请选择这个数字</div><div class="qr-number" id="qr-number">--</div></div>
            <ol class="qr-steps"><li data-t="qrS1">在手机浏览器登录本面板（同一账号）</li><li data-t="qrS2">用手机相机或浏览器扫描二维码</li><li data-t="qrS3">核对来源地址，选择上面的数字并确认</li></ol>
            <p class="submit-status" id="qr-status" role="status" aria-live="polite"></p>
          </div>
        </div>
        {{end}}
        {{end}}
        <div class="card-footer">
          <span class="mobile-facts">{{if .Secure}}<span><span class="dot"></span><span data-t="secure">HTTPS 加密</span></span>{{else}}<span><span class="dot warn"></span><span data-t="insecure">HTTP 未加密</span></span>{{end}}{{if .ClientIP}}<span><span data-t="addr">你的地址</span> {{.ClientIP}}</span>{{end}}{{if .Version}}<span>{{.Version}}</span>{{end}}</span>
          <span data-t="tip">请勿在共享设备上保存密码</span>
          {{if .Contact}}<span><span data-t="contact">联系管理员</span>：{{.Contact}}</span>{{end}}
        </div>
      </section>
    </div>
    <footer class="page-footer">
      <span>© {{.Year}} {{.PanelName}}</span>
      {{if .ICP}}<a href="https://beian.miit.gov.cn/" target="_blank" rel="noopener noreferrer">{{.ICP}}</a>{{end}}
    </footer>
  </main>
  <script src="/login/qrcode.js" defer></script>
  {{if or .Passkey .PasskeyMFA}}<script src="/login/passkey.js" defer></script>{{end}}
  <script nonce="{{.Nonce}}">(()=>{
    // Browser fingerprint for the Security Center: a hash of stable browser
    // traits, so a login from a new device can be flagged. Nothing here
    // identifies the person; it only distinguishes one browser from another.
    try{
      const n=navigator,sc=screen||{};
      const traits=[n.userAgent,n.language,(n.languages||[]).join(','),n.platform,n.hardwareConcurrency,n.deviceMemory,sc.width+'x'+sc.height+'x'+sc.colorDepth,Intl.DateTimeFormat().resolvedOptions().timeZone,n.maxTouchPoints].join('|');
      let h1=0x811c9dc5,h2=0x01000193;
      for(let i=0;i<traits.length;i++){const c=traits.charCodeAt(i);h1=Math.imul(h1^c,16777619);h2=Math.imul(h2^c,2246822507)}
      window.__spFP=((h1>>>0).toString(16).padStart(8,'0')+(h2>>>0).toString(16).padStart(8,'0'));
      document.querySelectorAll('input[name="fp"]').forEach((input)=>{input.value=window.__spFP});
    }catch{}
  })();</script>
  <script nonce="{{.Nonce}}">
  (()=>{
    const store={get:(k)=>{try{return localStorage.getItem(k)}catch{return null}},set:(k,v)=>{try{v===null?localStorage.removeItem(k):localStorage.setItem(k,v)}catch{}}};
    // Language: the same switch the app uses.
    const en={tagline:'Light · simple · steady',hero:'One panel for all your servers',lead:'Host monitoring, websites and certificates, databases, one-click apps, security and an AI operations assistant in one place.',f1:'Hosts & monitoring',f1d:'Live metrics, alerts and history',f2:'Websites & SSL',f2d:'Sites, reverse proxies, auto-renewing SSL',f3:'Databases & backups',f3d:'One-click backup, verify and restore',f4:'One-click apps',f4d:'App market, Docker and K8s',f5:'Security center',f5d:'Firewall, intrusion detection, scans',f6:'AI assistant',f6d:'Diagnoses and fixes; risky steps need you',conn:'Connection',secure:'HTTPS encrypted',insecure:'HTTP, not encrypted',addr:'Your address',time:'Server time',version:'Version',mfaTitle:'Enter the code',mfaLead1:'Account',mfaLead2:'uses two-factor authentication. Enter the 6 digits from your authenticator app.',code:'Code',verify:'Verify and sign in',back:'Back to username and password',mfaHint:'Codes are valid for 5 minutes. If you lost both your authenticator and your recovery codes, ask an administrator to reset two-factor authentication.',useRecovery:'No phone at hand? Use a recovery code',useCode:'Use the authenticator code',passkey:'Sign in with a passkey',passkeyMFA:'Use a passkey instead',codeRecovery:'Recovery code',tabPassword:'Password',tabQR:'QR code',welcome:'Welcome back',welcomeLead:'Sign in to manage your servers',user:'Username',userHelp:'Use the panel account you were given',userHelpDir:'A panel account or your company directory (LDAP) account',ssoA:'Sign in with',ssoB:' ',pass:'Password',show:'Show',hide:'Hide',rememberUser:'Remember username',forgot:'Forgot password?',forgotMail:'Reset it by email',rememberMe:'Keep me signed in (survives closing the browser)',forgotA:'Or ask a panel administrator to reset your password under Settings → Members',forgotB:'If the administrator cannot sign in, reset it on the server with the panel admin tool:',forgotC:'Repeated failures lock your address for a while under the security policy; please do not keep retrying.',signin:'Sign in',qrTitle:'Scan with a phone that is signed in',qrLoading:'Creating the QR code…',qrRefresh:'Refresh QR code',qrPick:'On the phone, pick this number',qrS1:'Sign in to this panel in your phone browser (same account)',qrS2:'Scan the code with the camera or the browser',qrS3:'Check the address, pick the number above and approve',tip:'Do not save passwords on shared devices',contact:'Contact'};
    const zh={hide:'隐藏'};document.querySelectorAll('[data-t]').forEach((el)=>{zh[el.dataset.t]=el.textContent});
    let lang=store.get('server-panel-language')==='en-US'?'en-US':'zh-CN';
    const text=(key)=>(lang==='en-US'?en[key]:zh[key])||zh[key]||key;
    const langButton=document.getElementById('lang-toggle');
    const applyLang=()=>{document.documentElement.lang=lang;document.querySelectorAll('[data-t]').forEach((el)=>{const v=lang==='en-US'?en[el.dataset.t]:zh[el.dataset.t];if(v)el.textContent=v});langButton.textContent=lang==='en-US'?'中文':'EN';const u=document.getElementById('username'),p=document.getElementById('password');if(u)u.placeholder=lang==='en-US'?'Username':'请输入用户名';if(p)p.placeholder=lang==='en-US'?'Password':'请输入密码'};
    langButton.addEventListener('click',()=>{lang=lang==='en-US'?'zh-CN':'en-US';store.set('server-panel-language',lang);applyLang();applyTheme()});
    // Theme: system → light → dark.
    const themeButton=document.getElementById('theme-toggle'),themeLabel=document.getElementById('theme-label');
    const themeNames={system:['自动','Auto'],light:['浅色','Light'],dark:['深色','Dark']};
    const applyTheme=()=>{const m=window.__spThemeMode?window.__spThemeMode():'system';themeLabel.textContent=themeNames[m][lang==='en-US'?1:0]};
    themeButton.addEventListener('click',()=>{const order=['system','light','dark'];const m=window.__spThemeMode();window.__spTheme(order[(order.indexOf(m)+1)%3]);applyTheme()});
    applyLang();applyTheme();
    // Server clock, kept in step with the server's time at page load.
    const facts=document.getElementById('facts'),clock=document.getElementById('server-clock');
    const offset=Date.parse(facts.dataset.serverTime)-Date.now();
    const tick=()=>{const d=new Date(Date.now()+offset);clock.textContent=d.toLocaleTimeString(lang==='en-US'?'en-GB':'zh-CN',{hour12:false})};
    if(!Number.isNaN(offset)){tick();setInterval(tick,1000)}
    const form=document.querySelector('.login-card');
    if(form.dataset.mode==='mfa'){const code=document.getElementById('mfa-code');const button=document.getElementById('login-submit');code.focus();
      // A recovery code has letters: switch the keyboard and the label.
      const recovery=document.getElementById('use-recovery'),codeLabel=document.querySelector('label[for="mfa-code"]');zh.useCode=recovery.dataset.alt;zh.codeRecovery=recovery.dataset.label;
      recovery.addEventListener('click',()=>{const on=recovery.getAttribute('aria-pressed')!=='true';recovery.setAttribute('aria-pressed',String(on));code.inputMode=on?'text':'numeric';code.placeholder=on?'abcde-23456':'123456';code.autocomplete=on?'off':'one-time-code';recovery.textContent=text(on?'useCode':'useRecovery');codeLabel.textContent=text(on?'codeRecovery':'code');code.value='';code.focus()});form.addEventListener('submit',()=>{button.disabled=true;button.textContent=lang==='en-US'?'Verifying…':'正在验证…'});return}
    const password=document.getElementById('password');
    const toggle=document.getElementById('password-toggle');
    const submit=document.getElementById('login-submit');
    const username=document.getElementById('username');
    const status=document.getElementById('submit-status');
    const passwordHelp=document.getElementById('password-help');
    const rememberUser=document.getElementById('remember-user');
    const rememberMe=document.getElementById('remember-me');
    const ssoLink=document.getElementById('sso-signin');if(ssoLink)ssoLink.addEventListener('click',()=>{ssoLink.href='/login/sso/oidc?remember='+(rememberMe&&rememberMe.checked?'1':'0')});
    // Remembered username and "keep me signed in" choice (this browser only).
    const savedUser=store.get('server-panel-last-username');
    if(savedUser!==null){rememberUser.checked=true;if(!username.value)username.value=savedUser}
    if(rememberMe&&store.get('server-panel-keep-signed-in')==='0')rememberMe.checked=false;
    let sending=false;
    const reset=()=>{const uncertain=sending;sending=false;submit.disabled=false;submit.textContent=text('signin');form.removeAttribute('aria-busy');status.textContent=uncertain?(lang==='en-US'?'The last attempt had no clear result; open the workspace to check, then sign in again if needed.':'上次提交结果不明，请先打开工作台确认会话；未登录时再手动提交。'):''};
    window.addEventListener('pageshow',reset);
    [username,password].forEach(input=>{
      const help=document.getElementById(input===username?'username-help':'password-help');
      input.addEventListener('invalid',()=>{input.setAttribute('aria-invalid','true');help.textContent=input===username?(lang==='en-US'?'Enter your username':'请输入用户名'):(lang==='en-US'?'Enter your password':'请输入密码');help.classList.add('field-error')});
      input.addEventListener('input',()=>{input.removeAttribute('aria-invalid');help.classList.remove('field-error');help.textContent=input===username?text('userHelp'):''});
    });
    // Caps Lock warning.
    const caps=(event)=>{if(!event.getModifierState)return;const on=event.getModifierState('CapsLock');if(on){passwordHelp.textContent=lang==='en-US'?'Caps Lock is on':'大写锁定已开启';passwordHelp.classList.add('caps')}else if(passwordHelp.classList.contains('caps')){passwordHelp.textContent='';passwordHelp.classList.remove('caps')}};
    password.addEventListener('keydown',caps);password.addEventListener('keyup',caps);
    if(document.querySelector('.form-error'))password.focus();else if(!username.value)username.focus();else password.focus();
    toggle.addEventListener('click',()=>{const show=password.type==='password';password.type=show?'text':'password';toggle.textContent=show?text('hide'):text('show');toggle.setAttribute('aria-label',show?'隐藏密码':'显示密码');toggle.setAttribute('aria-pressed',String(show));password.focus()});
    const forgot=document.getElementById('forgot-toggle'),forgotHelp=document.getElementById('forgot-help');
    forgot.addEventListener('click',()=>{const open=forgotHelp.hidden;forgotHelp.hidden=!open;forgot.setAttribute('aria-expanded',String(open))});
    form.addEventListener('submit',event=>{if(sending){event.preventDefault();return}if(!form.reportValidity()){event.preventDefault();return}
      store.set('server-panel-last-username',rememberUser.checked?username.value.trim():null);
      if(rememberMe)store.set('server-panel-keep-signed-in',rememberMe.checked?'1':'0');
      sending=true;form.setAttribute('aria-busy','true');submit.disabled=true;submit.textContent=lang==='en-US'?'Signing in…':'正在登录…';status.textContent=lang==='en-US'?'Checking your account…':'正在验证账号，请稍候'});
    // QR sign-in.
    const tabPassword=document.getElementById('tab-password'),tabQR=document.getElementById('tab-qr');
    if(!tabQR)return;
    const passwordPane=document.getElementById('password-pane'),qrPane=document.getElementById('qr-pane');
    const qrCode=document.getElementById('qr-code'),qrMask=document.getElementById('qr-mask'),qrMaskText=document.getElementById('qr-mask-text'),qrRefresh=document.getElementById('qr-refresh'),qrNumber=document.getElementById('qr-number'),qrStatus=document.getElementById('qr-status');
    let qrTimer=0,qrExpire=0,qrActive=false;
    const stopQR=()=>{clearTimeout(qrTimer);clearTimeout(qrExpire)};
    const maskQR=(message,refresh)=>{qrMask.hidden=false;qrMaskText.textContent=message;qrRefresh.hidden=!refresh};
    const poll=(id)=>{qrTimer=setTimeout(async()=>{if(!qrActive)return;try{const remember=rememberMe?(rememberMe.checked?'1':'0'):'0';const response=await fetch('/login/qr/status?id='+encodeURIComponent(id)+'&remember='+remember+'&fp='+encodeURIComponent(window.__spFP||''),{credentials:'same-origin',cache:'no-store'});const data=await response.json().catch(()=>({}));
      if(data.status==='approved'){qrStatus.textContent=lang==='en-US'?'Approved, opening the panel…':'已确认，正在进入面板…';location.href=data.redirect||'/servers';return}
      if(data.status==='denied'){stopQR();maskQR(lang==='en-US'?'The phone refused this sign-in':'手机端已拒绝本次登录',true);return}
      if(data.status==='expired'||data.status==='invalid'||data.status==='used'){stopQR();maskQR(lang==='en-US'?'The QR code expired':'二维码已过期',true);return}
      if(data.status==='failed'){stopQR();maskQR(data.message||'登录失败',true);return}
    }catch{}poll(id)},2000)};
    const startQR=async()=>{stopQR();maskQR(text('qrLoading'),false);qrNumber.textContent='--';qrStatus.textContent='';
      try{const response=await fetch('/login/qr/start',{method:'POST',credentials:'same-origin',cache:'no-store'});const data=await response.json().catch(()=>({}));if(!response.ok||!data.success)throw new Error(data.message||(lang==='en-US'?'Could not create a QR code':'无法生成二维码，请稍后重试'));
        if(typeof qrcode!=='function')throw new Error(lang==='en-US'?'QR library did not load':'二维码组件未加载');
        const code=qrcode(0,'M');code.addData(data.url);code.make();qrCode.innerHTML=code.createSvgTag({cellSize:4,margin:0,scalable:true});qrMask.hidden=true;qrNumber.textContent=String(data.number);
        qrStatus.textContent=lang==='en-US'?'Waiting for the phone…':'等待手机确认…';
        qrExpire=setTimeout(()=>{stopQR();maskQR(lang==='en-US'?'The QR code expired':'二维码已过期',true)},(data.expiresIn||120)*1000);poll(data.id);
      }catch(error){maskQR((error&&error.message)||(lang==='en-US'?'Could not create a QR code':'无法生成二维码'),true)}};
    qrRefresh.addEventListener('click',()=>void startQR());
    const select=(qr)=>{qrActive=qr;tabPassword.setAttribute('aria-selected',String(!qr));tabQR.setAttribute('aria-selected',String(qr));passwordPane.hidden=qr;qrPane.hidden=!qr;if(qr)void startQR();else{stopQR();username.focus()}};
    tabPassword.addEventListener('click',()=>select(false));tabQR.addEventListener('click',()=>select(true));
  })();
  </script>
  <script nonce="{{.Nonce}}">(()=>{
    // A slow network of nodes, like hosts linked to the panel. Skipped on
    // phones (the form covers it) and when reduced motion is asked for.
    const canvas=document.getElementById('bg-net');
    if(!canvas||matchMedia('(prefers-reduced-motion: reduce)').matches||innerWidth<600)return;
    const ctx=canvas.getContext('2d');let w=0,h=0,nodes=[],color='',frame=0;
    const css=(name)=>getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    const resize=()=>{const ratio=Math.min(devicePixelRatio||1,2);w=innerWidth;h=innerHeight;canvas.width=w*ratio;canvas.height=h*ratio;ctx.setTransform(ratio,0,0,ratio,0,0);const count=Math.round(Math.min(70,w*h/26000));nodes=Array.from({length:count},()=>({x:Math.random()*w,y:Math.random()*h,vx:(Math.random()-.5)*.22,vy:(Math.random()-.5)*.22,r:Math.random()*1.6+.8}));color=css('--accent')||'#5b7f6a'};
    const hex=(c,a)=>{const m=/^#([0-9a-f]{6})$/i.exec(c);if(!m)return 'rgba(120,140,130,'+a+')';const n=parseInt(m[1],16);return 'rgba('+(n>>16)+','+(n>>8&255)+','+(n&255)+','+a+')'};
    const step=()=>{frame=requestAnimationFrame(step);if(document.hidden)return;ctx.clearRect(0,0,w,h);const link=150;
      for(const n of nodes){n.x+=n.vx;n.y+=n.vy;if(n.x<-20)n.x=w+20;if(n.x>w+20)n.x=-20;if(n.y<-20)n.y=h+20;if(n.y>h+20)n.y=-20}
      for(let i=0;i<nodes.length;i++){const a=nodes[i];for(let j=i+1;j<nodes.length;j++){const b=nodes[j],dx=a.x-b.x,dy=a.y-b.y,d=Math.hypot(dx,dy);if(d<link){ctx.strokeStyle=hex(color,(1-d/link)*.3);ctx.lineWidth=1;ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x,b.y);ctx.stroke()}}}
      for(const n of nodes){ctx.fillStyle=hex(color,.55);ctx.beginPath();ctx.arc(n.x,n.y,n.r,0,Math.PI*2);ctx.fill()}};
    resize();addEventListener('resize',()=>{cancelAnimationFrame(frame);resize();step()});
    new MutationObserver(()=>{color=css('--accent')||color}).observe(document.documentElement,{attributes:true,attributeFilter:['class','data-palette']});
    step();
  })();</script>
</body>
</html>`

const qrApproveBody = `
<body>
  <main class="shell">
    <div class="single">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><path d="m12 3 8.5 4.5L12 12 3.5 7.5 12 3Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><path d="m3.5 12 8.5 4.5 8.5-4.5M3.5 16.5 12 21l8.5-4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span class="brand-name"><b>扫码登录</b><span>QR sign-in</span></span></div>
      {{if eq .State "signin"}}
        <h2 class="login-heading">请先在这台设备上登录</h2>
        <p class="login-subtitle">扫码确认需要这台设备已经登录面板。登录后请重新扫描电脑上的二维码。</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">去登录</a>
      {{else if eq .State "expired"}}
        <h2 class="login-heading">二维码已失效</h2>
        <p class="login-subtitle">这个登录请求已过期或已处理。请在电脑上刷新二维码后重新扫描。</p>
      {{else if eq .State "approved"}}
        <h2 class="login-heading">已确认</h2>
        <p class="login-subtitle">电脑上的面板会自动以 <b>{{.Username}}</b> 的身份登录。可以关闭这个页面了。</p>
      {{else if eq .State "denied"}}
        <h2 class="login-heading">已拒绝</h2>
        <p class="login-subtitle">这次登录请求已被拒绝，电脑上不会登录。</p>
      {{else if eq .State "mismatch"}}
        <h2 class="login-heading" style="color:var(--danger)">数字不匹配，已拒绝</h2>
        <p class="login-subtitle">你选的数字和电脑上显示的不一致，这次登录已被拒绝并记录。如果二维码不是你自己的电脑上显示的，可能有人试图冒用你的账号登录。</p>
      {{else}}
        <h2 class="login-heading">确认在另一台设备登录？</h2>
        <p class="login-subtitle">将以 <b>{{.Username}}</b> 的身份登录。只有在你本人正在电脑上登录时才确认。</p>
        <dl class="kv"><dt>来源地址</dt><dd>{{.IP}}</dd><dt>浏览器</dt><dd>{{.Browser}}</dd><dt>发起时间</dt><dd>{{.Created}}</dd></dl>
        <form method="post" action="/login/qr/approve">
          <input type="hidden" name="c" value="{{.ID}}">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <p class="field-hint" style="text-align:center;margin:0">选择电脑上显示的数字</p>
          <div class="choices" role="radiogroup">{{range .Choices}}<label><input type="radio" name="choice" value="{{.}}" required><span>{{.}}</span></label>{{end}}</div>
          <div class="actions">
            <button class="submit-button secondary-button" type="submit" name="decision" value="deny" formnovalidate>拒绝</button>
            <button class="submit-button" type="submit" name="decision" value="approve">确认登录</button>
          </div>
        </form>
      {{end}}
    </div>
  </main>
</body>
</html>`
