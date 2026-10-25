import{j as e}from"./react-vendor.js";import{g as c,u as i,bf as d,C as n,d as o,B as l,R as x}from"../index.js";/**
 * @license lucide-react v0.468.0 - ISC
 *
 * This source code is licensed under the ISC license.
 * See the LICENSE file in the root directory of this source tree.
 */const m=c("CircleAlert",[["circle",{cx:"12",cy:"12",r:"10",key:"1mglay"}],["line",{x1:"12",x2:"12",y1:"8",y2:"12",key:"1pkeuh"}],["line",{x1:"12",x2:"12.01",y1:"16",y2:"16",key:"4dfq90"}]]);function h({error:a,onRetry:t}){const{t:s}=i(),r=d(a,s);return e.jsx(n,{className:"border-red-200 bg-red-50/70 dark:border-red-900 dark:bg-red-950/30",children:e.jsxs(o,{className:"space-y-2 pt-5 text-sm text-red-800 dark:text-red-200",children:[e.jsxs("p",{className:"flex items-center gap-2 font-medium",children:[e.jsx(m,{className:"h-4 w-4"}),s("errors.api")]}),e.jsx("p",{children:r.reason}),e.jsxs("p",{className:"text-xs opacity-80",children:[r.suggestion,r.requestId?" · "+s("errors.requestId")+": "+r.requestId:""]}),t&&e.jsxs(l,{size:"sm",variant:"outline",onClick:t,children:[e.jsx(x,{className:"h-4 w-4"}),s("actions.reload")]})]})})}export{h as E};
