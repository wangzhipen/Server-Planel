import { randomUUID } from "node:crypto";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";

// Product-only writes: normal Compose project, encrypted credential form,
// Backup Center plans/tasks. SQL initialization runs in the official image;
// no host shell installs, privilege grants or direct database state patching.
export async function verifyPostgresFixture(page,base,vm,read) {
  if(process.env.PANEL_ACCEPTANCE_POSTGRES_SKIP_PROJECT === "1" && process.env.PANEL_ACCEPTANCE_POSTGRES_RESUME !== "1") throw new Error("skip project requires existing fixture resume; no writes performed");
  const project="vm-database-project";
  const image="public.ecr.aws/docker/library/postgres:16-alpine";
  let secret=randomUUID().replaceAll("-","")+randomUUID().replaceAll("-","");
  const terminal=await openGuestTerminal(page,base,vm.hostId);
  const budget=await runGuestTerminal(page,terminal,"df -Pk /; free -b; ss -ltn | grep ':15432 ' || true");
  const free=Number(budget.output.match(/\/dev\/root\s+\d+\s+\d+\s+(\d+)/)?.[1]);
  const resume=process.env.PANEL_ACCEPTANCE_POSTGRES_RESUME === "1";
  if(!resume && (!free || free<950000 || /LISTEN.*:15432 /.test(budget.output))) throw new Error("isolated PostgreSQL fixture needs free disk and unused port15432");
  const task=async result=> {
    if(!result.task?.id) return;
    const deadline=Date.now()+240000;
    while(Date.now()<deadline) {
      const {task:item}=await read(`/api/v8/tasks/${result.task.id}`);
      if(item.status==="success") {console.log("DATABASE_FIXTURE_TASK="+JSON.stringify({id:item.id,source:item.source,status:item.status}));return;}
      if(["failed","cancelled","interrupted"].includes(item.status)) throw new Error("isolated database fixture Task failed; inspect taskId="+item.id);
      await page.waitForTimeout(5000);
    }
    throw new Error("database fixture accepted task still pending; do not repeat write");
  };
  const click=async(label,url,action)=> {
    const pending=page.waitForResponse(r=>new URL(r.url()).pathname===url && r.request().method()==="POST" && (!action || r.request().postDataJSON()?.action===action),{timeout:180000});
    await page.getByRole("button",{name:label,exact:true}).click();
    const response=await pending; const result=await response.json();
    if(!response.ok() || result.success===false) {
      const checks=(result.checks||[]).map(c=>({key:c.key,status:c.status,detail:c.detail}));
      console.log("DATABASE_FIXTURE_REJECTION="+JSON.stringify({status:result.status,checks}));
      throw new Error("product database fixture action rejected HTTP"+response.status()+" at "+url);
    }
    await task(result); await page.waitForTimeout(1200); return result;
  };
  const dockerPath=`/api/v8/hosts/${vm.hostId}/docker`;
  if(process.env.PANEL_ACCEPTANCE_POSTGRES_RESTORE_ONLY === "1") {
    if(!resume || process.env.PANEL_ACCEPTANCE_POSTGRES_SKIP_PROJECT !== "1") throw new Error("restore-only requires retained project resume mode");
    const artifacts=(await read("/api/v8/backups/artifacts")).artifacts||[];
    const matches=artifacts.filter(item=>item.name==="vm-postgres-restore-fixture" && item.verification==="verified");
    if(matches.length!==1) throw new Error("one checksum-verified retained fixture artifact required");
    const artifact=matches[0];
    await page.goto(base+"/app/backups/artifacts");
    await page.getByRole("row").filter({hasText:artifact.name}).waitFor({timeout:30000});
    const openRestore=await page.evaluate(name=>{const rows=[...document.querySelectorAll("tr")].filter(row=>row.innerText.includes(name));if(rows.length!==1)return "row-count="+rows.length;const button=[...rows[0].querySelectorAll("button")].find(value=>value.innerText.trim()==="恢复");if(!button)return "restore-button-missing";if(button.disabled)return "restore-button-disabled";button.click();return "clicked";},artifact.name);
    if(openRestore!=="clicked") throw new Error("restore entry unavailable: "+openRestore);
    await page.getByPlaceholder("目标数据库名，例如 app_restore").fill("panel_vm_restore");
    const restorePlan=await click("生成恢复计划","/api/v8/backups/restore-plans");
    if(!restorePlan.plan?.canExecute) throw new Error("isolated PostgreSQL target restore plan blocked");
    page.once("dialog",dialog=>dialog.accept());
    await click("确认恢复",`/api/v8/backups/artifacts/${artifact.id}/restore`);
    await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
    await page.getByLabel("项目名称",{exact:true}).fill(project);
    // The fixture's one-hour startup observer may have exited before restore.
    // Restart it through the product so it checks the restored database now.
    await click("停止服务",dockerPath,"project_stop");
    await click("启动 Compose",dockerPath,"project_up");
    const logs=await click("项目日志",dockerPath,"project_logs");
    if(!JSON.stringify(logs).includes("vm-restore-structure-data-verified")) throw new Error("restored structure and row were not independently observed by PostgreSQL");
    console.log("POSTGRES_PRODUCT_RESTORE_STRUCTURE_DATA=PASS");
    await click("停止 Compose",dockerPath,"project_down");
    console.log("POSTGRES_FIXTURE_CONTAINERS_REMOVED_DATA_RETAINED=PASS");
    return;
  }
  if(process.env.PANEL_ACCEPTANCE_POSTGRES_SKIP_PROJECT !== "1") {
  await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
  await page.getByLabel("项目名称",{exact:true}).fill(project);
  if(resume) {
    await click("读取项目",dockerPath,"project_read");
    secret=(await page.getByLabel("Compose 配置",{exact:true}).inputValue()).match(/POSTGRES_PASSWORD: "([a-f0-9]{64})"/)?.[1];
    if(!secret) throw new Error("resumed fixture secret unavailable; no new project writes");
    await click("停止 Compose",dockerPath,"project_down");
  }
  const source=`services:
  database:
    image: ${image}
    user: "70:70"
    command: [sh, /docker-entrypoint-initdb.d/start.txt]
    cpus: 0.25
    mem_limit: 256m
    read_only: false
    environment:
      POSTGRES_USER: "panel_vm_dbadmin"
      POSTGRES_PASSWORD: "${secret}"
      PGDATA: "/data/pgdata"
    ports: ["127.0.0.1:15432:5432"]
    volumes: ["./files:/docker-entrypoint-initdb.d:ro", "./data:/data:rw"]
`;
  const sql="CREATE DATABASE panel_vm_source;\nCREATE DATABASE panel_vm_restore;\n\\connect panel_vm_source\nCREATE TABLE vm_lab_fixture (id integer PRIMARY KEY, value integer NOT NULL);\nINSERT INTO vm_lab_fixture VALUES (1,7);\n";
  const observe=`#!/bin/sh
docker-entrypoint.sh postgres &
server=$!
( i=0; while [ "$i" -lt 1800 ]; do
 if psql --no-password -U panel_vm_dbadmin -d panel_vm_restore -Atqc 'SELECT value FROM vm_lab_fixture WHERE id=1' 2>/dev/null | grep -qx 7; then
  echo vm-restore-structure-data-verified; break
 fi
 i=$((i+1)); sleep 2
done ) &
observer=$!
trap 'kill -TERM "$server" "$observer" 2>/dev/null; wait "$server"' TERM INT
wait "$server"
`;

  await page.getByLabel("Compose 配置",{exact:true}).fill(source);
  await page.getByLabel("项目数据文件（JSON）",{exact:true}).fill(JSON.stringify({"01-init.sql":sql,"start.txt":observe}));
  await page.locator("details summary").filter({hasText:"管理员镜像与资源策略"}).click();
  await page.getByLabel("管理员镜像与资源策略",{exact:true}).fill(JSON.stringify({images:[image,"public.ecr.aws/docker/library/busybox:1.36","alpine:3.20"],portMin:10240,portMax:60000,cpuMilli:500,memoryMiB:256}));
  await click("保存策略",dockerPath,"project_policy_set");
  await click("保存项目",dockerPath,"project_save");
  await click("校验",dockerPath,"project_validate");
  await click("启动 Compose",dockerPath,"project_up");
  await click("查看状态",dockerPath,"project_ps");
  console.log("POSTGRES_PROJECT_STARTED=PASS");

  }

  if(process.env.PANEL_ACCEPTANCE_POSTGRES_VERIFY_ONLY === "1") {
    if(!resume || process.env.PANEL_ACCEPTANCE_POSTGRES_SKIP_PROJECT !== "1") throw new Error("verify-only requires retained project resume mode");
    const items=(await read("/api/v8/backups/artifacts")).artifacts||[];
    const matches=items.filter(x=>x.name==="vm-postgres-restore-fixture");
    if(matches.length!==1) throw new Error("expected one retained PostgreSQL fixture artifact; found="+matches.length);
    const item=matches[0];
    console.log("POSTGRES_ARTIFACT_CURRENT_STATE="+JSON.stringify({id:item.id,state:item.state,verification:item.verification,size:item.size,checksum:item.checksum}));
    if(item.verification!=="verified") {
      await page.goto(base+"/app/backups/artifacts");
      await page.getByRole("row").filter({hasText:item.name}).waitFor({timeout:30000});
      const row=page.getByRole("row").filter({hasText:item.name}).first();
      const button=row.getByRole("button",{name:"校验",exact:true});
      if(await button.isDisabled()) throw new Error("artifact verification action is disabled; inspect refreshed artifact state before retry");
      const verifyRequests=[];
      const recordRequest=request=>{if(request.url().includes(item.id) && request.url().includes("verify")) verifyRequests.push({method:request.method(),path:new URL(request.url()).pathname});};
      page.on("request",recordRequest);
      const clicked=await page.evaluate(name=>{const rows=[...document.querySelectorAll("tr")].filter(row=>row.innerText.includes(name));if(rows.length!==1)return "row-count="+rows.length;const target=[...rows[0].querySelectorAll("button")].find(button=>button.innerText.trim()==="校验");if(!target)return "verify-button-missing";if(target.disabled)return "verify-button-disabled";target.click();return "clicked";},item.name);
      if(clicked!=="clicked") throw new Error("artifact verification UI action unavailable: "+clicked);
      await page.waitForTimeout(3000);
      page.off("request",recordRequest);
      const stateAfterClick=(await read(`/api/v8/backups/artifacts/${item.id}`)).artifact;
      if(stateAfterClick?.verification!=="verified") throw new Error("artifact verification click did not persist verified state; request="+JSON.stringify(verifyRequests));
      console.log("POSTGRES_VERIFY_REQUEST="+JSON.stringify(verifyRequests));
    }
    const verified=(await read(`/api/v8/backups/artifacts/${item.id}`)).artifact;
    if(verified?.verification!=="verified") throw new Error("artifact verification state was not persisted");
    console.log("POSTGRES_BACKUP_CHECKSUM_VERIFIED=PASS");
    return;
  }
  let credentialId;
  if(resume) {
    const saved=(await read("/api/v8/credentials")).credentials.filter(c=>c.displayName==="panel_vm_dbadmin");
    if(saved.length!==1) throw new Error("resumed database fixture credential association ambiguous");
    credentialId=saved[0].id;
  } else {
    await page.goto(base+"/app/hosts");
    await page.locator("form").first().locator("select").first().selectOption("direct");
    await page.getByRole("button",{name:"新建 SSH 凭据",exact:true}).click();
    await page.getByLabel("SSH 用户名",{exact:true}).fill("panel_vm_dbadmin");
    await page.getByLabel("SSH 密码",{exact:true}).fill(secret);
    const credential=await click("保存并选择凭据","/api/v8/credentials");
    credentialId=credential.credential?.id;
  }
  if(!credentialId) throw new Error("fixture encrypted credential identity missing");
  page.on("dialog",dialog=>dialog.accept());
  await page.goto(`${base}/app/hosts/${vm.hostId}/backups`);
  await page.locator("label").filter({hasText:"源类型"}).locator("select").selectOption("database");
  await page.getByLabel("备份名称",{exact:true}).fill("vm-postgres-restore-fixture");
  await page.locator("label").filter({hasText:"目标主机"}).locator("select").selectOption(vm.hostId);
  const engine=page.locator("label").filter({hasText:"数据库引擎 / 端口"});
  await engine.locator("select").selectOption("postgresql");
  await engine.locator('input[type="number"]').fill("15432");
  await page.getByLabel("数据库名",{exact:true}).fill("panel_vm_source");
  await page.locator("label").filter({hasText:"数据库凭据"}).locator("select").selectOption(credentialId);
  const preflight=await click("预检","/api/v8/backups/preflight");
  if(preflight.preflight?.status==="BLOCKED") throw new Error("PostgreSQL backup preflight blocked");
  const plan=await click("生成计划","/api/v8/backups/plans");
  if(!plan.plan?.canExecute) throw new Error("PostgreSQL backup plan blocked");
  const backup=await click("创建","/api/v8/backups/artifacts");
  const artifactId=backup.artifact?.id;
  if(!artifactId) throw new Error("backup artifact identity missing");
  const artifact=await read(`/api/v8/backups/artifacts/${artifactId}`);
  const item=artifact.artifact;
  if(!item?.size || !/^[a-f0-9]{64}$/.test(item.checksum||"")) throw new Error("database artifact size/hash missing");
  console.log("POSTGRES_BACKUP_ARTIFACT="+JSON.stringify({id:artifactId,size:item.size,checksum:item.checksum}));
  await page.goto(base+"/app/backups/artifacts");
  const row=page.getByRole("row").filter({hasText:"vm-postgres-restore-fixture"}).first();
  if(item.verification!=="verified") {
    const pending=page.waitForResponse(r=>new URL(r.url()).pathname===`/api/v8/backups/artifacts/${artifactId}/verify` && r.request().method()==="POST");
    await row.getByRole("button",{name:"校验",exact:true}).click();
    const response=await pending; const verified=await response.json();
    if(!response.ok()) throw new Error("database artifact verification rejected"); await task(verified);
  }
  await row.getByRole("button",{name:"恢复",exact:true}).click();
  await page.getByPlaceholder("目标数据库名，例如 app_restore").fill("panel_vm_restore");
  const restorePlan=await click("生成恢复计划","/api/v8/backups/restore-plans");
  if(!restorePlan.plan?.canExecute) throw new Error("database target restore plan blocked");
  await click("确认恢复",`/api/v8/backups/artifacts/${artifactId}/restore`);
  await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
  await page.getByLabel("项目名称",{exact:true}).fill(project);
  // Refresh the bounded observer after restore; old container logs may be stale.
  await click("停止服务",dockerPath,"project_stop");
  await click("启动 Compose",dockerPath,"project_up");
  const logs=await click("项目日志",dockerPath,"project_logs");
  if(!JSON.stringify(logs).includes("vm-restore-structure-data-verified")) throw new Error("restored data/structure not independently observed by guest PostgreSQL");
  console.log("POSTGRES_PRODUCT_RESTORE_STRUCTURE_DATA=PASS");
  await click("停止 Compose",dockerPath,"project_down");
  console.log("POSTGRES_FIXTURE_CONTAINERS_REMOVED_DATA_RETAINED=PASS");
}
