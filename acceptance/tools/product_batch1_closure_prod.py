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
import time
from pathlib import Path
from urllib.parse import urlencode

import websocket


def run(args):
    release = json.loads(args.release_manifest.read_text(encoding="utf-8-sig"))
    if release["commit"] != args.commit:
        raise RuntimeError("release manifest target mismatch")
    spec = importlib.util.spec_from_file_location("private_auth", args.auth_helper)
    auth = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(auth)
    if auth.BASE != args.base:
        raise RuntimeError("private authentication target mismatch")
    evidence = {"environment": "PRODUCTION_API_WS; visuals not verified", "hostId": args.host_id,
                "startedUtc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "checks": [], "cleanup": []}
    directory = args.root.rstrip("/") + "/closure-" + secrets.token_hex(8)
    owned, sockets = [], []
    session = uid = member_id = member_session = None

    def mark(name, **details):
        evidence["checks"].append({"name": name, "result": "PASS_REAL", **details})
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
        # Authenticate a real, unassigned temporary member through the same
        # formal product login; no forged principal or browser cookies.
        import requests
        download_url = args.base + "/api/v8/hosts/" + args.host_id + "/files/download"
        probe = requests.get(download_url, params={"path": args.root + "/not-read"}, timeout=15, allow_redirects=False)
        if probe.status_code not in (401, 403):
            raise RuntimeError("unauthenticated download was not rejected")
        member_name, member_password = "closure-member-" + secrets.token_hex(6), secrets.token_urlsafe(40)
        member = auth.api(session, "POST", "/api/v8/users", json={"username": member_name, "password": member_password, "role": "member"})["user"]
        member_id = member["id"]
        member_session = auth.login(member_name, member_password)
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
        for mib in (16, 32, 64, 128):
            path = directory + "/download.bin"
            size = mib << 20
            ok(ws, "upload.begin", path=path, size=size)
            owned.append(path)
            digest = hashlib.sha256()
            for seq, offset in enumerate(range(0, size, len(chunk))):
                ok(ws, "upload.chunk", sequence=seq, offset=offset, data=base64.b64encode(chunk).decode())
                digest.update(chunk)
            completed = ok(ws, "upload.finalize", checksum=digest.hexdigest())
            if completed.get("checksum") != digest.hexdigest() or completed.get("size") != size:
                raise RuntimeError("upload verified result differs")
            actual, received = hashlib.sha256(), 0
            started = time.monotonic()
            with session.get(args.base + "/api/v8/hosts/" + args.host_id + "/files/download", params={"path": path},
                             headers={"Origin": args.base}, stream=True, timeout=(15, 330)) as response:
                if response.status_code != 200 or response.headers.get("X-Content-SHA256") != digest.hexdigest():
                    raise RuntimeError("native download refused or digest differs")
                for data in response.iter_content(65536):
                    if time.monotonic() - started > 330:
                        raise TimeoutError("native download deadline")
                    actual.update(data)
                    received += len(data)
            if received != size or actual.hexdigest() != digest.hexdigest():
                raise RuntimeError("native download content mismatch")
            mark("native authenticated Agent Tunnel download", bytes=size, sha256=actual.hexdigest(), seconds=round(time.monotonic()-started, 2))
            ok(ws, "delete", path=path)
            owned.remove(path)
            evidence["cleanup"].append(path)
        evidence["result"] = "PASS_REAL_API_WS"
    except Exception as error:
        evidence["result"] = "FAIL_REAL_API_WS"
        evidence["errorType"] = type(error).__name__
        evidence["error"] = str(error) if isinstance(error, (RuntimeError, TimeoutError)) else "transport failure; inspect private diagnostics"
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
    for name in ("base", "host-id", "commit", "root"):
        parser.add_argument("--" + name, required=True)
    for name in ("auth-helper", "output", "release-manifest"):
        parser.add_argument("--" + name, type=Path, required=True)
    raise SystemExit(run(parser.parse_args()))
