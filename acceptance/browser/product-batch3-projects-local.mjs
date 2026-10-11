// Real product components against explicit local fixtures, never production proof.
import {createRequire} from 'node:module';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import fs from 'node:fs/promises';
import path from 'node:path';
const require=createRequire(new URL('../../frontend/package.json',import.meta.url));
const {chromium,expect}=require('@playwright/test');
const out=path.resolve('acceptance-results/product-maturity-batch3-2026-10-11/local-projects');await fs.mkdir(out,{recursive:true});
const evidence={environment:'LOCAL_FIXTURE real DockerPage and ComposePage',sourceCommit:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),sourceState:'working tree',checks:[],writes:[],errors:[]};
evidence.sourceDiffSha256=createHash('sha256').update(execFileSync('git',['diff','--','frontend/src/pages/docker-page.tsx','frontend/src/pages/compose-page.tsx','frontend/src/pages/application-center-page.tsx'],{encoding:'utf8'})).digest('hex');
evidence.testScriptSha256=createHash('sha256').update(await fs.readFile(new URL(import.meta.url))).digest('hex');
const browser=await chromium.launch({channel:'chrome',headless:true});const page=await browser.newPage({viewport:{width:1366,height:768}});
page.on('pageerror',error=>evidence.errors.push(error.message));
let task,readCount=0,createCount=0,saveCount=0,saveFail=true,appInstallCount=0;
const policy={images:['busybox:1.36'],portMin:10240,portMax:60000,cpuMilli:500,memoryMiB:256};
await page.route(/^http:\/\/127\.0\.0\.1:5179\/api\//,async route=>{
 const req=route.request(),url=new URL(req.url());let data={success:true,hosts:[],containers:[],images:[],networks:[],agent:{status:'online'},capabilityMatrix:[]};
 if(url.pathname.endsWith('/session'))data={success:true,user:{id:'fixture-member',role:'member'}};
 else if(url.pathname==='/api/v8/hosts')data={success:true,hosts:[{id:'fixture-a',name:'Fixture A',connectionMode:'agent',enabled:true}]};
 else if(url.pathname==='/api/v8/apps/templates/nginx')data={success:true,template:{id:'nginx',name:'Nginx',description:'LOCAL template fixture',runtimeType:'docker',minimumResources:{cpu:'0.1',memory:'64MiB',disk:'512MiB'},requiredCapabilities:[],ports:[{name:'http',defaultPort:43130}],volumes:[],variables:[],secrets:[],versions:[{version:'1.27.1'}]}};
 else if(url.pathname==='/api/v8/apps/preflight')data={success:true,preflight:{canInstall:true,status:'PASS',checks:[]}};
 else if(url.pathname==='/api/v8/apps/install'){appInstallCount++;evidence.writes.push(req.postDataJSON());await new Promise(r=>setTimeout(r,200));data={success:true,instance:{id:'own-instance'}};}
 else if(url.pathname.endsWith('/docker') && req.method()==='GET')data={success:true,host:{hostId:'fixture-a',running:true,writeReady:true,status:'running',composeVersion:'2.39.4'},containers:[],images:[]};
 else if(url.pathname.endsWith('/docker') && req.method()==='POST'){
  const r=req.postDataJSON();evidence.writes.push(r);
  let output='';
  if(r.action==='project_policy_get')output=JSON.stringify(policy);
  if(r.action==='project_read'){readCount++;output=JSON.stringify({composeContent:'services:\n  saved: {}\n',projectFiles:{'index.html':'saved'}});}
  if(r.action==='project_save'){
   saveCount++;await new Promise(r=>setTimeout(r,200));
   if(saveFail)return route.fulfill({status:409,json:{success:false,message:'LOCAL saved configuration rejected'}});
   task={id:'saved-task',hostId:'fixture-a',source:'docker',status:'success'};data={success:true,task};
  }else if(r.action==='create'){
   createCount++;task={id:'create-task',hostId:'fixture-a',source:'docker',status:'failed',errorMessage:'LOCAL live container verification failed'};data={success:true,task};
  }else data={success:true,response:{docker:{success:true,output}}};
 }else if(url.pathname.includes('/tasks/'))data={success:true,task};
 await route.fulfill({json:data});
});
async function check(name,run){await run();evidence.checks.push({name,result:'PASS_LOCAL'});}
try{
 await page.goto('http://127.0.0.1:5179/tests/browser/batch3.html?module=compose');
 const source=page.getByRole('textbox',{name:'Compose 配置',exact:true});await expect(source).toBeVisible();
 await check('read requires explicit discard; save failure retains draft and prevents repeated write',async()=>{
  await source.fill('services:\n  draft: {}\n');
  await page.getByRole('button',{name:'读取项目',exact:true}).click();await expect(page.getByRole('dialog')).toBeVisible();
  if(readCount!==0)throw Error('read replaced dirty draft before confirmation');
  await page.getByRole('button',{name:'继续编辑',exact:true}).click();await expect(source).toHaveValue('services:\n  draft: {}\n');
  await page.getByRole('button',{name:'保存项目',exact:true}).dblclick();await expect(page.getByText(/配置有未保存修改/)).toBeVisible();
  if(saveCount!==1)throw Error(`duplicate save ${saveCount}`);await expect(source).toHaveValue('services:\n  draft: {}\n');
  await page.getByRole('button',{name:'读取项目',exact:true}).click();await page.getByRole('button',{name:'明确放弃修改',exact:true}).click();
  await expect(source).toHaveValue('services:\n  saved: {}\n');
 });
 await check('successful verified save updates dirty baseline',async()=>{
  saveFail=false;await source.fill('services:\n  verified: {}\n');await page.getByRole('button',{name:'保存项目',exact:true}).click();
  await expect(page.getByText(/配置与当前保存基线一致/)).toBeVisible();
  await page.getByRole('button',{name:'读取项目',exact:true}).click();await expect(page.getByRole('dialog')).toHaveCount(0);
 });
 for(const width of [390,768,1366]){
  await page.setViewportSize({width,height:768});await page.screenshot({path:path.join(out,`compose-${width}.png`),fullPage:true});
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1))throw Error(`compose overflow ${width}`);
 }
 await page.goto('http://127.0.0.1:5179/tests/browser/batch3.html?module=docker');
 await check('normal member container uses real policy and structured command; task failure never shows success',async()=>{
  await page.getByRole('textbox',{name:'容器名称',exact:true}).fill('my-site');
  await expect(page.getByRole('button',{name:'创建容器',exact:true})).toBeEnabled();
  await page.getByRole('textbox',{name:'容器启动命令',exact:true}).fill('not-json');await page.getByRole('button',{name:'创建容器',exact:true}).click();
  await expect(page.getByRole('alert')).toContainText('JSON');if(createCount)throw Error('invalid command submitted');
  await page.getByRole('textbox',{name:'容器启动命令',exact:true}).fill('["httpd","-f","-p","8080"]');
  await page.getByRole('button',{name:'创建容器',exact:true}).click();
  const dialog=page.getByRole('dialog');await dialog.getByRole('button',{name:/确认/}).click();
  await expect(page.getByRole('alert')).toContainText('LOCAL live container verification failed');
  if(createCount!==1)throw Error(`duplicate create ${createCount}`);
  const write=evidence.writes.find(r=>r.action==='create');if(write.commandProfile!=='managed-default'||write.containerName.startsWith('server-panel-acceptance-')||JSON.stringify(write.command)!=='["httpd","-f","-p","8080"]')throw Error('acceptance-only form or structured parameters lost');
 });
 for(const theme of ['light','dark'])for(const width of [390,768,1366]){
  await page.setViewportSize({width,height:768});await page.evaluate(t=>document.documentElement.classList.toggle('dark',t==='dark'),theme);
  await page.screenshot({path:path.join(out,`docker-${width}-${theme}.png`),fullPage:true});
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1))throw Error(`docker overflow ${width} ${theme}`);
 }
 if(evidence.errors.length)throw Error(evidence.errors.join(';'));evidence.result='PASS_LOCAL';
 await page.goto('http://127.0.0.1:5179/tests/browser/batch3.html?module=apps');
 await check('App preflight invalidates changed inputs and custom instance name survives submission',async()=>{
  await page.getByRole('button',{name:/选择主机并预检/}).click();await page.getByRole('textbox',{name:'实例名称',exact:true}).fill('my-independent-site');
  await page.getByRole('combobox',{name:'选择目标主机',exact:true}).selectOption('fixture-a');await page.getByRole('button',{name:'环境预检',exact:true}).click();
  await page.getByRole('button',{name:'下一步',exact:true}).click();
  await expect(page.getByRole('button',{name:'安装应用',exact:true})).toBeEnabled();
  await page.getByRole('button',{name:'上一步',exact:true}).click();
  await page.getByText('高级设置',{exact:true}).click();await page.getByRole('textbox').last().fill('43131');
  await page.getByRole('button',{name:'下一步',exact:true}).click();
  await page.getByRole('button',{name:'下一步',exact:true}).click();await page.getByRole('button',{name:'安装应用',exact:true}).click();
  await page.getByRole('dialog').getByRole('button',{name:'确认执行',exact:true}).dblclick();
  await expect(page.locator('#root')).toHaveAttribute('data-navigation','/apps/instances/own-instance');
  if(appInstallCount!==1||evidence.writes.find(r=>r.templateId==='nginx')?.name!=='my-independent-site')throw Error('duplicate App or template name used as instance name');
 });
 for(const theme of ['light','dark'])for(const width of [390,768,1366]){
  await page.setViewportSize({width,height:768});await page.evaluate(t=>document.documentElement.classList.toggle('dark',t==='dark'),theme);
  await page.screenshot({path:path.join(out,`apps-${width}-${theme}.png`),fullPage:true});
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1))throw Error(`apps overflow ${width} ${theme}`);
 }
}catch(error){evidence.result='FAIL_LOCAL';evidence.failure=error.message;process.exitCode=1;console.error(error.message);await page.screenshot({path:path.join(out,'failure.png'),fullPage:true});}
finally{await fs.writeFile(path.join(out,'results.json'),JSON.stringify(evidence,null,2));await browser.close();}
