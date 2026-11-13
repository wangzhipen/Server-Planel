import{r as c}from"./react-vendor.js";const r=new Map,l=new Set;let o=0,i=null;function a(){let e=null;for(const n of r.values())(!e||n.at>e.at)&&(e=n);i=e?.target??null,l.forEach(n=>n())}function p(e){return o+=1,r.set(e.id,{target:e,at:o}),a(),()=>{r.get(e.id)?.target===e&&(r.delete(e.id),a())}}function m(){return c.useSyncExternalStore(e=>(l.add(e),()=>l.delete(e)),()=>i)}function f(e,n){const s=e.trim().toLowerCase();if(s&&!["bash","sh","shell","zsh","console","powershell","ps1","cmd","bat"].includes(s))return!1;const t=n.trim().split(`
`);return!!n.trim()&&t.length<=30&&n.length<=4e3}function d(e){const n=e.replace(/\r\n?/g,`
`).replace(/\n+$/,"").split(`
`);return(n.filter(t=>t.trim()).every(t=>/^\s*[$#] /.test(t))?n.map(t=>t.replace(/^\s*[$#] /,"")):n).join(`
`).replace(/\n+$/,"")}export{f as a,d as i,p as r,m as u};
