"""Explicit batch2 API/WS acceptance. No network on import; no browser claims."""
import argparse,base64,hashlib,importlib.util,json,re,secrets,time
from pathlib import Path
from urllib.parse import urlencode
import websocket

def run(a):
 spec=importlib.util.spec_from_file_location("private_auth",a.auth_helper);auth=importlib.util.module_from_spec(spec);spec.loader.exec_module(auth)
 if a.base != auth.BASE:raise ValueError("explicit origin must match approved authentication helper")
 if a.host_id != auth.HOST:raise ValueError("explicit target must match approved host")
 evidence={"environment":"PRODUCTION_REAL_API_WS; no visual evidence","startedAt":time.strftime("%Y-%m-%dT%H:%M:%SZ",time.gmtime()),"checks":[],"sessions":[],"cleanup":{}}
 session=None;uid=None;opened=[];owned=[];host_id=None;credential_id=None
 def save():a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_text(json.dumps(evidence,indent=2),encoding="utf-8")
 def mark(name,**details):evidence["checks"].append({"name":name,"result":"PASS_REAL_API_WS",**details});save();print(name,flush=True)
 def ws_open(purpose):
  started=time.monotonic()
  cookie="; ".join(k+"="+v for k,v in session.cookies.items());ws=websocket.create_connection(a.base.replace("http://","ws://").replace("https://","wss://")+"/ws/v8/"+purpose+"?"+urlencode({"hostId":a.host_id}),cookie=cookie,origin=a.base,timeout=30)
  opened.append(ws);frame=json.loads(ws.recv());assert frame.get("type")=="opened", "target session not opened"
  evidence["sessions"].append({"purpose":purpose,"sessionId":frame.get("sessionId"),"hostId":a.host_id,"openedMs":round((time.monotonic()-started)*1000,1)});return ws
 def command(ws,command,tag):
  ws.send(json.dumps({"type":"input","data":command+"\n"}));text="";deadline=time.monotonic()+30
  while time.monotonic()<deadline:
   frame=json.loads(ws.recv());assert frame.get("type")!="error", "terminal rejected"
   data=frame.get("data",frame.get("payload",""))
   if isinstance(data,str):text+=data
   matched=re.search(r"(?:\r?\n)"+re.escape(tag)+r":([^\r\n]+)\r?\n",text)
   if matched:return matched.group(1).strip()
  raise TimeoutError("terminal output deadline")
 def file(ws,action,**fields):
  ws.send(json.dumps({"type":"file","request":{"action":action,**fields}}));deadline=time.monotonic()+30
  while time.monotonic()<deadline:
   frame=json.loads(ws.recv())
   if frame.get("type")=="error":raise RuntimeError("file operation rejected: "+action)
   if frame.get("type")=="data":
    payload=frame.get("payload")
    assert not isinstance(payload,dict) or not payload.get("error"), "file execution failed: "+action
    return payload
  raise TimeoutError("file reply deadline")
 try:
  session,uid=auth.session();runtime=auth.api(session,"GET","/api/v8/runtime");assert runtime["commit"]==a.commit
  manifest=json.loads(a.manifest.read_text(encoding="utf-8"))
  assert manifest["commit"]==a.commit and runtime["version"]==manifest["version"] and runtime["schemaVersion"]==manifest["schemaVersion"]
  assert runtime["apiContractHash"]==manifest["contractHash"] and runtime["frontendHash"]==manifest["frontendHash"] and runtime["featureManifestHash"]==manifest["featureManifestHash"]
  served=session.get(a.base+"/static/react/frontend-manifest.json",timeout=20);assert served.status_code==200
  assert served.json()["frontendHash"]==manifest["frontendHash"], "served assets belong to another candidate"
  evidence["runtime"]={k:runtime.get(k) for k in ("version","commit","schemaVersion","apiContractHash","frontendHash")}
  before=auth.api(session,"GET","/api/v8/hosts/"+a.host_id+"/workspace");assert before["host"]["connectionMode"]=="agent";evidence["beforeConnection"]=before["connection"]
  nonce=secrets.token_hex(6)
  if not a.only_host_lifecycle:
   terminal=ws_open("terminal");active=auth.api(session,"GET","/api/v8/hosts/"+a.host_id+"/workspace");assert active["connection"]["tunnelStatus"]=="AUTHENTICATED" and active["connection"]["activeSessions"]>=1
   mark("authenticated scoped Tunnel",connection=active["connection"])
   tag="CHECK_"+nonce
   identity=command(terminal,"printf '\n%s:%s\n' '"+tag+"' \"$(hostname)\"",tag)
   assert identity==before["system"]["hostname"], "wrong terminal host"
   tag="AGENT_BINARY_"+nonce
   agent_hash=command(terminal,"printf '\\n%s:%s\\n' '"+tag+"' \"$(sha256sum /usr/local/libexec/server-panel-v8/server-panel-agent | cut -d' ' -f1)\"",tag)
   assert re.fullmatch(r"[0-9a-f]{64}",agent_hash), "agent binary hash missing"
   evidence["targetAgentBinaryHash"]=agent_hash
   terminal.send(json.dumps({"type":"resize","cols":101,"rows":29}));tag="SIZE_"+nonce
   size=command(terminal,"printf '\n%s:%s\n' '"+tag+"' \"$(stty size)\"",tag);assert size=="29 101",size
   mark("target terminal I/O and actual PTY resize",hostname=identity,rows=29,cols=101)
   terminal.close();opened.remove(terminal);reconnected=ws_open("terminal");assert evidence["sessions"][-1]["sessionId"]!=evidence["sessions"][0]["sessionId"]
   tag="RECONNECT_"+nonce;assert command(reconnected,"printf '\n%s:%s\n' '"+tag+"' \"$(hostname)\"",tag)==identity
   mark("fresh terminal reconnect correct target")
   files=ws_open("files");directory=a.root+"/batch2-"+nonce;file(files,"mkdir",path=directory);owned.append(directory)
   remote=directory+"/sample.txt";content="batch2-"+nonce;encoded=base64.b64encode(content.encode()).decode()
   file(files,"upload.begin",path=remote,size=len(content));owned.append(remote);file(files,"upload.chunk",path=remote,offset=0,sequence=0,data=encoded);file(files,"upload.finalize",path=remote,size=len(content),checksum=hashlib.sha256(content.encode()).hexdigest())
   initial=file(files,"read",path=remote);assert initial["content"]==content
   edited=content+"-edited";file(files,"write",path=remote,data=base64.b64encode(edited.encode()).decode(),expectedRevision=initial["revision"])
   readback=file(files,"read",path=remote);assert readback["content"]==edited
   response=session.get(a.base+"/api/v8/hosts/"+a.host_id+"/files/download",params={"path":remote},timeout=60);assert response.status_code==200 and response.content==edited.encode()
   mark("file upload edit readback and authenticated download hash",sha256=hashlib.sha256(response.content).hexdigest(),bytes=len(response.content))
   current=auth.api(session,"GET","/api/v8/monitoring/current?"+urlencode({"hostId":a.host_id}));history=auth.api(session,"GET","/api/v8/monitoring/range?"+urlencode({"hostId":a.host_id,"range":"15m"}))
   assert current["hostId"]==a.host_id and current.get("sample") and history["hostId"]==a.host_id and history.get("points")
   sample=current["sample"];evidence["monitor"]={"current":{k:current.get(k) for k in ("source","sampleTime","status","monitoringState")},"sample":sample,"historyPointCount":len(history["points"]),"historyFirst":history["points"][0],"historyLast":history["points"][-1]}
   mark("actual current and historical samples for same host",points=len(history["points"]))
  used={h.get("address") for h in auth.api(session,"GET","/api/v8/hosts")["hosts"]}
  address=next("192.0.2."+str(i) for i in range(241,255) if "192.0.2."+str(i) not in used)
  secret=secrets.token_urlsafe(30);created=auth.api(session,"POST","/api/v8/credentials",json={"username":"batch2-check-"+nonce,"password":secret});credential_id=created["credential"]["id"];secret=None
  newhost=auth.api(session,"POST","/api/v8/hosts",json={"name":"batch2-check-"+nonce,"address":address,"connectionMode":"direct","sshPort":22,"rdpPort":3389,"credentialId":credential_id,"enabled":True,"os":"","environment":"","monitorType":""});host_id=newhost["host"]["id"]
  persisted=auth.api(session,"GET","/api/v8/hosts/"+host_id);assert persisted["host"]["name"]=="batch2-check-"+nonce and persisted["host"]["enabled"] is True
  auth.api(session,"PATCH","/api/v8/hosts/"+host_id,json={"name":"batch2-edited-"+nonce,"address":address,"connectionMode":"direct","sshPort":22,"rdpPort":3389,"credentialId":credential_id,"enabled":True,"os":"","environment":"","monitorType":""})
  edited_host=auth.api(session,"GET","/api/v8/hosts/"+host_id)["host"];assert edited_host["name"]=="batch2-edited-"+nonce and edited_host["enabled"] is True
  disabled=auth.api(session,"PATCH","/api/v8/hosts/"+host_id,json={"name":"batch2-edited-"+nonce,"address":address,"connectionMode":"direct","sshPort":22,"rdpPort":3389,"credentialId":credential_id,"enabled":False})
  assert disabled["host"]["enabled"] is False
  denied=session.get(a.base+"/api/v8/hosts/"+host_id,timeout=20);assert denied.status_code==403
  assert not any(h["id"]==host_id for h in auth.api(session,"GET","/api/v8/hosts")["hosts"])
  mark("owned credential and host create edit persistence; disabled access rejected",hostId=host_id,credentialId=credential_id,notAConnectionSuccess=True)
  evidence["result"]="PASS_REAL_API_WS"
 except Exception as error:
  evidence["result"]="FAIL_REAL_API_WS";evidence["failure"]=str(error);raise
 finally:
  for ws in opened:
   try:ws.close()
   except Exception:pass
  if session:
   if owned:
    try:
     cleanup=ws_open("files")
     for remote in reversed(owned):file(cleanup,"delete",path=remote)
     entries=file(cleanup,"list",path=a.root);assert not any(e.get("path","").startswith(directory) for e in entries);cleanup.close();owned=[]
    except Exception:evidence["cleanup"]["files"]="retained; cleanup failed"
   try:
    if host_id:auth.api(session,"DELETE","/api/v8/hosts/"+host_id,json={"confirm":True});host_id=None
    if credential_id:auth.api(session,"DELETE","/api/v8/credentials/"+credential_id);credential_id=None
    for attempt in range(4):
     evidence["afterConnection"]=auth.api(session,"GET","/api/v8/hosts/"+a.host_id+"/workspace")["connection"]
     if evidence["afterConnection"].get("activeSessions")==0:break
     time.sleep(1)
    evidence["cleanup"]["activeSessionsZero"]=evidence["afterConnection"].get("activeSessions")==0
    auth.api(session,"PUT","/api/v8/users/"+uid,json={"role":"admin","status":"disabled"});session.post(a.base+"/logout",timeout=15,allow_redirects=False)
    evidence["cleanup"]["accountDisabled"]=True;evidence["cleanup"]["sessionRevoked"]=session.get(a.base+"/api/v8/runtime",timeout=15,allow_redirects=False).status_code in (401,403)
   except Exception:evidence["cleanup"]["accountDisabled"]=False
   session.close()
  evidence["cleanup"].update(remainingPaths=owned,remainingHost=host_id,remainingCredential=credential_id)
  if owned or host_id or credential_id or not evidence["cleanup"].get("accountDisabled") or not evidence["cleanup"].get("sessionRevoked") or not evidence["cleanup"].get("activeSessionsZero"):evidence["result"]="FAIL_CLEANUP"
  save()
 return 0 if evidence["result"]=="PASS_REAL_API_WS" else 1
if __name__=="__main__":
 p=argparse.ArgumentParser();p.add_argument("--execute",action="store_true",required=True);p.add_argument("--only-host-lifecycle",action="store_true")
 for field in ("base","host-id","root","commit"):p.add_argument("--"+field,required=True)
 for field in ("auth-helper","output","manifest"):p.add_argument("--"+field,required=True,type=Path)
 args=p.parse_args();raise SystemExit(run(args))
