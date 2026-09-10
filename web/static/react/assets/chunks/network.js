function t(o){if(typeof window>"u")return o;const n=new URL(o,window.location.origin);return n.protocol=window.location.protocol==="https:"?"wss:":"ws:",n.toString()}export{t as v};
