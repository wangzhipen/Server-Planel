import { createRequire } from "node:module";
import path from "node:path";
import { readFileSync } from "node:fs";
import { verifyPostgresFixture } from "./vmlab-postgres-fixture.mjs";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD;
if (!password) throw new Error("temporary administrator credential missing");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
  await page.addInitScript(() => {
    const original = window.fetch.bind(window);
    window.fetch = async (...args) => {
      const url = typeof args[0] === "string" ? args[0] : args[0]?.url;
      if (!url || new URL(url, location.href).pathname !== "/api/v8/ai/chat") return original(...args);
      const started = Date.now();
      const response = await original(...args);
      const trace = {headerMs:Date.now()-started, firstDeltaMs:null, completed:false, events:[]};
      window.__vmlabAITrace = trace;
      const reader = response.clone().body?.getReader();
      if (reader) void (async () => {
        let pending = "";
        const decoder = new TextDecoder();
        try {
          while (true) {
            const chunk = await reader.read();
            if (chunk.done) break;
            pending += decoder.decode(chunk.value,{stream:true});
            const lines = pending.split("\n"); pending = lines.pop() || "";
            for (const line of lines) {
              if (!line.startsWith("data:")) continue;
              let event; try {event=JSON.parse(line.slice(5).trim());} catch {continue;}
              if (event.type === "delta" && event.content && trace.firstDeltaMs === null) trace.firstDeltaMs=Date.now()-started;
              if (trace.events.length < 300) trace.events.push({type:event.type, tool:event.toolName, status:event.status, host:event.host, code:event.code, requestId:event.requestId, elapsedMs:event.elapsedMs});
            }
            if (pending.length > 65536) throw new Error("acceptance event exceeded parser bound");
          }
        } catch {trace.readFailed=true;} finally {trace.completed=true;reader.releaseLock();}
      })();
      return response;
    };
  });
  const requestCounts = new Map();
  page.on("request", r => { const path = new URL(r.url()).pathname; if(path.startsWith("/api/v8/")) requestCounts.set(path,(requestCounts.get(path)||0)+1); });
  page.on("response", r => { if(r.status()===429) console.log("BROWSER_RATE_DIAGNOSTIC="+JSON.stringify([...requestCounts.entries()].sort((a,b)=>b[1]-a[1]).slice(0,12))); });
  const read = async (url) => {
    let response;
    for(let attempt=0; attempt<14; attempt++) {
      response = await page.request.get(base + url);
      if(response.status()!==429) break;
      if(attempt===13) break;
      await page.waitForTimeout(5000);
    }
    if (response.status() !== 200) throw new Error(`read ${url} HTTP ${response.status()}`);
    return response.json();
  };
  await page.goto(base + "/login");
  await page.locator('input[name="username"], input[autocomplete="username"], input:not([type])').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_USER);
  await page.locator('input[type="password"]').fill(password);
  await page.getByRole("button", { name: /登录|登陆|sign in|login/i }).first().click();
  await page.waitForURL(/\/app/, { timeout: 20000 });
  const identity = await read("/api/v8/runtime");
  const runtime = identity.runtime || identity;
  if ((runtime.buildCommit || runtime.commit) !== process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT) throw new Error("runtime commit mismatch");
  console.log("LOGIN=PASS RUNTIME_COMMIT=" + process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT);
  const ready = await read("/ready");
  if (ready.status !== "ready" || Object.values(ready.checks || {}).some((value) => value !== true)) throw new Error("isolated runtime readiness failed");
  console.log("READY=PASS");
  if (process.env.PANEL_ACCEPTANCE_VM_ID) {
    const instances = await read("/api/v8/vmlab/instances");
    const vm = instances.instances.find((v) => v.id === process.env.PANEL_ACCEPTANCE_VM_ID);
    if (!vm) throw new Error("test instance missing");
    console.log("INSTANCE=" + JSON.stringify({ id: vm.id, name: vm.name, state: vm.state, hostId: vm.hostId }));
    if (process.env.PANEL_ACCEPTANCE_GUEST_OPERATION_TEST) {
      await page.goto(`${base}/app/hosts/${vm.hostId}/files`);
      await page.getByRole("button", { name:/连接|connect/i }).first().click();
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("/home/ubuntu"));
      const filename = "website-operations-acceptance-test";
      await page.locator('input[type="file"]').first().setInputFiles({ name:filename, mimeType:"application/octet-stream", buffer:readFileSync(process.env.PANEL_ACCEPTANCE_GUEST_OPERATION_TEST) });
      await page.getByRole("row").filter({ hasText:filename }).waitFor({ timeout:120000 });
      const terminal = await openGuestTerminal(page, base, vm.hostId);
      const check = await runGuestTerminal(page, terminal, "chmod 0700 /home/ubuntu/website-operations-acceptance-test && /home/ubuntu/website-operations-acceptance-test -test.run 'TestWebsiteACLDoesNotExpose|TestWebsiteTransactionRestores' -test.v", 60000);
      if (check.exitCode !== 0 || !check.output.includes("PASS")) throw new Error("Linux permission/transaction regression failed: " + JSON.stringify(check));
      console.log("LINUX_WEBSITE_PERMISSION_TRANSACTION_TESTS=" + JSON.stringify(check));
    }
    if (process.env.PANEL_ACCEPTANCE_WEBSITE === "1") {
      const domain = "vm-delivery.example.test";
      // Enter through the VM's real workspace route, avoiding the global
      // route's intentional host-context transition during form interaction.
      await page.goto(`${base}/app/hosts/${vm.hostId}/websites`);
      await page.locator('input[placeholder="example.com"]').fill(domain);
      await page.locator('input[placeholder="/var/www/example"]').fill("/home/ubuntu/www/vm-delivery");
      await page.locator('input[type="number"]').fill("43127");
      const operationPath = `/api/v8/hosts/${vm.hostId}/operations/website`;
      const observed = [];
      page.on("request", (r) => { if (r.method() === "POST" && r.url().includes("/operations/")) observed.push({ path:new URL(r.url()).pathname, action:r.postDataJSON()?.action }); });
      const createResponse = page.waitForResponse((r) => new URL(r.url()).pathname === operationPath && r.request().method() === "POST" && r.request().postDataJSON()?.action === "update", { timeout: 30000 }).catch(() => null);
      await page.getByRole("button", { name: /^(更新|update)$/i }).click();
      await page.getByRole("dialog").getByRole("button", { name: /确认|confirm/i }).click();
      const created = await createResponse;
      if (!created) throw new Error("website request not observed: " + JSON.stringify({ observed, ui:(await page.locator("main").first().innerText()).slice(-1600) }));
      const payload = await created.json();
      if (!created.ok() || payload.success !== true) throw new Error("website create failed: " + (payload.message || payload.error || created.status()));
      console.log("WEBSITE_CREATE_ACCEPTED=" + JSON.stringify({ domain, port:43127, taskId:payload.task?.id }));
      await page.reload();
      await page.locator('input[placeholder="example.com"]').fill(domain);
      const configResponse = page.waitForResponse((r) => new URL(r.url()).pathname === operationPath && r.request().postDataJSON()?.action === "config");
      await page.getByRole("button", { name: /查看配置|view.*configuration/i }).click();
      const config = await configResponse;
      const configured = await config.json();
      if (!config.ok() || configured.success !== true || !JSON.stringify(configured).includes("43127")) throw new Error("website configuration not persisted");
      await page.goto(`${base}/app/hosts/${vm.hostId}/files`);
      await page.getByRole("button", { name: /连接|connect/i }).first().click();
      await page.getByRole("row").filter({ hasText: "www" }).getByRole("button", { name: "www", exact:true }).click();
      await page.getByRole("row").filter({ hasText: "vm-delivery" }).getByRole("button", { name: "vm-delivery", exact:true }).click();
      const content = "VM delivery website real content 20260930\n";
      await page.locator('input[type="file"]').first().setInputFiles({ name:"index.html", mimeType:"text/html", buffer:Buffer.from(content) });
      await page.getByRole("row").filter({ hasText: "index.html" }).waitFor({ timeout:60000 });
      console.log("WEBSITE_FILES_UPLOAD=PASS");
      const terminal = await openGuestTerminal(page, base, vm.hostId);
      const actual = await runGuestTerminal(page, terminal, "curl -f -sS --noproxy '*' --max-time 10 -H 'Host: vm-delivery.example.test' http://127.0.0.1:43127/");
      if (actual.exitCode !== 0 || !actual.output.includes(content.trim())) throw new Error("website real HTTP response failed: " + JSON.stringify(actual));
      console.log("WEBSITE_CONFIG_HTTP=PASS");
    }
    if (process.env.PANEL_ACCEPTANCE_GUEST_DIAGNOSTIC === "1") {
      const terminal = await openGuestTerminal(page, base, vm.hostId);
      const commands = [
        "df -B1 /; free -m; ip -4 route show default",
        "getent ahostsv4 archive.ubuntu.com | head -n 2; curl -4 -IL --connect-timeout 5 --max-time 12 https://archive.ubuntu.com/ubuntu/dists/noble/Release 2>&1 | tail -n 7",
        "curl -4 -IL --connect-timeout 5 --max-time 12 http://archive.ubuntu.com/ubuntu/dists/noble/Release 2>&1 | tail -n 7",
        "grep -h '^URIs:' /etc/apt/sources.list.d/ubuntu.sources; sudo -n true; printf 'sudo_status=%s\\n' \"$?\"",
        "stat -c '%a %U %G %n' /home/ubuntu /home/ubuntu/www /home/ubuntu/www/vm-delivery; sudo -n nginx -t; sudo -n tail -n 8 /var/log/nginx/error.log"
      ];
      for (let index = 0; index < commands.length; index++) console.log("GUEST_DIAGNOSTIC_" + index + "=" + JSON.stringify(await runGuestTerminal(page, terminal, commands[index], 30000)));
    }
    if (process.env.PANEL_ACCEPTANCE_DOCKER_DIAGNOSTIC === "1") {
      const terminal = await openGuestTerminal(page, base, vm.hostId);
      const commands = [
        "id; docker --version; docker compose version",
        "sudo -n systemctl is-active docker.service; sudo -n docker info --format '{{.ServerVersion}}|{{.Driver}}|{{.DockerRootDir}}'",
        "getent ahostsv4 registry-1.docker.io | head -n 2; curl -sS -o /dev/null -w 'docker_hub_http=%{http_code} connect=%{time_connect} tls=%{time_appconnect}\n' --connect-timeout 5 --max-time 12 https://registry-1.docker.io/v2/",
        "getent ahostsv4 docker.m.daocloud.io | head -n 2; curl -sS -o /dev/null -w 'mirror_http=%{http_code} connect=%{time_connect} tls=%{time_appconnect}\n' --connect-timeout 5 --max-time 12 https://docker.m.daocloud.io/v2/",
        "sudo -n docker manifest inspect docker.m.daocloud.io/library/nginx:1.27.1 >/dev/null; printf 'nginx_1_27_1_manifest=%s\\n' \"$?\"; sudo -n docker manifest inspect docker.m.daocloud.io/library/nginx:1.13.12-alpine >/dev/null; printf 'nginx_1_13_12_alpine_manifest=%s\\n' \"$?\"",
        "sudo -n journalctl -u server-panel-docker-broker.service -n 30 --no-pager 2>&1 | tail -n 30",
        "sudo -n journalctl -u docker.service -n 30 --no-pager 2>&1 | tail -n 30",
      ];
      for (let index = 0; index < commands.length; index++) {
        const result = await runGuestTerminal(page, terminal, commands[index], 30000);
        console.log("GUEST_DOCKER_DIAGNOSTIC_" + index + "=" + JSON.stringify({ exitCode: result.exitCode, output: result.output.slice(-3000) }));
      }
    }
    if (process.env.PANEL_ACCEPTANCE_DIAGNOSE_TASK) {
      const taskId = process.env.PANEL_ACCEPTANCE_DIAGNOSE_TASK;
      if (!/^[0-9a-f-]{36}$/.test(taskId)) throw new Error("invalid diagnostic Task id");
      const result = await read(`/api/v8/software/tasks/${taskId}/logs`);
      console.log("SOFTWARE_FAILURE_LOGS=" + JSON.stringify((result.logs || []).slice(-6).map((entry) => ({ stage: entry.stage, message: String(entry.message || entry.output || "").replace(/(password|token|secret|authorization|api[-_]?key)(\s*[:=]\s*)\S+/gi, "$1$2[REDACTED]").slice(-1400) }))));
    }
    if (process.env.PANEL_ACCEPTANCE_INSTALL_SOFTWARE) {
      const softwareId = process.env.PANEL_ACCEPTANCE_INSTALL_SOFTWARE;
      if (!["panel-docker-broker", "acl", "nginx", "mariadb", "postgresql", "docker", "docker-compose"].includes(softwareId)) throw new Error("software outside delivery prerequisite list");
      const inventory = await read(`/api/v8/software/installed?hostId=${vm.hostId}`);
      if (!process.env.PANEL_ACCEPTANCE_BROKER_REPAIR && (inventory.installed || []).some((item) => (item.id || item.softwareId) === softwareId && item.installed)) {
        console.log("SOFTWARE_PREREQUISITE_ALREADY_INSTALLED=" + softwareId);
      } else {
        await page.goto(`${base}/app/hosts/${vm.hostId}/software`);
        await page.getByLabel("搜索软件").fill(softwareId === "docker-compose" ? "compose" : softwareId);
        try { await page.getByLabel(/选择软件|select software/i).selectOption(softwareId); } catch (error) { console.log("SOFTWARE_OPTION_IDS=" + JSON.stringify(await page.getByLabel(/选择软件|select software/i).locator("option").evaluateAll((nodes) => nodes.map((node) => node.value)))); throw error; }
        await page.getByText("INSTALLABLE", { exact: true }).waitFor({ timeout: 25000 });
        await page.getByLabel(/选择版本|select version/i).selectOption("system");
        const createdPromise = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/v8/software/tasks" && r.request().method() === "POST").catch(() => null);
        const startedPromise = page.waitForResponse((r) => /\/api\/v8\/software\/tasks\/[^/]+\/start$/.test(new URL(r.url()).pathname) && r.request().method() === "POST").catch(() => null);
        await page.getByRole("button", { name: process.env.PANEL_ACCEPTANCE_BROKER_REPAIR ? /修复 Broker|repair broker/i : /安装|install/i }).first().click();
        await page.getByRole("dialog").getByRole("button", { name: /确认|confirm/i }).click();
        const response = await createdPromise;
        if (!response) throw new Error("software create response was not received");
        const body = await response.json();
        if (!response.ok() || body.task?.hostId !== vm.hostId || body.task?.softwareId !== softwareId) throw new Error("software task target mismatch: "+JSON.stringify({status:response.status(),message:body.message,taskId:body.task?.id,hostId:body.task?.hostId,softwareId:body.task?.softwareId}));
        const taskId = body.task.id;
        console.log("SOFTWARE_INSTALL_ACCEPTED=" + JSON.stringify({ softwareId, taskId }));
        const started = await startedPromise;
        if (!started?.ok()) throw new Error("software start failed");
        const deadline = Date.now() + 300000;
        let success = false;
        while (Date.now() < deadline) {
          const result = await read(`/api/v8/tasks/${taskId}`);
          if (["failed", "cancelled", "interrupted"].includes(result.task.status)) throw new Error("software Task failed: " + (result.task.errorMessage || result.task.message));
          if (result.task.status === "success") { success = true; break; }
          await page.waitForTimeout(3000);
        }
        if (!success) throw new Error("software task deadline; inspect existing task before retry");
        const actual = await read(`/api/v8/software/installed?hostId=${vm.hostId}`);
        if (!(actual.installed || []).some((item) => (item.id || item.softwareId) === softwareId && item.installed)) throw new Error("Task success without software inventory");
        console.log("SOFTWARE_TASK_INVENTORY=PASS " + JSON.stringify({ softwareId, taskId }));
      }
    }
    if(process.env.PANEL_ACCEPTANCE_POWER_DIAGNOSTIC === "1") {
      console.log("POWER_CAPACITY_DIAGNOSTIC="+JSON.stringify(await read("/api/v8/vmlab/capacity")));
      console.log("POWER_FAILURE_UI="+(await page.locator("main").innerText()).slice(-3000));
    }
    if(process.env.PANEL_ACCEPTANCE_VM_RESTART === "1") {
      const command="cat /proc/sys/kernel/random/boot_id; sha256sum /home/ubuntu/panel-private-entry-upload-20260930.txt";
      const before = await runGuestTerminal(page,await openGuestTerminal(page,base,vm.hostId),command);
      if(before.exitCode!==0) throw new Error("restart persistence fixture missing");
      const bootBefore=before.output.match(/^([a-f0-9-]{36})$/m)?.[1];
      const hashBefore=before.output.match(/^([a-f0-9]{64}) /m)?.[1];
      if(!bootBefore || !hashBefore) throw new Error("restart baseline not verified");
      await page.goto(base+"/app/vmlab");
      const row=page.locator("div.rounded-md.border.px-3.py-2").filter({hasText:vm.name});
      const restartPath=`/api/v8/vmlab/instances/${vm.id}/restart`;
      const lostResponse=process.env.PANEL_ACCEPTANCE_POWER_RESPONSE_LOSS === "1";
      const requestKeys=[];let originalTaskId="";
      page.on("request",request=>{if(new URL(request.url()).pathname===restartPath && request.method()==="POST") requestKeys.push(request.postDataJSON()?.idempotencyKey);});
      if(lostResponse) await page.route("**"+restartPath,async route=>{
        const upstream=await route.fetch(); const body=await upstream.json();
        if(upstream.status()!==202 || !body.task?.id) throw new Error("fault injection prerequisite: restart not accepted");
        originalTaskId=body.task.id;
        await route.fulfill({status:503,contentType:"application/json",body:JSON.stringify({success:false,message:"controlled response loss after acceptance"})});
      },{times:1});
      const accepted=page.waitForResponse(r=>new URL(r.url()).pathname===restartPath && r.request().method()==="POST");
      await row.getByRole("button",{name:"重启",exact:true}).click();
      let response=await accepted, result=await response.json();
      if(lostResponse) {
        if(response.status()!==503 || !originalTaskId) throw new Error("controlled response loss not reproduced");
        await page.reload();
        const recovered=page.waitForResponse(r=>new URL(r.url()).pathname===restartPath && r.request().method()==="POST");
        await page.getByRole("button",{name:"查询此前电源操作",exact:true}).click();
        response=await recovered;result=await response.json();
        if(result.task?.id!==originalTaskId || requestKeys.length!==2 || !requestKeys[0] || requestKeys[0]!==requestKeys[1]) throw new Error("unknown power result retry created another task or key");
        console.log("POWER_RESPONSE_LOSS_RELOAD_SAME_KEY_SAME_TASK=PASS");
      }
      if(response.status()!==202 || !result.success || !result.task?.id) throw new Error("product restart rejected: "+JSON.stringify({status:response.status(),message:result.message,error:result.error}));
      console.log("VM_RESTART_ACCEPTED="+JSON.stringify({taskId:result.task.id}));
      const deadline=Date.now()+360000;let success=false;
      while(Date.now()<deadline) {
        const {task}=await read(`/api/v8/tasks/${result.task.id}`);
        if(task.hostId!==vm.hostId) throw new Error("restart task host mismatch");
        if(["failed","cancelled","interrupted"].includes(task.status)) throw new Error("restart failed: "+(task.errorMessage||task.message));
        if(task.status==="success"){success=true;break;}
        await page.waitForTimeout(5000);
      }
      if(!success) throw new Error("restart still pending; inspect accepted task without replay");
      const actual=(await read("/api/v8/vmlab/instances")).instances.find(i=>i.id===vm.id);
      if(actual?.state!=="ready" || actual.hostId!==vm.hostId || actual.ipv4!==vm.ipv4) throw new Error("restart lost VM/Host/IP association");
      const after=await runGuestTerminal(page,await openGuestTerminal(page,base,vm.hostId),command);
      const bootAfter=after.output.match(/^([a-f0-9-]{36})$/m)?.[1];
      if(after.exitCode!==0 || !bootAfter || bootAfter===bootBefore || after.output.match(/^([a-f0-9]{64}) /m)?.[1]!==hashBefore) throw new Error("restart boot identity or file persistence failed");
      console.log("VM_RESTART_BOOT_CHANGED_SSH_PIN_FILE_HOST_IP_PRESERVED=PASS");
    }
    if (process.env.PANEL_ACCEPTANCE_ENTRY_UPLOAD === "1") {
      await page.goto(`${base}/app/hosts/${vm.hostId}/files`);
      await page.getByRole("button", {name:/连接|connect/i}).first().click();
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("/home/ubuntu"));
      const data=Buffer.alloc(1024*1024,65);
      const filename="panel-private-entry-upload-20260930.txt";
      await page.locator('input[type="file"]').first().setInputFiles({name:filename,mimeType:"text/plain",buffer:data});
      await page.getByRole("row").filter({hasText:filename}).waitFor({timeout:60000});
      console.log("PRIVATE_ENTRY_1M_FILES_UPLOAD=PASS");
    }
    if (process.env.PANEL_ACCEPTANCE_POSTGRES_FIXTURE === "1") await verifyPostgresFixture(page,base,vm,read);
    if (process.env.PANEL_ACCEPTANCE_GUEST_CAPACITY === "1") {
      const terminal=await openGuestTerminal(page,base,vm.hostId);
      for (const command of ["df -Pk /; free -b", "ss -ltn | grep -E ':(15432|5432) ' || true", "test -w /var/lib/server-panel/data/backups; printf 'backup_root_writable=%s\\n' $?; psql --version"]) {
        const result=await runGuestTerminal(page,terminal,command);
        console.log("GUEST_CAPACITY_DIAGNOSTIC="+JSON.stringify({exitCode:result.exitCode,output:result.output.slice(-2500)}));
      }
    }
    if (process.env.PANEL_ACCEPTANCE_PROJECT_DIAGNOSTIC === "1") {
      const terminal = await openGuestTerminal(page,base,vm.hostId);
      for (const command of [
        "curl -4 -I --connect-timeout 5 --max-time 12 https://public.ecr.aws/v2/",
        "curl -4 -I --connect-timeout 5 --max-time 12 https://public.ecr.aws/v2/docker/library/busybox/manifests/1.36"
      ]) {
        const result = await runGuestTerminal(page,terminal,command);
        console.log("PROJECT_DIAGNOSTIC="+JSON.stringify({exitCode:result.exitCode,output:result.output.slice(-6000)}));
      }
    }
    if (process.env.PANEL_ACCEPTANCE_EXISTING_PROJECT_TASK) {
      const result = await read(`/api/v8/tasks/${process.env.PANEL_ACCEPTANCE_EXISTING_PROJECT_TASK}`);
      console.log("EXISTING_PROJECT_TASK="+JSON.stringify({id:result.task.id,status:result.task.status,message:result.task.message}));
      if(result.task.status!=="success") throw new Error("existing project task did not pass; investigate before replay");
    }
    if (process.env.PANEL_ACCEPTANCE_MANAGED_PROJECT === "1") {
      const project = "my-delivery-site";
      const projectImage = process.env.PANEL_ACCEPTANCE_PROJECT_IMAGE || "busybox:1.36";
      const content = "Normal non-root Panel project persistent content 20260930";
      const source = `services:
  web:
    image: ${projectImage}
    user: "1000:1000"
    command: [sh, -c, "printenv APP_MESSAGE && cat /app/index.html > /data/index.html && echo project-file-ready && httpd -f -p 8080 -h /data"]
    cpus: 0.1
    mem_limit: 64m
    environment: {APP_MESSAGE: "literal-$HOSTNAME-\${HOME}"}
    ports: ["0.0.0.0:43128:8080"]
    volumes: ["./files:/app:ro", "./data:/data:rw"]
  worker:
    image: ${projectImage}
    user: "1000:1000"
    command: [sleep, "3600"]
    cpus: 0.1
    mem_limit: 64m
`;
      await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
      await page.getByLabel("项目名称", { exact:true }).fill(project);
      await page.getByLabel("Compose 配置", { exact:true }).fill(source);
      await page.getByLabel("项目数据文件（JSON）", { exact:true }).fill(JSON.stringify({"index.html":content}));
      const action = async (label, expectedAction) => {
        let injected = false, writes = 0;
        const observeFailure = process.env.PANEL_ACCEPTANCE_TASK_OBSERVATION_FAILURE === "1" && ["project_up", "project_stop"].includes(expectedAction);
        const countWrite = r => { if(r.method()==="POST" && new URL(r.url()).pathname===`/api/v8/hosts/${vm.hostId}/docker` && r.postDataJSON()?.action===expectedAction) writes++; };
        page.on("request",countWrite);
        const taskPattern = /\/api\/v8\/tasks\/[a-f0-9-]{36}$/;
        const inject = async route => {
          if(!injected) {injected=true; await route.fulfill({status:expectedAction==="project_up"?503:429,contentType:"application/json",body:JSON.stringify({success:false,message:"controlled observation failure"})});}
          else await route.continue();
        };
        if(observeFailure) await page.route(taskPattern,inject);
        const responsePromise = page.waitForResponse((r) => new URL(r.url()).pathname === `/api/v8/hosts/${vm.hostId}/docker` && r.request().method() === "POST" && r.request().postDataJSON()?.action === expectedAction, {timeout:150000});
        await page.getByRole("button", {name:label,exact:true}).click();
        const response = await responsePromise;
        const result = await response.json();
        if (!response.ok() || result.success !== true) throw new Error("project action rejected " + expectedAction + " HTTP " + response.status());
        if (result.task?.id) {
          if(observeFailure && expectedAction==="project_up") {
            const retry=page.getByRole("button",{name:"重新加载",exact:true});
            await retry.waitFor({timeout:30000});
            if(!await page.getByLabel("项目名称",{exact:true}).isDisabled()) throw new Error("unknown accepted task did not freeze project identity");
            await retry.click();
          }
          const deadline=Date.now()+180000;
          let completed=false;
          while(Date.now()<deadline) {
            const {task}=await read(`/api/v8/tasks/${result.task.id}`);
            if (task.hostId!==vm.hostId) throw new Error("project Task host mismatch");
            if (["failed","cancelled","interrupted"].includes(task.status)) throw new Error("project Task failed " + expectedAction + ": " + task.message);
            if (task.status==="success") {completed=true;break;}
            await page.waitForTimeout(5000);
          }
          if(!completed) throw new Error("existing project Task is still pending; no retry");
        }
        await page.getByRole("button",{name:label,exact:true}).waitFor();
        await page.waitForFunction(() => !Array.from(document.querySelectorAll("button")).some((b)=>b.textContent?.trim()==="保存项目" && b.disabled));
        if(observeFailure) {
          await page.unroute(taskPattern,inject);
          if(!injected || writes!==1) throw new Error("task observation retry repeated a write");
          console.log("ACCEPTED_TASK_OBSERVATION_FAILURE_RETRY=PASS "+JSON.stringify({action:expectedAction,status:expectedAction==="project_up"?503:429,writes}));
        }
        page.removeListener("request",countWrite);
        console.log("MANAGED_PROJECT_ACTION="+JSON.stringify({action:expectedAction,taskId:result.task?.id,status:"verified"}));
        return result;
      };
      if(process.env.PANEL_ACCEPTANCE_FINISH_PROJECT === "1") {
        await action("停止 Compose","project_down");
        await action("读取项目","project_read");
        console.log("MANAGED_PROJECT_ACCEPTED_STOP_RECOVERY_DOWN=PASS");
      } else {
      if (process.env.PANEL_ACCEPTANCE_RESUME_PROJECT !== "1") {
      await page.locator("details summary").filter({hasText:"管理员镜像与资源策略"}).click();
      await page.getByLabel("管理员镜像与资源策略",{exact:true}).fill(JSON.stringify({images:[projectImage,"alpine:3.20"],portMin:10240,portMax:60000,cpuMilli:500,memoryMiB:256}));
      await action("保存策略","project_policy_set");
      await action("读取策略","project_policy_get");
      await action("保存项目","project_save");
      await action("校验","project_validate");
      await page.reload();
      await page.getByLabel("项目名称",{exact:true}).fill(project);
      await action("读取项目","project_read");
      if(await page.getByLabel("Compose 配置",{exact:true}).inputValue()!==source || !JSON.parse(await page.getByLabel("项目数据文件（JSON）",{exact:true}).inputValue())["index.html"].includes(content)) throw new Error("project source/files not persisted");
      await action("启动 Compose","project_up");
      } else { await action("读取项目","project_read"); }
      const state=await action("查看状态","project_ps");
      if(!JSON.stringify(state).includes('running') || !JSON.stringify(state).includes('worker')) throw new Error("project service state incomplete");
      const logs=await action("项目日志","project_logs");
      if(!JSON.stringify(logs).includes("project-file-ready")) throw new Error("non-root project file read/data write failed");
      if(!JSON.stringify(logs).includes("literal-$HOSTNAME-${HOME}")) throw new Error("container environment value interpolated from broker host");
      console.log("MANAGED_PROJECT_LITERAL_ENVIRONMENT=PASS");
      const terminal=await openGuestTerminal(page,base,vm.hostId);
      const http=await runGuestTerminal(page,terminal,"curl -fsS --noproxy '*' --max-time 10 http://127.0.0.1:43128/");
      if(http.exitCode!==0 || !http.output.includes(content)) throw new Error("real user project HTTP failed");
      console.log("MANAGED_PROJECT_NONROOT_FILES_DATA_HTTP=PASS");
      await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
      await page.getByLabel("项目名称",{exact:true}).fill(project);
      await action("停止服务","project_stop");
      await action("停止 Compose","project_down");
      await action("读取项目","project_read");
      console.log("MANAGED_PROJECT_CONFIG_RETAINED_CONTAINERS_REMOVED=PASS");
      }
    }
    if (process.env.PANEL_ACCEPTANCE_ROUTE_DIAGNOSTIC === "1") {
      await page.goto(base + "/app/settings/ai");
      for (let n = 0; n < 5; n++) {
        await page.waitForTimeout(1000);
        console.log("SETTINGS_ROUTE_DIAGNOSTIC=" + JSON.stringify({ path: new URL(page.url()).pathname, providerFormCount: await page.getByTestId("provider-form").count() }));
      }
    }
    if (process.env.PANEL_ACCEPTANCE_MODULE_DIAGNOSTICS === "1") {
      let providers = await read("/api/v8/ai/providers");
      if (!providers.providers?.length && process.env.PANEL_ACCEPTANCE_PROVIDER_KEY) {
        await page.goto(base + "/app/settings/ai");

        const form = page.getByTestId("provider-form");
        await form.locator("input").nth(0).fill("VM Lab Lingyun acceptance");
        await form.locator('input[type="url"]').fill("https://api.lingyunapi.xyz/v1");
        await form.getByLabel(/模型|model/i).fill("gpt-5.5");
        await form.locator('input[type="password"]').fill(process.env.PANEL_ACCEPTANCE_PROVIDER_KEY);
        const providerRequests = [];
        page.on("request", (r) => { if (r.url().includes("/ai/providers")) providerRequests.push({ method: r.method(), path: new URL(r.url()).pathname }); });
        const saved = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/v8/ai/providers" && r.request().method() === "POST", { timeout: 15000 }).catch(() => null);
        await form.locator('button[type="submit"]').click();
        const response = await saved;
        if (!response) {
          const validity = await form.locator("input").evaluateAll((inputs) => inputs.map((input) => ({ type: input.type, valid: input.validity.valid, empty: !input.value })));
          throw new Error("Provider form did not submit: " + JSON.stringify({ providerRequests, validity }));
        }
        if (!response.ok()) throw new Error(`Provider save HTTP ${response.status()}`);
        providers = await read("/api/v8/ai/providers");
        console.log("PROVIDER_PRODUCT_CONFIGURATION=PASS");
      }
      console.log("AI_PROVIDERS=" + JSON.stringify((providers.providers || []).map((p) => ({ id: p.id, name: p.name, enabled: p.enabled, model: p.model }))));
      const capabilitiesStarted = Date.now();
      const capabilities = await read(`/api/v8/hosts/${vm.hostId}/capabilities`);
      console.log("AI_CAPABILITY_DIAGNOSTIC=" + JSON.stringify({elapsedMs:Date.now()-capabilitiesStarted, agent:capabilities.agent?.status, capabilityNames:capabilities.agent?.capabilities, matrix:capabilities.capabilityMatrix}));
      await page.goto(`${base}/app/hosts/${vm.hostId}/overview`);
      await page.getByRole("button", { name: /打开 AI|open ai|打开.*助手|AI 助手/i }).first().click();
      const panel = page.getByRole("dialog").filter({ has: page.locator("textarea") });
      await panel.waitFor({ state: "visible", timeout: 15000 });
      console.log("AI_CONTEXT_UI=" + (await panel.innerText()).slice(0, 1200));
      console.log("AI_HOST_SELECTOR=" + await panel.locator("select").first().inputValue());
      if (await panel.locator("select").first().inputValue() !== vm.hostId) throw new Error("AI host context mismatch");
      if (providers.providers?.length && process.env.PANEL_ACCEPTANCE_AI_CAPABILITY_ONLY !== "1") {
        await page.waitForTimeout(2500);
        const providerId = providers.providers[0].id;
        await panel.locator("select").nth(1).selectOption(providerId);
        const prompt = "请检查 CPU。调用当前主机的只读监控工具获取实时 CPU 信息，再说明主机名称和采集结果；不执行任何写操作。";
        await panel.locator("textarea").fill(prompt);
        const requestPromise = page.waitForRequest((r) => new URL(r.url()).pathname === "/api/v8/ai/chat");
        const responsePromise = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/v8/ai/chat", { timeout: 120000 }).catch(() => null);
        const started = Date.now();
        await panel.locator('button[type="submit"]').click();
        const request = await requestPromise;
        const input = request.postDataJSON();
        if (input.hostId !== vm.hostId) throw new Error("chat targets wrong Host");
        await panel.locator("p").filter({ hasText: prompt }).last().waitFor({ timeout: 2000 });
        console.log("AI_IMMEDIATE_FEEDBACK_MS=" + (Date.now() - started));
        const response = await responsePromise;
        if (!response) throw new Error("AI response not observed");
        await panel.locator('textarea:not([disabled])').waitFor({ timeout: 180000 });
        const reply = (await panel.innerText()).slice(-2000);
        if (reply.includes("\uFFFD")) throw new Error("AI Unicode regression: replacement character visible");
        await page.waitForFunction(() => window.__vmlabAITrace?.completed === true, null, {timeout:180000});
        const trace = await page.evaluate(() => window.__vmlabAITrace);
        const tools = trace.events.filter((event) => event.type === "tool_result");
        console.log("AI_REAL_STREAM_TRACE=" + JSON.stringify(trace));
        console.log("AI_RESPONSE_UI=" + reply);
        if (!tools.length || tools.some((tool) => tool.host !== vm.hostId || tool.status !== "success")) throw new Error("AI did not verify a successful tool query on current Host: " + JSON.stringify(tools));
        console.log("AI_UNICODE_CURRENT_HOST_READ_ONLY=PASS " + JSON.stringify({elapsedMs:Date.now()-started, tools}));
      }
      if(process.env.PANEL_ACCEPTANCE_AI_CAPABILITY_ONLY === "1") {
        await page.waitForTimeout(3000);
        const text=await panel.innerText();
        if(/直连 SSH 不可用|Direct SSH is unavailable/.test(text)) throw new Error("supported direct monitoring was reported as SSH unavailable");
        console.log("AI_CAPABILITY_CONTEXT_FEEDBACK=PASS");
      }
      await panel.getByRole("button", { name: /关闭.*窗|close.*window/i }).click();
      for (const module of ["database", "backups", "websites", "apps"]) {
        await page.goto(`${base}/app/${module}?hostId=${vm.hostId}`);
        await page.waitForTimeout(1000);
        console.log("MODULE_UI_" + module.toUpperCase() + "=" + (await page.locator("main").first().innerText()).slice(0, 1000));
      }
    }
  } else {
    const capacity = await read("/api/v8/vmlab/capacity");
    console.log("CAPACITY=" + JSON.stringify(capacity.capacity));
    await page.goto(base + "/app/vmlab");
    const name = "delivery-" + new Date().toISOString().slice(0, 10).replaceAll("-", "");
    const previous = await read("/api/v8/vmlab/instances");
    if (previous.instances.some((v) => v.name === name)) throw new Error("delivery instance already exists; reuse instead of creating again");
    const form = page.locator('form').filter({ has: page.locator('input[pattern="[a-z][a-z0-9-]{1,39}"]') });
    await form.waitFor();
    const inputs = form.locator("input");
    await inputs.nth(0).fill(name);
    await inputs.nth(2).fill("1");
    await inputs.nth(3).fill("1");
    await inputs.nth(4).fill("4");
    const selects = form.locator("select");
    const image = selects.nth(0);
    await image.locator('option[value]:not([value=""])').first().waitFor({ state: "attached", timeout: 20000 });
    const imageId = await image.locator("option").evaluateAll((options) => options.find((o) => o.value && /ubuntu/i.test(o.textContent))?.value);
    if (!imageId) throw new Error("verified Ubuntu image unavailable");
    await image.selectOption(imageId);
    await selects.nth(1).selectOption("vmlab-debug-d952c0f6");
    const keyId = await selects.nth(2).locator("option").evaluateAll((options) => options.find((o) => o.value)?.value);
    if (!keyId) throw new Error("SSH credential unavailable");
    await selects.nth(2).selectOption(keyId);
    const accepted = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/v8/vmlab/instances" && r.request().method() === "POST");
    await form.locator('button[type="submit"]').click();
    const response = await accepted;
    const payload = await response.json();
    if (!response.ok() || payload.success !== true) throw new Error(`create HTTP ${response.status()}: ${payload.error || payload.message || "rejected"}`);
    const vm = payload.instance;
    const taskId = payload.taskId || payload.task?.id;
    console.log("CREATE_ACCEPTED=" + JSON.stringify({ id: vm.id, name, taskId }));
    for (let n = 0; n < 100; n++) {
      const result = await read(`/api/v8/tasks/${taskId}`);
      const task = result.task;
      if (["failed", "cancelled", "interrupted"].includes(task.status)) throw new Error(`create ${task.status}: ${task.errorMessage || task.message}`);
      if (task.status === "success") {
        const result = await read("/api/v8/vmlab/instances");
        const actual = result.instances.find((v) => v.id === vm.id);
        if (actual?.state !== "ready" || !actual.hostId) throw new Error("Task success without verified ready Host");
        console.log("CREATE_READY=" + JSON.stringify({ id: actual.id, name, hostId: actual.hostId, ipv4: actual.ipv4 }));
        break;
      }
      if (n % 5 === 0) console.log("CREATE_STAGE=" + JSON.stringify({ status: task.status, message: task.message }));
      if (n === 99) throw new Error("create readiness timeout");
      await page.waitForTimeout(3000);
    }
  }
} catch (error) {
  const current = browser.contexts()[0]?.pages()[0];
  if (current) console.log("BROWSER_FAILURE_UI="+JSON.stringify({path:new URL(current.url()).pathname,buttons:await current.locator("main button").allTextContents(),dialogs:await current.getByRole("dialog").allTextContents()}));
  throw error;
} finally { await browser.close(); }



