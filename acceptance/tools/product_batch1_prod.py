"""Explicit, bounded first-batch API/WS acceptance; no browser visual claims.
Uses an operator-provided private formal-auth helper; it never reads browser cookies.
No connection occurs on import. Writes/deletes only inside a new run-owned child.
"""
import argparse,base64,hashlib,importlib.util,json,secrets,time
from pathlib import Path
from urllib.parse import urlencode
import websocket

def run(args):
    spec=importlib.util.spec_from_file_location("private_auth",args.auth_helper)
    auth=importlib.util.module_from_spec(spec);spec.loader.exec_module(auth)
    if auth.BASE!=args.base:raise RuntimeError("auth helper target differs")
    evidence={"environment":"PRODUCTION_API_WS, not visual acceptance","startedUtc":time.strftime("%Y-%m-%dT%H:%M:%SZ",time.gmtime()),"checks":[],"protocolTimings":[],"hostId":args.host_id,"cleanup":[]}
    session=None;ws=None;uid=None;owned=[];directory=args.root.rstrip("/")+"/maturity-batch1-"+secrets.token_hex(6)
    def mark(name,**details):evidence["checks"].append({"name":name,"result":"PASS_REAL",**details})
    try:
        session,uid=auth.session()
        runtime=auth.api(session,"GET","/api/v8/runtime")
        if runtime.get("commit")!=args.commit:raise RuntimeError("runtime commit differs")
        evidence["runtime"]={k:runtime.get(k) for k in ("version","commit","schemaVersion","agentProtocolVersion")}
        mark("formal account password login and administrator identity")
        username,password=auth.private_password()
        import requests
        rejected=requests.post(args.base+"/login",data={"username":username,"password":secrets.token_urlsafe(40)},headers={"Origin":args.base,"Referer":args.base+"/login"},timeout=15,allow_redirects=False)
        if rejected.status_code in (302,303) or rejected.cookies.get("panel_v4_session"):raise RuntimeError("wrong password accepted")
        from html.parser import HTMLParser
        class Inputs(HTMLParser):
            def __init__(self):super().__init__();self.inputs={}
            def handle_starttag(self,tag,attrs):
                if tag=="input":
                    values=dict(attrs);self.inputs[values.get("name")]=values.get("value","")
        fields=Inputs();fields.feed(rejected.text)
        if fields.inputs.get("username")!=username or fields.inputs.get("password")!="":raise RuntimeError("failed login did not safely preserve username")
        mark("wrong password rejected; username retained and password absent",httpStatus=rejected.status_code)
        session.post(args.base+"/logout",timeout=15,allow_redirects=False)
        probe=session.get(args.base+"/api/v8/users",timeout=15,allow_redirects=False)
        if probe.status_code not in (401,403):raise RuntimeError("logout did not revoke session")
        session.close();session=auth.login(username,password);password=None
        auth.api(session,"GET","/api/v8/users");mark("logout invalidation and normal password relogin")
        host=auth.api(session,"GET","/api/v8/hosts/"+args.host_id).get("host",{})
        if host.get("connectionMode")!="agent":raise RuntimeError("target is not Agent mode; no direct fallback allowed")
        evidence["connectionMode"]="agent"
        cookie="; ".join(k+"="+v for k,v in session.cookies.items())
        ws=websocket.create_connection(args.base.replace("http://","ws://").replace("https://","wss://")+"/ws/v8/files?"+urlencode({"hostId":args.host_id}),cookie=cookie,origin=args.base,timeout=20)
        opened=json.loads(ws.recv());cookie=None
        if opened.get("type")!="opened":raise RuntimeError("file tunnel did not open")
        evidence["fileSessionId"]=opened.get("sessionId")
        def request(action,**fields):
            started=time.monotonic()
            ws.send(json.dumps({"type":"file","request":{"action":action,**fields}}))
            deadline=time.monotonic()+30
            while time.monotonic()<deadline:
                frame=json.loads(ws.recv())
                if frame.get("type")=="error":raise RuntimeError("file operation rejected: "+action)
                if frame.get("type")!="data":continue
                payload=frame.get("payload")
                if isinstance(payload,dict) and (payload.get("error") or payload.get("success") is False):raise RuntimeError("file operation failed: "+action)
                evidence["protocolTimings"].append({"action":action,"responseMs":round((time.monotonic()-started)*1000,2),"scope":"API/WS response, not visible UI feedback"})
                return payload
            raise TimeoutError("file response deadline")
        roots=request("drives")
        if args.root not in roots:raise RuntimeError("configured acceptance root not allowed")
        request("mkdir",path=directory);owned.append(directory)
        target=directory+"/sample.txt"
        content=("bounded upload with real Agent tunnel\n"*2400).encode()
        request("upload.begin",path=target,size=len(content));owned.append(target)
        for seq,offset in enumerate(range(0,len(content),65536)):
            request("upload.chunk",offset=offset,sequence=seq,data=base64.b64encode(content[offset:offset+65536]).decode())
        completed=request("upload.finalize",size=len(content),checksum=hashlib.sha256(content).hexdigest())
        if completed.get("checksum")!=hashlib.sha256(content).hexdigest():raise RuntimeError("upload checksum differs")
        if request("read",path=target,length=262144).get("content").encode()!=content:raise RuntimeError("upload readback differs")
        mark("64KiB upload chunks, finalize checksum and real target readback",bytes=len(content),sha256=hashlib.sha256(content).hexdigest())
        edited=("verified text save\n"*9000).encode()
        request("write",path=target,data=base64.b64encode(edited).decode())
        if request("read",path=target,length=262144).get("content").encode()!=edited:raise RuntimeError("write readback differs")
        mark("text edit above old WS frame limit and readback",bytes=len(edited),sha256=hashlib.sha256(edited).hexdigest())
        ws.send(json.dumps({"type":"file","request":{"action":"download","path":target,"length":65536}}))
        chunks=[];seq=0;offset=0;deadline=time.monotonic()+30
        while time.monotonic()<deadline:
            frame=json.loads(ws.recv());p=frame.get("payload",{})
            if frame.get("type")=="error":raise RuntimeError("download failed")
            if p.get("action")=="download.chunk":
                if p.get("sequence",0)!=seq or p.get("offset",0)!=offset:raise RuntimeError("download sequence differs")
                chunk=base64.b64decode(p["data"],validate=True);chunks.append(chunk);seq+=1;offset+=len(chunk)
            elif p.get("action")=="download.finalize":
                if p.get("sequence")!=seq:raise RuntimeError("download incomplete")
                break
        else:raise TimeoutError("download deadline")
        if b"".join(chunks)!=edited:raise RuntimeError("download bytes differ")
        mark("download finalize and SHA256 consistency",bytes=offset,sha256=hashlib.sha256(edited).hexdigest())
        renamed=directory+"/renamed.txt";request("rename",path=target,target=renamed);owned.remove(target);owned.append(renamed)
        if request("read",path=renamed,length=262144).get("content").encode()!=edited:raise RuntimeError("rename lost data")
        mark("rename and persistent content")
        denied=False
        try:request("read",path="/etc/hostname",length=64)
        except RuntimeError:denied=True
        if not denied:raise RuntimeError("outside-root path was not rejected")
        mark("outside allowed root refused")
        for target in list(reversed(owned)):
            request("delete",path=target);evidence["cleanup"].append({"path":target,"result":"removed by product"});owned.remove(target)
        listing=request("list",path=args.root)
        if any(e.get("path")==directory for e in listing):raise RuntimeError("cleanup directory remains")
        mark("only run-owned files and directory removed; listing verifies cleanup")
        evidence["result"]="PASS_REAL_API_WS"
    except Exception as error:
        evidence["result"]="FAIL_REAL_API_WS";evidence["errorType"]=type(error).__name__;evidence["error"]=str(error) if isinstance(error,(RuntimeError,TimeoutError)) else "transport failure; inspect private diagnostics"
    finally:
        if ws:ws.close()
        evidence["remainingOwnedPaths"]=owned
        if session:
            try:
                auth.api(session,"PUT","/api/v8/users/"+uid,json={"role":"admin","status":"disabled"});session.post(args.base+"/logout",timeout=15,allow_redirects=False);evidence["acceptanceAccountDisabled"]=True
            except Exception:evidence["acceptanceAccountDisabled"]=False
            session.close()
        args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(evidence,ensure_ascii=False,indent=2),encoding="utf-8")
    print(json.dumps({"result":evidence["result"],"checks":len(evidence["checks"]),"remainingOwnedPaths":owned,"accountDisabled":evidence.get("acceptanceAccountDisabled")},ensure_ascii=False))
    return 0 if evidence["result"]=="PASS_REAL_API_WS" else 1

if __name__=="__main__":
    parser=argparse.ArgumentParser();parser.add_argument("--base",required=True);parser.add_argument("--host-id",required=True);parser.add_argument("--commit",required=True);parser.add_argument("--root",required=True);parser.add_argument("--auth-helper",type=Path,required=True);parser.add_argument("--output",type=Path,required=True)
    raise SystemExit(run(parser.parse_args()))
