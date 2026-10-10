"""Explicit production file-boundary acceptance. No connection on import.

Uses normal product authentication supplied by a private helper and Agent-mode
Files WS/HTTP only. All writes and cleanup are confined to one run-owned child.
This records API/WS results, never browser visual acceptance.
"""
import argparse
import base64
import hashlib
import importlib.util
import json
import secrets
import shlex
import subprocess
import time
from pathlib import Path
from urllib.parse import urlencode

import websocket


def server_download(args, payload):
    # Same explicitly selected published origin and normal password login. SSH
    # only runs the test client; it never reads the target file or browser cookie.
    from urllib.parse import urlparse
    endpoint = "root@" + urlparse(args.base).hostname
    program = r"""import sys,json,urllib.request,urllib.parse,urllib.error,http.cookiejar,hashlib,time
v=json.load(sys.stdin)
class NoRedirect(urllib.request.HTTPRedirectHandler):
 def redirect_request(self,*args,**kwargs):return None
jar=http.cookiejar.CookieJar();o=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar),NoRedirect())
o.addheaders=[('Origin',v['base']),('Referer',v['base']+'/login')]
try:
 r=urllib.request.Request(v['base']+'/login',data=urllib.parse.urlencode({'username':v.pop('username'),'password':v.pop('password')}).encode())
 try:o.open(r,timeout=30);raise RuntimeError('login did not redirect')
 except urllib.error.HTTPError as e:
  if e.code not in (302,303):raise RuntimeError('normal login rejected')
 identity=json.load(o.open(v['base']+'/api/v8/runtime',timeout=30));assert identity['commit']==v['commit']
 start=time.monotonic();size=0;digest=hashlib.sha256()
 r=o.open(v['base']+'/api/v8/hosts/'+v['hostId']+'/files/download?'+urllib.parse.urlencode({'path':v['path']}),timeout=v['budget'])
 headers=time.monotonic()-start;advertised=r.headers.get('X-Content-SHA256')
 with r:
  while True:
   if time.monotonic()-start>v['budget']:raise TimeoutError('test deadline')
   b=r.read(65536)
   if not b:break
   digest.update(b);size+=len(b)
 result={'bytes':size,'sha256':digest.hexdigest(),'firstHeadersSeconds':round(headers,2),'seconds':round(time.monotonic()-start,2),'contentMatches':size==v['size'] and digest.hexdigest()==v['sha256']==advertised}
 print(json.dumps(result))
finally:
 try:o.open(urllib.request.Request(v['base']+'/logout',data=b''),timeout=20)
 except urllib.error.HTTPError as e:
  if e.code not in (302,303):raise
"""
    completed = subprocess.run([args.ssh_executable, "-o", "BatchMode=yes", endpoint, "python3 -c " + shlex.quote(program)],
        input=json.dumps(payload), capture_output=True, text=True, timeout=args.download_timeout + 60)
    if completed.returncode:
        raise RuntimeError("production server HTTP client failed; no credentials recorded")
    return json.loads(completed.stdout)


def run(args):
    if not 30 <= args.download_timeout <= 1800:
        raise ValueError("download timeout must be 30..1800 seconds")
    release = json.loads(args.release_manifest.read_text(encoding="utf-8-sig"))
    if release["commit"] != args.commit:
        raise RuntimeError("release manifest target mismatch")
    spec = importlib.util.spec_from_file_location("private_auth", args.auth_helper)
    auth = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(auth)
    if auth.BASE != args.base:
        raise RuntimeError("private authentication target mismatch")
    evidence = {"environment": "PRODUCTION_API_WS; visuals not verified", "hostId": args.host_id,
                "startedUtc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "checks": [], "cleanup": [],
                "acceptanceScriptSha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}
    directory = args.root.rstrip("/") + "/closure-" + secrets.token_hex(8)
    owned, sockets = [], []
    session = uid = member_id = member_session = None
    evidence["networkMode"] = args.network_mode
    evidence["downloadClientLocation"] = args.download_client

    def checkpoint():
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(json.dumps(evidence, indent=2), encoding="utf-8")

    def mark(name, **details):
        evidence["checks"].append({"name": name, "result": "PASS_REAL", **details})
        checkpoint()
        print(json.dumps({"passed": name, "bytes": details.get("bytes")}), flush=True)

    def call(ws, action, **fields):
        ws.send(json.dumps({"type": "file", "request": {"action": action, **fields}}))
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            frame = json.loads(ws.recv())
            if frame.get("type") == "error":
                # Product-generated file errors only; never record session frames.
                return {"error": frame.get("error", "file operation rejected")}
            if frame.get("type") == "data":
                return frame.get("payload")
        raise TimeoutError("file operation deadline")

    def ok(ws, action, **fields):
        result = call(ws, action, **fields)
        if isinstance(result, dict) and (result.get("error") or result.get("success") is False):
            raise RuntimeError("product operation failed: " + action)
        return result

    def open_files():
        cookie = "; ".join(k + "=" + v for k, v in session.cookies.items())
        ws = websocket.create_connection(args.base.replace("https://", "wss://").replace("http://", "ws://") +
             "/ws/v8/files?" + urlencode({"hostId": args.host_id}), cookie=cookie, origin=args.base, timeout=30)
        opened = json.loads(ws.recv())
        if opened.get("type") != "opened":
            ws.close()
            raise RuntimeError("file Tunnel not opened")
        evidence.setdefault("fileSessions", []).append(opened.get("sessionId"))
        return ws

    try:
        session, uid = auth.session()
        if args.network_mode == "direct":
            session.trust_env = False
        runtime = auth.api(session, "GET", "/api/v8/runtime")
        if runtime.get("commit") != args.commit:
            raise RuntimeError("unexpected production commit")
        for key, expected in {"version": release["version"], "schemaVersion": release["schemaVersion"], "agentProtocolVersion": release["agentProtocol"],
                              "frontendHash": release["frontendHash"], "apiContractHash": release["contractHash"], "featureManifestHash": release["featureManifestHash"]}.items():
            if runtime.get(key) != expected:
                raise RuntimeError("runtime identity differs: " + key)
        evidence["runtime"] = {k: runtime.get(k) for k in ("version", "commit", "schemaVersion", "agentProtocolVersion", "frontendHash", "apiContractHash", "featureManifestHash")}
        host = auth.api(session, "GET", "/api/v8/hosts/" + args.host_id).get("host", {})
        if host.get("connectionMode") != "agent":
            raise RuntimeError("Agent mode required; direct fallback forbidden")
        evidence["connectionMode"] = "agent"
        # Recover only the explicitly known interrupted run. No recursive shell deletion.
        recovery = open_files()
        old = args.root + "/closure-10845fc3f27b7935"
        prior = ok(recovery, "list", path=args.root)
        if any(e.get("path") == old for e in prior):
            entries = ok(recovery, "list", path=old)
            expected = {old + "/editor.txt", old + "/collision.txt", old + "/download.bin"}
            if any(e.get("path") not in expected for e in entries):
                raise RuntimeError("unexpected interrupted-run content; retained")
            for entry in entries:
                ok(recovery, "delete", path=entry["path"])
            ok(recovery, "delete", path=old)
            evidence["interruptedRunRemoved"] = old
        recovery.close()
        # Interrupted child accounts have this tool's unique prefix, role and date.
        users = auth.api(session, "GET", "/api/v8/users")["users"]
        candidates = [u for u in users if u["username"].startswith("closure-member-") and u.get("role") == "member" and str(u.get("createdAt", "")).startswith("2026-10-10")]
        if len(candidates) > 1:
            raise RuntimeError("ambiguous interrupted child accounts; retained")
        for child in candidates:
            auth.api(session, "DELETE", "/api/v8/users/" + child["id"])
            evidence["interruptedMemberRemoved"] = child["id"]
        checkpoint()
        # Authenticate a real, unassigned temporary member through the same
        # formal product login; no forged principal or browser cookies.
        import requests
        download_url = args.base + "/api/v8/hosts/" + args.host_id + "/files/download"
        anonymous = requests.Session()
        anonymous.trust_env = args.network_mode != "direct"
        probe = anonymous.get(download_url, params={"path": args.root + "/not-read"}, timeout=15, allow_redirects=False)
        if probe.status_code not in (401, 403):
            raise RuntimeError("unauthenticated download was not rejected")
        member_name, member_password = "closure-member-" + secrets.token_hex(6), secrets.token_urlsafe(40)
        member = auth.api(session, "POST", "/api/v8/users", json={"username": member_name, "password": member_password, "role": "member"})["user"]
        member_id = member["id"]
        member_session = auth.login(member_name, member_password)
        if args.network_mode == "direct":
            member_session.trust_env = False
        member_password = None
        probe = member_session.get(download_url, params={"path": args.root + "/not-read"}, timeout=15, allow_redirects=False)
        if probe.status_code != 403:
            raise RuntimeError("unassigned member download was not rejected")
        mark("native download denies unauthenticated and unassigned member access", memberId=member_id)
        for _ in range(2):
            sockets.append(open_files())
        ws, other = sockets
        if args.root not in ok(ws, "drives"):
            raise RuntimeError("test root not authorized")
        capabilities = ok(ws, "capabilities")
        if not capabilities.get("revision") or not capabilities.get("chmod"):
            raise RuntimeError("required Agent file capabilities unavailable")
        evidence["capabilities"] = capabilities
        ok(ws, "mkdir", path=directory)
        owned.append(directory)
        target = directory + "/editor.txt"
        ok(ws, "write", path=target, data=base64.b64encode(b"baseline").decode())
        owned.append(target)
        first, second = ok(ws, "read", path=target), ok(other, "read", path=target)
        if first.get("revision") != second.get("revision"):
            raise RuntimeError("editor baselines differ")
        ok(ws, "write", path=target, expectedRevision=first["revision"], data=base64.b64encode(b"first writer").decode())
        conflict = call(other, "write", path=target, expectedRevision=second["revision"], data=base64.b64encode(b"stale writer").decode())
        if "FILE_CONFLICT" not in conflict.get("error", "") or ok(ws, "read", path=target).get("content") != "first writer":
            raise RuntimeError("stale editor silently overwrote target")
        mark("two editor sessions; stale baseline rejected; winner preserved", concurrency=capabilities.get("writeConcurrency"), externalWriterCAS=False)
        ok(ws, "chmod", path=target, mode="640")
        if ok(ws, "stat", path=target).get("mode") != "640":
            raise RuntimeError("permission readback differs")
        for mode in ("4755", "888", "644;id"):
            if not call(ws, "chmod", path=target, mode=mode).get("error"):
                raise RuntimeError("unsafe permission accepted")
        if not call(ws, "chmod", path="/etc/hostname", mode="640").get("error"):
            raise RuntimeError("outside-root chmod accepted")
        mark("ordinary permission readback; special/syntax/outside-root rejection", mode="640")
        collision = directory + "/collision.txt"
        ok(ws, "write", path=collision, data=base64.b64encode(b"retain target").decode())
        owned.append(collision)
        if not call(ws, "rename", path=target, target=collision).get("error"):
            raise RuntimeError("rename replaced an existing target")
        if ok(ws, "read", path=collision).get("content") != "retain target":
            raise RuntimeError("collision target changed")
        mark("no-replace rename retains both files")
        chunk = b"x" * 65536
        for mib in args.sizes:
            path = directory + "/download.bin"
            size = mib << 20
            # Fixture preparation uses the formal terminal on the SAME Agent host.
            # It is not an upload benchmark and never uses a direct SSH fallback.
            cookie = "; ".join(k + "=" + v for k, v in session.cookies.items())
            terminal = websocket.create_connection(args.base.replace("http://", "ws://").replace("https://", "wss://") + "/ws/v8/terminal?" + urlencode({"hostId": args.host_id}), cookie=cookie, origin=args.base, timeout=30)
            opened = json.loads(terminal.recv())
            if opened.get("type") != "opened":
                raise RuntimeError("fixture terminal not opened")
            evidence.setdefault("fixtureTerminalSessions", []).append(opened.get("sessionId"))
            marker = "FIXTURE_" + secrets.token_hex(8)
            program = "import os; p=" + repr(path) + "; f=open(p,'xb'); c=b'x'*65536; [f.write(c) for _ in range(" + str(size//65536) + ")]; f.flush(); os.fsync(f.fileno()); f.close(); print('" + marker + "')"
            terminal.send(json.dumps({"type": "input", "data": "python3 -c " + shlex.quote(program) + "\n"}))
            owned.append(path)
            checkpoint()
            observed = ""
            deadline = time.monotonic() + 90
            while time.monotonic() < deadline:
                frame = json.loads(terminal.recv())
                if frame.get("type") == "error":
                    raise RuntimeError("fixture terminal rejected")
                value = frame.get("payload") if frame.get("type") == "data" else frame.get("data")
                if isinstance(value, str):
                    observed = (observed + value)[-8192:]
                # Require a standalone output line; shell echo contains the marker too.
                if any(line.strip() == marker for line in observed.replace("\r", "").split("\n")):
                    break
            else:
                raise TimeoutError("fixture generation deadline")
            terminal.close()
            if ok(ws, "stat", path=path).get("size") != size:
                raise RuntimeError("fixture size differs")
            digest = hashlib.sha256()
            for _ in range(size // len(chunk)):
                digest.update(chunk)
            evidence["activeDownloadBytes"] = size
            checkpoint()
            if args.download_client == "production-server":
                username, password = auth.private_password()
                result = server_download(args, {"base": args.base, "username": username, "password": password,
                    "hostId": args.host_id, "commit": args.commit, "path": path, "size": size,
                    "sha256": digest.hexdigest(), "budget": args.download_timeout})
                password = None
                if not result.get("contentMatches"):
                    raise RuntimeError("server HTTP client content mismatch")
                evidence.pop("activeDownloadBytes", None)
                mark("native authenticated Agent Tunnel download", clientLocation="production-server HTTP; not desktop/browser performance", **result)
            else:
                actual, received = hashlib.sha256(), 0
                started = time.monotonic()
                budget = args.download_timeout
                evidence["downloadBudgetSeconds"] = budget
                checkpoint()
                with session.get(args.base + "/api/v8/hosts/" + args.host_id + "/files/download", params={"path": path},
                                 headers={"Origin": args.base}, stream=True, timeout=(15, budget)) as response:
                    evidence["firstHeadersSeconds"] = round(time.monotonic() - started, 2)
                    checkpoint()
                    if response.status_code != 200 or response.headers.get("X-Content-SHA256") != digest.hexdigest():
                        raise RuntimeError("native download refused or digest differs")
                    for data in response.iter_content(65536):
                        if time.monotonic() - started > budget:
                            raise TimeoutError("native download deadline")
                        actual.update(data)
                        received += len(data)
                        if received % (1 << 20) == 0:
                            evidence["activeDownloadReceivedBytes"] = received
                            checkpoint()
                if received != size or actual.hexdigest() != digest.hexdigest():
                    raise RuntimeError("native download content mismatch")
                evidence.pop("activeDownloadBytes", None)
                evidence.pop("activeDownloadReceivedBytes", None)
                mark("native authenticated Agent Tunnel download", clientLocation="desktop", bytes=size, sha256=actual.hexdigest(), seconds=round(time.monotonic()-started, 2))
            ws.close()
            ws = open_files()
            sockets.append(ws)
            ok(ws, "delete", path=path)
            owned.remove(path)
            evidence["cleanup"].append(path)
        evidence["result"] = "PASS_REAL_API_WS"
    except Exception as error:
        evidence["result"] = "FAIL_REAL_API_WS"
        evidence["errorType"] = type(error).__name__
        evidence["error"] = str(error) if isinstance(error, (RuntimeError, TimeoutError)) else "transport failure: " + type(error).__name__ + "; inspect private diagnostics"
    finally:
        # Close first, then use one fresh formal session for cleanup. A timed
        # out stream may still contain late replies: do not mistake them for
        # delete acknowledgements on the old FIFO connection.
        for ws in sockets:
            ws.close()
        cleanup_ws = None
        if owned and session:
            try:
                cleanup_ws = open_files()
            except Exception:
                pass
        if cleanup_ws:
            for path in list(reversed(owned)):
                try:
                    if path == directory and ok(cleanup_ws, "list", path=directory):
                        raise RuntimeError("refuse cleanup of nonempty acceptance directory")
                    ok(cleanup_ws, "delete", path=path)
                    owned.remove(path)
                    evidence["cleanup"].append(path)
                except Exception:
                    evidence.setdefault("cleanupFailures", []).append(path)
            try:
                listing = ok(cleanup_ws, "list", path=args.root)
                evidence["cleanupListingVerified"] = not any(e.get("path") == directory for e in listing)
            except Exception:
                evidence["cleanupListingVerified"] = False
            cleanup_ws.close()
        evidence["remainingOwnedPaths"] = owned
        if session:
            if member_session:
                try:
                    member_session.post(args.base + "/logout", timeout=15, allow_redirects=False)
                except Exception:
                    pass
                member_session.close()
            if member_id:
                try:
                    auth.api(session, "DELETE", "/api/v8/users/" + member_id)
                    evidence["memberAccountRemoved"] = True
                except Exception:
                    evidence["memberAccountRemoved"] = False
            try:
                auth.api(session, "PUT", "/api/v8/users/"+uid, json={"role": "admin", "status": "disabled"})
                session.post(args.base + "/logout", timeout=15, allow_redirects=False)
                evidence["acceptanceAccountDisabled"] = True
                probe = session.get(args.base + "/api/v8/runtime", timeout=15, allow_redirects=False)
                evidence["acceptanceSessionRevoked"] = probe.status_code in (401, 403)
            except Exception:
                evidence["acceptanceAccountDisabled"] = False
            session.close()
        if owned or evidence.get("cleanupListingVerified") is False or evidence.get("acceptanceAccountDisabled") is False or evidence.get("acceptanceSessionRevoked") is False or evidence.get("memberAccountRemoved") is False:
            evidence["result"] = "FAIL_REAL_API_WS_CLEANUP"
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(json.dumps(evidence, indent=2), encoding="utf-8")
    print(json.dumps({"result": evidence["result"], "checks": len(evidence["checks"]), "remainingOwnedPaths": owned}))
    return 0 if evidence["result"] == "PASS_REAL_API_WS" and not owned and evidence.get("acceptanceAccountDisabled") else 1


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--download-client", choices=["desktop", "production-server"], default="desktop")
    parser.add_argument("--ssh-executable", default="C:/Windows/System32/OpenSSH/ssh.exe")
    parser.add_argument("--network-mode", choices=["system", "direct"], default="system")
    parser.add_argument("--download-timeout", type=int, default=330)
    parser.add_argument("--sizes", type=int, nargs="+", default=[16,32,64,128], choices=[16,32,64,128])
    for name in ("base", "host-id", "commit", "root"):
        parser.add_argument("--" + name, required=True)
    for name in ("auth-helper", "output", "release-manifest"):
        parser.add_argument("--" + name, type=Path, required=True)
    raise SystemExit(run(parser.parse_args()))
