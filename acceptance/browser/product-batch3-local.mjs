import {createRequire} from 'node:module';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import fs from 'node:fs/promises';
import path from 'node:path';
const require=createRequire(new URL('../../frontend/package.json',import.meta.url));
const {chromium,expect}=require('@playwright/test');
const out=path.resolve('acceptance-results/product-maturity-batch3-2026-10-11/local');await fs.mkdir(out,{recursive:true});
const evidence={environment:'LOCAL_FIXTURE: SoftwareManagementPage, intercepted API',sourceCommit:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),checks:[],errors:[],writes:[]};
evidence.sourceState='working tree before checkpoint commit';
evidence.sourceDiffSha256=createHash('sha256').update(execFileSync('git',['diff','--','internal/software','frontend/src/pages/software-management-page.tsx'],{encoding:'utf8'})).digest('hex');
evidence.testScriptSha256=createHash('sha256').update(await fs.readFile(new URL(import.meta.url))).digest('hex');
const browser=await chromium.launch({channel:'chrome',headless:true});
const page=await browser.newPage({viewport:{width:1366,height:768}});
page.on('pageerror',error=>evidence.errors.push(error.message));
let task;let startCount=0;let createCount=0;
await page.route(/^http:\/\/127\.0\.0\.1:5179\/api\//,async route=>{
 const req=route.request(),url=new URL(req.url());let data={success:true,hosts:[],tasks:[],installed:[],software:[],capabilities:[],system:{},agent:{status:'online'},connection:{status:'ONLINE'},capabilityMatrix:[]};
 if(url.pathname.endsWith('/session'))data={success:true,user:{id:'fixture-admin',role:'admin'}};
 else if(url.pathname==='/api/v8/hosts')data={success:true,hosts:[{id:'fixture-a',name:'Fixture A',connectionMode:'agent',enabled:true}]};
 else if(url.pathname==='/api/v8/software/catalog')data={success:true,software:[{id:'docker-compose',name:'Compose',installable:true,versions:['2.39.4'],defaultVersion:'2.39.4'}]};
 else if(url.pathname.includes('/compatibility'))data={success:true,compatibility:{status:'INSTALLABLE',versions:['2.39.4'],recommended:'2.39.4'}};
 else if(url.pathname==='/api/v8/software/tasks'){
  if(req.method()==='POST'){createCount++;task={id:'accepted-task',hostId:'fixture-a',hostName:'Fixture A',status:'pending',phase:'queued',softwareId:'docker-compose'};evidence.writes.push(req.postDataJSON());await new Promise(r=>setTimeout(r,200));data={success:true,task};}
  else data={success:true,tasks:task?[task]:[]};
 }else if(url.pathname.endsWith('/accepted-task/start')){
  startCount++;if(startCount===1)return route.fulfill({status:503,json:{success:false,message:'LOCAL injected lost start response'}});
  task={...task,status:'running',phase:'downloading'};data={success:true,task};
 }else if(url.pathname.endsWith('/accepted-task/logs'))data={success:true,logs:task?.status==='running'?[{sequence:1,stream:'progress',message:JSON.stringify({stage:'downloading',downloadedBytes:4096,totalBytes:0,bytesPerSecond:2048,attempt:1})}]:[]};
 else if(url.pathname.endsWith('/accepted-task'))data={success:true,task};
 await route.fulfill({json:data});
});
async function check(name,run){await run();evidence.checks.push({name,result:'PASS_LOCAL'});}
try{
 await page.goto('http://127.0.0.1:5179/tests/browser/batch3.html');
 await check('accepted task survives lost start response without duplicate install',async()=>{
  await page.getByRole('button',{name:'安装',exact:true}).click();
  const dialog=page.getByRole('dialog');await dialog.getByRole('button',{name:'确认执行',exact:true}).click();
  await expect(page.getByText(/启动响应未确认/)).toBeVisible();
  await page.getByRole('button',{name:'继续此任务',exact:true}).click();
  await expect(page.getByText(/总大小未知/)).toBeVisible();
  await expect(page.getByRole('progressbar')).toHaveCount(0);
  if(createCount!==1||startCount!==2)throw Error(`duplicate resources: creates=${createCount} starts=${startCount}`);
 });
 await check('terminal task stops polling and preserves actual failure',async()=>{
  task={...task,status:'failed',phase:'failed',errorMessage:'LOCAL fixture checksum rejected'};
  await page.getByRole('button',{name:'刷新原任务',exact:true}).click();
  await expect(page.getByText('LOCAL fixture checksum rejected',{exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'请求取消',exact:true})).toHaveCount(0);
 });
 for(const theme of ['light','dark'])for(const width of [390,768,1366]){
  await page.setViewportSize({width,height:768});await page.evaluate(t=>document.documentElement.classList.toggle('dark',t==='dark'),theme);
  await page.screenshot({path:path.join(out,`software-${width}-${theme}.png`),fullPage:true});
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1))throw Error(`horizontal overflow ${width} ${theme}`);
 }
 if(evidence.errors.length)throw Error(evidence.errors.join(';'));
 evidence.result='PASS_LOCAL';
}catch(error){evidence.result='FAIL_LOCAL';evidence.failure=error.message;process.exitCode=1;console.error(error.message);await page.screenshot({path:path.join(out,'failure.png'),fullPage:true});}
finally{await fs.writeFile(path.join(out,'results.json'),JSON.stringify(evidence,null,2));await browser.close();}
