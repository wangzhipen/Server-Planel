#!/usr/bin/env python3
"""End-to-end checks on a real installed panel: real Docker, the panel host's
own real Agent, the panel's real database. For throwaway machines only
(GitHub Actions): it changes the panel's environment file, restarts services,
runs a local registry and creates and removes containers.

    sudo python3 scripts/e2e/panel_e2e.py COMMAND [--state FILE]

    ready          wait until sign-in works and the panel host's Agent answers
    image-watch    a newer image in a registry raises the image update alert,
                   and updating the container closes it again
    ledger         changes sent through the panel land in the Agent's command
                   ledger with no false "ledger does not follow on" or
                   "command the panel has no record of" findings, also across
                   an Agent restart; the panel and host audit chains verify
    seed           (upgrade drill) data, settings and a fingerprint of the
                   database and configuration, saved to --state
    after-upgrade  (upgrade drill) the same after the upgrade: nothing lost,
                   the configuration kept, the Agent back and answering
    after-restore  (restore drill) after wiping the server and installing
                   from the backup: accounts, settings and data back, this
                   server's Agent online
    scenarios      write paths end to end, each created, checked, removed
                   and checked again for leftovers: a cron job, a port
                   mapping, alert delivery to a webhook, and a read-only
                   user refused on every write it tries
    ide            the code editor on a project on the panel host: browse
                   folders, open the project, read, save (and refuse a stale
                   save), create, move, delete, search, settings, Git status
                   and commit, a terminal running the program, and debugging
                   it with debugpy: stop at a breakpoint, read a variable,
                   step, run to the end
    k8s            a single-node K3s cluster on the panel host through the
                   panel: installed from the app market, added, a web app
                   from the blueprint, scaled, restarted, logs, a blue-green
                   release switched back, a network policy, a Helm chart
                   installed and upgraded, backup, delete and restore, a
                   kubectl change reported as outside the panel; then the
                   cluster and K3s removed (PANEL_E2E_K3S picks the line)

Sign-in: PANEL_E2E_URL (https://127.0.0.1:8443), PANEL_E2E_USER (admin),
PANEL_E2E_PASSWORD_FILE. Nothing secret is printed.
"""
import argparse
import hashlib
import http.cookiejar
import json
import os
import re
import secrets
import shutil
import socket
import ssl
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("PANEL_E2E_URL", "https://127.0.0.1:8443").rstrip("/")
USER = os.environ.get("PANEL_E2E_USER", "admin")
ENV_FILE = "/etc/server-panel.env"
AGENT_UNIT = "server-panel-agent-v8"
passed = failed = 0


def check(name, ok, detail=""):
    global passed, failed
    if ok:
        passed += 1
        print("PASS", name, flush=True)
    else:
        failed += 1
        print("FAIL", name, str(detail)[:800], flush=True)
    return ok


def run(*args, check_rc=False):
    out = subprocess.run(args, capture_output=True, text=True)
    if check_rc and out.returncode != 0:
        raise SystemExit(f"{' '.join(args)}: {out.stderr.strip()[:400]}")
    return out


def wait(what, probe, timeout, every=3):
    """Calls probe until it returns something true; returns it, or None."""
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            last = probe()
        except (urllib.error.URLError, OSError, ValueError) as err:
            last = None
            print(f"  … {what}: {err}", flush=True)
        if last:
            return last
        time.sleep(every)
    print(f"  gave up waiting for {what} after {timeout}s", flush=True)
    return None


class Panel:
    def __init__(self, user, password):
        self.user, self.password = user, password
        context = ssl.create_default_context()
        context.check_hostname = False
        context.verify_mode = ssl.CERT_NONE
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPSHandler(context=context),
            urllib.request.HTTPCookieProcessor(self.jar),
            urllib.request.ProxyHandler({}))

    def login(self):
        self.jar.clear()
        body = urllib.parse.urlencode({"username": self.user, "password": self.password}).encode()
        request = urllib.request.Request(BASE + "/login", data=body, headers={"Origin": BASE})
        try:
            with self.opener.open(request, timeout=30) as reply:
                status = reply.status
        except urllib.error.HTTPError as err:
            status = err.code
        return status < 400 and len(self.jar) > 0

    def call(self, method, path, body=None, timeout=120):
        data = None if body is None else json.dumps(body).encode()
        headers = {"Accept": "application/json"}
        if method != "GET":
            headers.update({"Origin": BASE, "Content-Type": "application/json"})
        request = urllib.request.Request(BASE + path, data=data, method=method, headers=headers)
        try:
            with self.opener.open(request, timeout=timeout) as reply:
                status, raw = reply.status, reply.read()
        except urllib.error.HTTPError as err:
            status, raw = err.code, err.read()
        try:
            return status, json.loads(raw or b"{}")
        except ValueError:
            return status, {"raw": raw[:300].decode("utf-8", "replace")}

    def get(self, path):
        return self.call("GET", path)

    def docker(self, host, action, **fields):
        """A Docker request through the panel and the host's Agent. Changes
        run as a Task Center task; this waits for it to finish."""
        status, reply = self.call("POST", f"/api/v8/hosts/{host}/docker", {"action": action, **fields}, timeout=300)
        task = (reply.get("task") or {}).get("id")
        if status == 202 and task:
            def done():
                _, answer = self.get(f"/api/v8/tasks/{task}")
                item = answer.get("task") or answer
                return item if item.get("status") in ("success", "failed", "cancelled", "interrupted") else None
            item = wait(f"task {action}", done, 300, 2) or {}
            return item.get("status") == "success", item
        return 200 <= status < 300 and reply.get("success") is not False, reply


def password():
    path = os.environ.get("PANEL_E2E_PASSWORD_FILE")
    if not path:
        raise SystemExit("set PANEL_E2E_PASSWORD_FILE")
    return open(path).read().strip()


def signed_in():
    panel = Panel(USER, password())
    if not wait("sign-in", panel.login, 180, 5):
        raise SystemExit("cannot sign in to the panel")
    return panel


def agent_of(panel, host):
    _, reply = panel.get(f"/api/v8/hosts/{host}/capabilities")
    return reply.get("agent") or {}


def panel_host(panel, timeout=420):
    """The host whose Agent is the panel server's own (installed by
    install.sh through server-panel-local-agent.path)."""
    def find():
        _, reply = panel.get("/api/v8/hosts")
        for host in reply.get("hosts") or []:
            agent = agent_of(panel, host["id"])
            if agent.get("status") == "online":
                return host
        return None
    host = wait("the panel host's Agent to come online", find, timeout, 5)
    if not host:
        print(run("journalctl", "-u", "server-panel-local-agent", "-u", AGENT_UNIT, "-n", "60", "--no-pager").stdout)
    return host


def agent_answers(panel, host, timeout=300):
    """Online is a heartbeat; this asks Docker through the Agent's tunnel."""
    return wait("Docker through the Agent", lambda: panel.docker(host, "status")[0], timeout, 5)


def env_file(path=ENV_FILE):
    values = {}
    if os.path.exists(path):
        for line in open(path):
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                key, value = line.split("=", 1)
                values[key] = value
    return values


def set_env(name, value):
    lines = [line for line in open(ENV_FILE).read().splitlines() if not line.startswith(name + "=")]
    if value is not None:
        lines.append(f"{name}={value}")
    with open(ENV_FILE, "w") as out:
        out.write("\n".join(lines) + "\n")


def restart_panel():
    run("systemctl", "restart", "server-panel", check_rc=True)
    wait("the panel after a restart", lambda: run("curl", "-ksSf", "-m", "5", BASE + "/health").returncode == 0, 120)


# --- the image update alert --------------------------------------------------

REGISTRY = "localhost:5000"


def image_watch(_args):
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online", host):
        return
    host = host["id"]
    agent_answers(panel, host)
    image = f"{REGISTRY}/e2e/app:1"
    # A registry of our own: the update is made, not waited for, and Docker
    # Hub's rate limit is asked only for the two images below.
    run("docker", "rm", "-f", "e2e-registry", "e2e-app")
    run("docker", "run", "-d", "--name", "e2e-registry", "-p", "127.0.0.1:5000:5000", "registry:2", check_rc=True)
    wait("the local registry", lambda: run("curl", "-sSf", f"http://{REGISTRY}/v2/").returncode == 0, 60, 2)
    for source in ("busybox:1.36", "alpine:3.20"):
        run("docker", "pull", "-q", source, check_rc=True)
    run("docker", "tag", "busybox:1.36", image, check_rc=True)
    run("docker", "push", "-q", image, check_rc=True)
    run("docker", "rmi", image)
    run("docker", "pull", "-q", image, check_rc=True)  # so it carries the registry's digest
    run("docker", "run", "-d", "--name", "e2e-app", image, "sleep", "3600", check_rc=True)
    # The tag moves on in the registry; the container still runs the old one.
    run("docker", "tag", "alpine:3.20", "e2e-next")
    run("docker", "tag", "e2e-next", image)
    run("docker", "push", "-q", image, check_rc=True)
    run("docker", "tag", "busybox:1.36", image)  # the local tag points at the old image again
    run("docker", "rmi", "e2e-next")

    status, reply = panel.call("PUT", f"/api/v8/hosts/{host}/docker/image-watch", {"enabled": True})
    check("image watch: an admin can switch it on", status == 200 and reply.get("enabled") is True, (status, reply))
    set_env("PANEL_IMAGE_WATCH_EVERY", "20s")
    restart_panel()
    panel = signed_in()

    def found():
        _, answer = panel.get(f"/api/v8/hosts/{host}/docker/image-watch")
        mine = [item for item in answer.get("updates") or [] if item.get("image") == image]
        return answer if mine else None
    answer = wait("the image check to find the newer image", found, 240, 10)
    if not check("image watch: the newer image in the registry is found", answer, panel.get(f"/api/v8/hosts/{host}/docker/image-watch")[1]):
        print(run("journalctl", "-u", "server-panel", "-n", "80", "--no-pager").stdout)
    else:
        check("image watch: the check is dated", bool(answer.get("checkedAt")), answer)
        check("image watch: busybox is not reported as having an update", not any(i.get("image") == "busybox:1.36" and i.get("update") for i in answer.get("updates") or []), answer)

    def alert(state_open=True):
        def probe():
            _, events = panel.get("/api/v8/alert-center/events?limit=200")
            for event in events.get("events") or []:
                if event.get("key") == f"docker-image-updates:{host}":
                    is_open = not event.get("resolvedAt") and event.get("state") not in ("resolved", "closed")
                    names_image = image in (event.get("text") or "")
                    if state_open and is_open and names_image:
                        return event
                    # Other containers on the host (the panel's own postgres,
                    # when Docker Hub rebuilds its tag) may keep the host's
                    # alert open; the test image must be gone from it.
                    if not state_open and (not is_open or not names_image):
                        return event
            return None
        return probe
    event = wait("the image update alert", alert(True), 120, 5)
    check("image watch: the alert is raised for the host and names the image", event, panel.get("/api/v8/alert-center/events?limit=50")[1])

    # Updating the container to the new image closes the alert on the next check.
    run("docker", "pull", "-q", image, check_rc=True)
    run("docker", "rm", "-f", "e2e-app")
    run("docker", "run", "-d", "--name", "e2e-app", image, "sleep", "3600", check_rc=True)
    closed = wait("the alert to close after the update", alert(False), 180, 10)
    check("image watch: updating the container closes the alert", closed, panel.get(f"/api/v8/hosts/{host}/docker/image-watch")[1])

    run("docker", "rm", "-f", "e2e-app", "e2e-registry")
    panel.call("PUT", f"/api/v8/hosts/{host}/docker/image-watch", {"enabled": False})
    set_env("PANEL_IMAGE_WATCH_EVERY", None)
    restart_panel()


# --- the command ledger and the audit chains ---------------------------------

BAD_LEDGER = ("chain", "agent_only", "restarted")


def ledger_events(panel, host, kind):
    _, reply = panel.get(f"/api/v8/log-audit/events?hostId={host}&kind={kind}&limit=500")
    return reply.get("events") or []


def container_id(panel, host, name, timeout=60):
    """The full ID the panel knows a container by: start, stop and remove
    take the ID from the host's Docker snapshot, not a name."""
    def probe():
        _, snapshot = panel.get(f"/api/v8/hosts/{host}/docker")
        for item in snapshot.get("containers") or []:
            if (item.get("name") or "").lstrip("/") == name:
                return item.get("containerId") or item.get("id")
        return None
    return wait(f"container {name} in the panel's Docker snapshot", probe, timeout, 3)


def slug(label):
    return re.sub(r"[^a-z0-9]+", "-", label.lower()).strip("-")


def ledger_mentions(panel, host, needles):
    return [e for e in ledger_events(panel, host, "agent_command")
            if any(needle in json.dumps(e) for needle in needles)]


def ledger_round(panel, host, label):
    """Sends changes through the panel and waits for the Agent's ledger to
    report each of them back."""
    name = f"e2e-ledger-{slug(label)}"
    run("docker", "pull", "-q", "busybox:1.36")
    ok, detail = panel.docker(host, "create", commandProfile="custom", containerName=name, imageRef="busybox:1.36",
                              command=["sleep", "600"], memoryMiB=64, confirm=True)
    check(f"ledger ({label}): docker create through the panel", ok, detail)
    ident = container_id(panel, host, name)
    if not check(f"ledger ({label}): the new container shows in the panel", ident):
        run("docker", "rm", "-f", name)
        return
    for action in ("stop", "start", "stop", "remove"):
        ok, detail = panel.docker(host, action, containerId=ident, confirm=True)
        check(f"ledger ({label}): docker {action} through the panel", ok, detail)
    run("docker", "rm", "-f", name)
    # Each change names the container, by name or by ID, in the ledger.
    needles = (name, ident[:12])
    got = wait(f"the Agent's ledger to report the {label} changes",
               lambda: len(ledger_mentions(panel, host, needles)) >= 5, 300, 10)
    check(f"ledger ({label}): the Agent's ledger lists the 5 changes", got,
          f"{len(ledger_mentions(panel, host, needles))} entries name {name}")


def ledger_clean(panel, host, label):
    findings = [e for e in ledger_events(panel, host, "ledger_check") if (e.get("fields") or {}).get("reason") in BAD_LEDGER]
    check(f"ledger ({label}): no false ledger findings", not findings,
          [(e.get("fields") or {}).get("reason") + ": " + (e.get("message") or "")[:160] for e in findings])


def chains_intact(panel, host, label):
    status, reply = panel.get("/api/v8/audit/verify")
    check(f"audit ({label}): the panel's audit chain is intact", status == 200 and reply.get("intact") is True, reply)
    status, reply = panel.call("POST", f"/api/v8/hosts/{host}/log-audit/verify", {})
    chain = reply.get("chain") or {}
    check(f"audit ({label}): the host's log audit chain is intact", status == 200 and chain.get("intact") is True, reply)
    return reply


def ledger(args):
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online", host):
        return
    host = host["id"]
    check("the Agent answers through its tunnel", agent_answers(panel, host))
    label = args.label or "install"
    ledger_round(panel, host, label)
    ledger_clean(panel, host, label)
    if not args.no_restart:
        # The false alarms were seen after restarts: the Agent's ledger must
        # follow on from where it was, and the panel's reconciling must too.
        run("systemctl", "restart", AGENT_UNIT, check_rc=True)
        restart_panel()
        panel = signed_in()
        wait("the Agent after the restarts", lambda: agent_of(panel, host).get("status") == "online", 180, 5)
        agent_answers(panel, host)
        ledger_round(panel, host, label + " after restarts")
        ledger_clean(panel, host, label + " after restarts")
    chains_intact(panel, host, label)


# --- write paths end to end --------------------------------------------------
# Each scenario creates something through the panel, checks it on the host,
# removes it and checks that nothing is left. They run on a throwaway machine
# with the panel host's own Agent.

class Listener:
    """A local HTTP server: answers GET with a fixed body (the port mapping's
    target) and keeps every POST body (the webhook's receiver)."""

    def __init__(self):
        self.body = "sp-e2e-" + secrets.token_hex(6)
        self.posts = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                raw = outer.body.encode()
                self.send_response(200)
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_POST(self):
                length = int(self.headers.get("Content-Length") or 0)
                outer.posts.append(self.rfile.read(length).decode("utf-8", "replace"))
                self.send_response(200)
                self.send_header("Content-Length", "2")
                self.end_headers()
                self.wfile.write(b"ok")

            def log_message(self, *_):
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()


def http_get(url, timeout=5):
    try:
        with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(url, timeout=timeout) as reply:
            return reply.status, reply.read().decode("utf-8", "replace")
    except (urllib.error.URLError, OSError) as err:
        return None, str(err)


def operation(panel, host, area, **fields):
    status, reply = panel.call("POST", f"/api/v8/hosts/{host}/operations/{area}", {"area": area, "confirm": True, **fields})
    ok = status == 200 and reply.get("success") is not False and (reply.get("result") or {}).get("success") is not False
    return ok, status, reply


def scenario_cron(panel, host):
    name = "sp-e2e-" + secrets.token_hex(4)
    token = "sp-e2e-ran-" + secrets.token_hex(4)
    job = {"name": name, "schedule": "17 3 * * *", "command": f"echo {token}", "scope": "user"}
    ok, status, reply = operation(panel, host, "cron", action="create", **job)
    check("cron: a job is created through the panel", ok, (status, reply))
    _, _, listed = operation(panel, host, "cron", action="list", scope="user")
    check("cron: the new job is in the host's crontab", f"panel:{name}" in json.dumps(listed), listed)
    ok, status, reply = operation(panel, host, "cron", action="run", **job)
    check("cron: running it now runs its command on the host", ok and token in json.dumps(reply), (status, reply))
    ok, status, reply = operation(panel, host, "cron", action="delete", name=name, scope="user")
    check("cron: the job is deleted through the panel", ok, (status, reply))
    _, _, listed = operation(panel, host, "cron", action="list", scope="user")
    check("cron: nothing is left in the crontab", f"panel:{name}" not in json.dumps(listed), listed)


def scenario_port_mapping(panel, host, listener):
    name = "sp-e2e-" + secrets.token_hex(4)
    status, reply = panel.call("POST", "/api/v8/port-mappings", {
        "hostId": host, "name": name, "targetHost": "127.0.0.1", "targetPort": listener.port,
        "allowFrom": ["127.0.0.1/32"], "ttlMinutes": 30})
    mapping = reply.get("mapping") or {}
    if not check("port mapping: created through the panel", status in (200, 201) and mapping.get("id") and mapping.get("listenPort"), (status, reply)):
        return
    port = mapping["listenPort"]
    got = wait("the port mapping to forward", lambda: listener.body in (http_get(f"http://127.0.0.1:{port}/")[1] or ""), 60, 2)
    check("port mapping: the panel's port reaches the service on the host", got, http_get(f"http://127.0.0.1:{port}/"))
    status, reply = panel.call("DELETE", f"/api/v8/port-mappings/{mapping['id']}")
    check("port mapping: deleted through the panel", status == 200, (status, reply))
    _, listed = panel.get("/api/v8/port-mappings")
    check("port mapping: it is gone from the list", all(item.get("id") != mapping["id"] for item in listed.get("mappings") or []), listed)

    def closed():
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=2):
                return False
        except OSError:
            return True
    check("port mapping: the panel no longer listens on its port", wait("the mapping's port to close", closed, 30, 2))


def scenario_alert_delivery(panel, listener):
    _, current = panel.get("/api/v8/notifications/channels")
    before = current.get("channels") or []
    url = f"http://127.0.0.1:{listener.port}/hook-{secrets.token_hex(4)}"
    channel = {"type": "webhook", "name": "sp-e2e webhook", "enabled": True, "events": [], "url": url}
    status, reply = panel.call("PUT", "/api/v8/notifications/channels", {"channels": before + [channel]})
    mine = [item for item in reply.get("channels") or [] if item.get("name") == channel["name"]]
    if not check("alert delivery: a webhook channel is added", status == 200 and mine, (status, reply)):
        return
    sent = len(listener.posts)
    status, reply = panel.call("POST", "/api/v8/notifications/channels/test", {"channelId": mine[0].get("id")})
    check("alert delivery: the test message is accepted", status == 200 and reply.get("success") is not False, (status, reply))
    got = wait("the webhook to receive the test message", lambda: len(listener.posts) > sent, 60, 2)
    check("alert delivery: the webhook receives it", got, listener.posts[-1:] if listener.posts else "nothing received")
    status, reply = panel.call("PUT", "/api/v8/notifications/channels", {"channels": [item for item in reply.get("channels") or panel.get("/api/v8/notifications/channels")[1].get("channels") or [] if item.get("name") != channel["name"]]})
    _, after = panel.get("/api/v8/notifications/channels")
    check("alert delivery: the channel is removed again", status == 200 and not any(item.get("name") == channel["name"] for item in after.get("channels") or []), (status, after))


def scenario_read_only(panel, host):
    """A read-only user with access to the host can read it and is refused on
    every write it tries; nothing it tried is left behind."""
    username = "e2e-ro-" + secrets.token_hex(3)
    secret = "Ro-" + secrets.token_urlsafe(18)
    status, reply = panel.call("POST", "/api/v8/users", {"username": username, "password": secret, "role": "readonly", "mustChangePassword": False})
    user = reply.get("user") or {}
    if not check("read-only user: created", status in (200, 201) and user.get("id"), (status, reply)):
        return
    try:
        status, reply = panel.call("POST", f"/api/v8/users/{user['id']}/hosts", {"hostId": host, "level": "view"})
        check("read-only user: given view access to the host", status == 200, (status, reply))
        viewer = Panel(username, secret)
        if not check("read-only user: can sign in", wait("the read-only user's sign-in", viewer.login, 60, 3)):
            return
        status, reply = viewer.get("/api/v8/hosts")
        check("read-only user: can read the host it was given", status == 200 and any(item.get("id") == host for item in reply.get("hosts") or []), (status, reply))
        name = "sp-e2e-ro-" + secrets.token_hex(3)
        attempts = [
            ("create a cron job", "POST", f"/api/v8/hosts/{host}/operations/cron", {"area": "cron", "action": "create", "name": name, "schedule": "1 1 * * *", "command": "true", "scope": "user", "confirm": True}),
            ("run a command", "POST", f"/api/v8/hosts/{host}/operations/cron", {"area": "cron", "action": "run", "name": name, "command": "true", "confirm": True}),
            ("restart a service", "POST", f"/api/v8/hosts/{host}/operations/services", {"area": "services", "action": "restart", "name": "cron", "confirm": True}),
            ("create a container", "POST", f"/api/v8/hosts/{host}/docker", {"action": "create", "commandProfile": "custom", "containerName": name, "imageRef": "busybox:1.36", "command": ["true"], "confirm": True}),
            ("open a port mapping", "POST", "/api/v8/port-mappings", {"hostId": host, "name": name, "targetHost": "127.0.0.1", "targetPort": 22, "allowFrom": ["127.0.0.1/32"]}),
            ("create a user", "POST", "/api/v8/users", {"username": name, "password": secret, "role": "admin"}),
            ("change notification channels", "PUT", "/api/v8/notifications/channels", {"channels": []}),
        ]
        for label, method, path, body in attempts:
            status, reply = viewer.call(method, path, body)
            check(f"read-only user: refused when it tries to {label}", status in (401, 403), (status, reply))
        _, _, listed = operation(panel, host, "cron", action="list", scope="user")
        check("read-only user: no cron job was left behind", f"panel:{name}" not in json.dumps(listed), listed)
        _, mappings = panel.get("/api/v8/port-mappings")
        check("read-only user: no port mapping was left behind", all(item.get("name") != name for item in mappings.get("mappings") or []), mappings)
        _, users = panel.get("/api/v8/users")
        check("read-only user: no user was left behind", all(item.get("username") != name for item in users.get("users") or []), users)
        check("read-only user: no container was left behind", run("docker", "inspect", name).returncode != 0)
    finally:
        status, reply = panel.call("DELETE", f"/api/v8/users/{user['id']}")
        _, users = panel.get("/api/v8/users")
        check("read-only user: deleted again", status == 200 and all(item.get("id") != user["id"] for item in users.get("users") or []), (status, reply))


def scenarios(_args):
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online", host):
        return
    host = host["id"]
    check("the Agent answers through its tunnel", agent_answers(panel, host))
    listener = Listener()
    try:
        for name, run_scenario in (("cron", lambda: scenario_cron(panel, host)),
                                   ("port mapping", lambda: scenario_port_mapping(panel, host, listener)),
                                   ("alert delivery", lambda: scenario_alert_delivery(panel, listener)),
                                   ("read-only user", lambda: scenario_read_only(panel, host))):
            print(f"== {name}", flush=True)
            try:
                run_scenario()
            except Exception as err:  # one broken scenario must not hide the others
                check(f"{name}: ran to the end", False, repr(err))
    finally:
        listener.close()
    chains_intact(panel, host, "after the scenarios")


# --- the code editor ---------------------------------------------------------

IDE_ROOT = "/srv/ide-e2e"
IDE_MAIN = """import sys


def total(values):
    result = 0
    for value in values:
        result += value
    return result


if __name__ == "__main__":
    answer = total([1, 2, 3, 4])
    print("answer", answer)
    sys.exit(0)
"""


def ide(_args):
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online", host):
        return
    host = host["id"]
    check("the Agent answers through its tunnel", agent_answers(panel, host))
    shutil.rmtree(IDE_ROOT, ignore_errors=True)
    os.makedirs(IDE_ROOT)
    with open(f"{IDE_ROOT}/main.py", "w") as handle:
        handle.write(IDE_MAIN)
    with open(f"{IDE_ROOT}/README.md", "w") as handle:
        handle.write("# ide e2e\nneedle-in-readme\n")
    run("git", "-C", IDE_ROOT, "init", "-q", "-b", "main", check_rc=True)
    run("git", "-C", IDE_ROOT, "config", "user.name", "e2e", check_rc=True)
    run("git", "-C", IDE_ROOT, "config", "user.email", "e2e@example.com", check_rc=True)
    run("git", "-C", IDE_ROOT, "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "add", ".", check_rc=True)
    run("git", "-C", IDE_ROOT, "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "commit", "-q", "-m", "first", check_rc=True)

    status, reply = panel.get(f"/api/v8/ide/hosts/{host}/dirs?path=/srv")
    listed = json.dumps(reply)
    check("browse: /srv lists the project folder", status == 200 and "ide-e2e" in listed, (status, listed[:400]))
    status, reply = panel.get(f"/api/v8/ide/hosts/{host}/dirs")
    check("browse: the start page answers", status == 200 and reply.get("success"), (status, reply))

    status, reply = panel.call("POST", "/api/v8/ide/workspaces", {"hostId": host, "root": IDE_ROOT})
    workspace = (reply.get("workspace") or {}).get("id")
    if not check("open the project", status == 200 and workspace, (status, reply)):
        return
    base = f"/api/v8/ide/workspaces/{workspace}"

    status, reply = panel.get(f"{base}/tree")
    check("tree lists main.py", status == 200 and "main.py" in json.dumps(reply), (status, str(reply)[:400]))
    status, reply = panel.get(f"{base}/file?path=main.py")
    file = reply.get("file") or {}
    check("read main.py", status == 200 and "def total" in str(file.get("content", "")), (status, str(reply)[:400]))
    digest = file.get("hash") or ""

    edited = IDE_MAIN.replace('print("answer", answer)', 'print("answer", answer)\n    print("edited")')
    status, reply = panel.call("PUT", f"{base}/file", {"path": "main.py", "content": edited, "expectedHash": digest})
    check("save main.py", status == 200 and reply.get("success"), (status, reply))
    check("the save is on the host's disk", open(f"{IDE_ROOT}/main.py").read() == edited)
    status, reply = panel.call("PUT", f"{base}/file", {"path": "main.py", "content": IDE_MAIN, "expectedHash": digest})
    check("a save over a changed file is refused", status >= 400 and open(f"{IDE_ROOT}/main.py").read() == edited, (status, reply))

    for op, fields, probe in (("mkdir", {"path": "pkg"}, lambda: os.path.isdir(f"{IDE_ROOT}/pkg")),
                              ("create", {"path": "pkg/new.txt"}, lambda: os.path.isfile(f"{IDE_ROOT}/pkg/new.txt")),
                              ("move", {"path": "pkg/new.txt", "to": "pkg/moved.txt"}, lambda: os.path.isfile(f"{IDE_ROOT}/pkg/moved.txt") and not os.path.exists(f"{IDE_ROOT}/pkg/new.txt")),
                              ("delete", {"path": "pkg"}, lambda: not os.path.exists(f"{IDE_ROOT}/pkg"))):
        status, reply = panel.call("POST", f"{base}/fs", {"op": op, **fields})
        check(f"file op {op}", status == 200 and probe(), (status, reply))
    status, reply = panel.call("POST", f"{base}/fs", {"op": "create", "path": "../escape.txt"})
    check("a path outside the project is refused", status >= 400 and not os.path.exists("/srv/escape.txt"), (status, reply))

    status, reply = panel.get(f"{base}/search?q=needle-in-readme")
    check("search finds text in README.md", status == 200 and "README.md" in json.dumps(reply), (status, str(reply)[:400]))

    status, reply = panel.get(f"{base}/settings")
    check("settings read", status == 200 and reply.get("success"), (status, reply))
    runs = [{"name": "main", "command": "python3 main.py"}]
    status, reply = panel.call("PUT", f"{base}/settings", {"runs": runs, "env": [{"name": "IDE_E2E", "value": "1"}]})
    check("settings save", status == 200 and reply.get("success"), (status, reply))
    status, reply = panel.get(f"{base}/settings")
    check("settings kept", "python3 main.py" in json.dumps(reply), (status, reply))

    status, reply = panel.call("POST", f"{base}/git", {"op": "status"})
    check("git status shows main.py changed", status == 200 and "main.py" in json.dumps(reply), (status, str(reply)[:400]))
    status, reply = panel.call("POST", f"{base}/git", {"op": "commit", "paths": ["main.py"], "message": "edit from the panel"})
    log = run("git", "-C", IDE_ROOT, "log", "-1", "--format=%s").stdout.strip()
    check("git commit lands in the repository", status == 200 and log == "edit from the panel", (status, reply, log))

    status, reply = panel.call("POST", f"{base}/terminals", {"command": "python3 main.py", "name": "e2e"})
    terminal = (reply.get("result") or {}).get("termId")
    if check("terminal opens and runs the program", status == 200 and terminal, (status, reply)):
        def output():
            _, read = panel.get(f"{base}/terminals/{terminal}")
            text = json.dumps(read)
            return text if "answer 10" in text else None
        check("terminal output shows the result", wait("the program's output", output, 60, 2), terminal)
        status, reply = panel.call("DELETE", f"{base}/terminals/{terminal}")
        check("terminal closes", status == 200, (status, reply))

    installed = run("python3", "-m", "pip", "install", "--quiet", "--break-system-packages", "debugpy")
    if installed.returncode != 0:
        installed = run("python3", "-m", "pip", "install", "--quiet", "debugpy")
    if not check("debugpy installed on the runner for the debugger check", installed.returncode == 0, installed.stderr[-400:]):
        return
    line = edited.splitlines().index("        result += value") + 1
    status, reply = panel.call("POST", f"{base}/debug", {"op": "start", "language": "python", "program": "main.py", "breakpoints": {"main.py": [line]}}, timeout=200)
    if not check("debug: start", status == 200 and reply.get("success"), (status, reply)):
        return

    def poll(wanted):
        def probe():
            _, result = panel.call("POST", f"{base}/debug", {"op": "poll", "wait": 10}, timeout=60)
            state = (result.get("result") or {})
            probe.last = state
            return state if state.get("state") in wanted else None
        probe.last = None
        return probe

    stopped_probe = poll({"stopped", "ended", "none"})
    stopped = wait("the breakpoint", stopped_probe, 120, 1)
    if not check("debug: stops at the breakpoint", stopped and stopped.get("state") == "stopped", stopped_probe.last):
        panel.call("POST", f"{base}/debug", {"op": "stop"})
        return
    frames = (stopped.get("stopped") or {}).get("frames") or []
    check("debug: the top frame is total() on the breakpoint line", frames and frames[0].get("line") == line and "total" in str(frames[0].get("name")), frames[:2])
    frame = frames[0].get("id") if frames else 0
    status, reply = panel.call("POST", f"{base}/debug", {"op": "evaluate", "frameId": frame, "expression": "values"})
    check("debug: evaluate reads a variable", status == 200 and "[1, 2, 3, 4]" in json.dumps(reply), (status, reply))
    status, reply = panel.call("POST", f"{base}/debug", {"op": "next"})
    check("debug: step over", status == 200 and reply.get("success"), (status, reply))
    stepped_probe = poll({"stopped", "ended", "none"})
    stepped = wait("the step to stop", stepped_probe, 30, 1)
    check("debug: step over stops on the next line", stepped and stepped.get("state") == "stopped", stepped_probe.last)
    status, reply = panel.call("POST", f"{base}/debug", {"op": "breakpoints", "path": "main.py", "lines": []})
    check("debug: breakpoints cleared", status == 200 and reply.get("success"), (status, reply))
    status, reply = panel.call("POST", f"{base}/debug", {"op": "continue"})
    check("debug: continue", status == 200 and reply.get("success"), (status, reply))
    ended_probe = poll({"ended", "none"})
    ended = wait("the program to end", ended_probe, 90, 1)
    check("debug: runs to the end", ended, ended_probe.last)
    panel.call("POST", f"{base}/debug", {"op": "stop"})
    shutil.rmtree(IDE_ROOT, ignore_errors=True)


# --- the upgrade drill -------------------------------------------------------

def database_counts():
    """Rows per table, read with psql from the panel's own database."""
    url = env_file().get("PANEL_DATABASE_URL", "")
    if not url or not shutil.which("psql"):
        return None
    sql = ("SELECT format('%s %s', table_name, (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %I.%I', table_schema, table_name), false, true, '')))[1]::text) "
           "FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1")
    out = run("psql", url, "-tAc", sql)
    if out.returncode != 0:
        print("psql:", out.stderr.strip()[:300])
        return None
    counts = {}
    for line in out.stdout.splitlines():
        name, _, count = line.partition(" ")
        if name:
            counts[name] = int(count or 0)
    return counts


def fingerprint(values):
    return {key: hashlib.sha256(value.encode()).hexdigest()[:16] for key, value in values.items()}


def seed(args):
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online before the upgrade", host):
        raise SystemExit(1)
    host = host["id"]
    check("the Agent answers through its tunnel before the upgrade", agent_answers(panel, host))
    member, member_password = f"drill{secrets.token_hex(3)}", "Dr1ll-" + secrets.token_urlsafe(12)
    status, reply = panel.call("POST", "/api/v8/users", {"username": member, "password": member_password, "role": "member", "displayName": "Upgrade drill"})
    check("seed: a member account", 200 <= status < 300, (status, reply))
    status, reply = panel.call("PUT", f"/api/v8/hosts/{host}/docker/image-watch", {"enabled": True})
    check("seed: a setting (image watch on)", status == 200, (status, reply))
    run("docker", "pull", "-q", "busybox:1.36")
    ok, detail = panel.docker(host, "create", commandProfile="custom", containerName="drill-keep", imageRef="busybox:1.36",
                              command=["sleep", "86400"], memoryMiB=64, restartPolicy="unless-stopped", confirm=True)
    check("seed: a container made through the panel", ok, detail)
    _, audit = panel.get("/api/v8/audit/verify")
    check("seed: the audit chain is intact before the upgrade", audit.get("intact") is True, audit)
    host_chain = chains_intact(panel, host, "before the upgrade").get("chain") or {}
    state = {
        "host": host,
        "member": member,
        "memberPassword": member_password,
        "agentVersion": agent_of(panel, host).get("version"),
        "version": open("/opt/server-panel/current/VERSION").read().strip(),
        "auditLastSeq": audit.get("lastSeq") or 0,
        "hostChecked": host_chain.get("checked") or 0,
        "env": fingerprint(env_file()),
        "deps": fingerprint(env_file("/etc/server-panel-deps.env")),
        "counts": database_counts(),
        "agentCommands": len(ledger_events(panel, host, "agent_command")),
    }
    with open(args.state, "w") as out:
        json.dump(state, out)
    os.chmod(args.state, 0o600)
    print(f"seeded on {state['version']} (Agent {state['agentVersion']}); {len(state['counts'] or {})} tables counted")


# Tables whose rows come and go by themselves (sign-ins, caches, queues).
# A table here may shrink across an upgrade; any other may not.
VOLATILE_TABLES = {"sessions", "login_attempts", "rate_limits", "locks", "leases"}


def after_upgrade(args):
    state = json.load(open(args.state))
    host = state["host"]
    version = open("/opt/server-panel/current/VERSION").read().strip()
    check("the upgrade changed the version", version != state["version"], f"{state['version']} -> {version}")
    print(f"upgraded {state['version']} -> {version}")

    panel = signed_in()
    check("the admin signs in with the same password", True)
    member = Panel(state["member"], state["memberPassword"])
    check("the member made before the upgrade signs in with the same password", wait("the member's sign-in", member.login, 60, 5))

    wait("the panel host's Agent after the upgrade", lambda: agent_of(panel, host).get("status") == "online", 420, 5)
    agent = agent_of(panel, host)
    check("the panel host's Agent is back online", agent.get("status") == "online", agent)
    check("the Agent answers through its tunnel after the upgrade", agent_answers(panel, host))
    print(f"  Agent {state['agentVersion']} -> {agent.get('version')}")

    _, watch = panel.get(f"/api/v8/hosts/{host}/docker/image-watch")
    check("the setting made before the upgrade is kept", watch.get("enabled") is True, watch)
    ok, snapshot = True, panel.get(f"/api/v8/hosts/{host}/docker")[1]
    names = json.dumps(snapshot)
    check("the container made before the upgrade is still there",
          any((c.get("name") or "").lstrip("/") == "drill-keep" for c in snapshot.get("containers") or []), names[:400])

    env, deps = fingerprint(env_file()), fingerprint(env_file("/etc/server-panel-deps.env"))
    for label, before, after in (("panel", state["env"], env), ("dependencies", state["deps"], deps)):
        lost = sorted(key for key in before if key not in after)
        changed = sorted(key for key in before if key in after and before[key] != after[key])
        check(f"configuration ({label}): nothing removed", not lost, lost)
        check(f"configuration ({label}): nothing changed", not changed, changed)

    counts = database_counts()
    if state.get("counts") is None or counts is None:
        print("SKIP database row counts: psql is not available")
    else:
        gone = sorted(table for table in state["counts"] if table not in counts)
        check("database: no table was dropped", not gone, gone)
        shrank = {table: (state["counts"][table], counts.get(table, 0)) for table in state["counts"]
                  if table not in VOLATILE_TABLES and table in counts and counts[table] < state["counts"][table]}
        check("database: no table lost rows", not shrank, shrank)

    _, audit = panel.get("/api/v8/audit/verify")
    check("audit: the panel's chain is intact across the upgrade", audit.get("intact") is True, audit)
    check("audit: nothing before the upgrade went missing", (audit.get("lastSeq") or 0) >= state["auditLastSeq"], audit)
    # A change after the upgrade must follow on in the Agent's ledger.
    ledger_round(panel, host, "after the upgrade")
    ledger_clean(panel, host, "after the upgrade")
    chains_intact(panel, host, "after the upgrade")
    keep = container_id(panel, host, "drill-keep", 10)
    if keep:
        panel.docker(host, "stop", containerId=keep, confirm=True)
        panel.docker(host, "remove", containerId=keep, confirm=True)


def after_restore(args):
    """Cold standby (plan P-21): the panel was backed up, the server wiped
    (uninstall with PURGE=all) and the panel installed fresh from the backup
    (install.sh --restore). The accounts, settings and data come back; the
    new install's own Agent comes online; the old panel host stays listed."""
    state = json.load(open(args.state))
    version = open("/opt/server-panel/current/VERSION").read().strip()
    check("the restored panel runs the same release", version == state["version"], f"{state['version']} -> {version}")
    panel = signed_in()
    check("the admin signs in with the password from before the backup", True)
    member = Panel(state["member"], state["memberPassword"])
    check("the member signs in with the password from before the backup", wait("the member's sign-in", member.login, 60, 5))
    _, listed = panel.get("/api/v8/hosts")
    ids = [item.get("id") for item in listed.get("hosts") or []]
    check("the hosts from the backup are listed", state["host"] in ids, ids)
    _, watch = panel.get(f"/api/v8/hosts/{state['host']}/docker/image-watch")
    check("the setting from before the backup is kept", watch.get("enabled") is True, watch)
    host = panel_host(panel)
    check("this server's Agent comes online on the restored panel", host)
    if host:
        check("the Agent answers through its tunnel", agent_answers(panel, host["id"]))
    counts = database_counts()
    if state.get("counts") is None or counts is None:
        print("SKIP database row counts: psql is not available")
    else:
        gone = sorted(table for table in state["counts"] if table not in counts)
        check("database: every table is back", not gone, gone)
        shrank = {table: (state["counts"][table], counts.get(table, 0)) for table in state["counts"]
                  if table not in VOLATILE_TABLES and table in counts and counts[table] < state["counts"][table]}
        check("database: no table lost rows", not shrank, shrank)
    _, audit = panel.get("/api/v8/audit/verify")
    check("audit: the chain from before the backup is intact", audit.get("intact") is True, audit)
    check("audit: nothing before the backup went missing", (audit.get("lastSeq") or 0) >= state["auditLastSeq"], audit)


# --- Kubernetes ---------------------------------------------------------------

K3S_LINE = os.environ.get("PANEL_E2E_K3S", "v1.36")
K8S_NS = "e2e-web"
K8S_OTHER_NS = "e2e-other"


def kubectl(*args, check_rc=False):
    return run("k3s", "kubectl", *args, check_rc=check_rc)


def kjson(*args):
    out = kubectl(*args, "-o", "json")
    if out.returncode != 0:
        return None
    try:
        return json.loads(out.stdout)
    except ValueError:
        return None


def task_done(panel, task_id, what, timeout):
    """Waits for a Task Center task (market installs and the like)."""
    def done():
        _, answer = panel.get(f"/api/v8/tasks/{task_id}")
        item = answer.get("task") or answer
        return item if item.get("status") in ("success", "failed", "cancelled", "interrupted") else None
    item = wait(what, done, timeout, 5) or {}
    return item.get("status") == "success", item


def k8s_task_done(panel, cluster, task_id, what, timeout):
    """Waits for a cluster task (backups, restores) in the cluster's task list."""
    def done():
        _, answer = panel.get(f"/api/v8/k8s/clusters/{cluster}/tasks")
        for item in answer.get("tasks") or []:
            if item.get("id") == task_id and item.get("state") not in ("running", "pending", ""):
                return item
        return None
    item = wait(what, done, timeout, 5) or {}
    return item.get("state") == "succeeded", item


def confirmed(plan):
    return [f"{need['index']}:{need['code']}" for need in ((plan or {}).get("decision") or {}).get("confirmations") or []]


def planned_apply(panel, plan_path, apply_path, body):
    """The panel's two steps for a change: preview, then apply what was
    previewed (its digest) with every confirmation accepted."""
    status, preview = panel.call("POST", plan_path, body)
    plan = preview.get("plan") or (preview.get("result") or {}).get("plan") or {}
    if status != 200 or not plan.get("digest") or plan.get("blocked"):
        return False, {"status": status, "preview": preview}
    status, applied = panel.call("POST", apply_path, {**body, "digest": plan["digest"], "confirmed": confirmed(plan)})
    return status in (200, 201, 204) and applied.get("success") is not False, applied


def deployment_ready(name, replicas):
    def probe():
        item = kjson("-n", K8S_NS, "get", "deployment", name)
        status = (item or {}).get("status") or {}
        return status.get("readyReplicas") == replicas and status.get("updatedReplicas") == replicas and status.get("replicas") == replicas
    return probe


def reachable_from(namespace, url, expect=True):
    """A one-off pod in namespace fetches url; True when it answered."""
    pod = "probe-" + secrets.token_hex(3)
    out = kubectl("-n", namespace, "run", pod, "--rm", "-i", "--restart=Never", "--image=busybox:1.36", "--quiet",
                  "--", "wget", "-q", "-T", "5", "-O", "-", url)
    kubectl("-n", namespace, "delete", "pod", pod, "--ignore-not-found", "--wait=false")
    return out.returncode == 0


def tiny_chart(version, message):
    """A Helm chart made here (no repository): one ConfigMap."""
    import io
    import tarfile
    import base64
    files = {
        "e2e-chart/Chart.yaml": f"apiVersion: v2\nname: e2e-chart\nversion: {version}\nappVersion: \"{version}\"\n",
        "e2e-chart/values.yaml": f"message: {message}\n",
        "e2e-chart/templates/configmap.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-note\ndata:\n  message: {{ .Values.message | quote }}\n",
    }
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w:gz") as archive:
        for name, text in files.items():
            data = text.encode()
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(data), 0o644
            archive.addfile(info, io.BytesIO(data))
    return base64.b64encode(buffer.getvalue()).decode()


def k8s(_args):
    """A single-node K3s cluster on the panel host, created and used through
    the panel the way a person would, checked with kubectl on the host, and
    removed again."""
    panel = signed_in()
    host = panel_host(panel)
    if not check("the panel host's Agent is online", host):
        return
    host = host["id"]

    # 1. K3s from the app market, then the cluster through the host's Agent.
    status, reply = panel.call("POST", f"/api/v8/hosts/{host}/market/install", {"appId": "k3s", "version": K3S_LINE, "confirm": True}, timeout=300)
    task = (reply.get("task") or {}).get("id")
    ok, item = task_done(panel, task, "the K3s install", 1200) if task else (False, reply)
    if not check(f"K3s {K3S_LINE} installs from the app market", ok, item):
        print(run("journalctl", "-u", "k3s", "-n", "60", "--no-pager").stdout)
        return
    node_ready = lambda: kubectl("get", "nodes", "-o", "jsonpath={.items[0].status.conditions[?(@.type==\"Ready\")].status}").stdout.strip() == "True"
    check("the K3s node becomes ready", wait("the K3s node", node_ready, 300, 5))
    status, reply = panel.call("POST", "/api/v8/k8s/clusters", {"name": "e2e", "mode": "agent", "hostId": host}, timeout=300)
    cluster = (reply.get("cluster") or {}).get("id")
    if not check("the cluster is added through the host's Agent", status in (200, 201, 204) and cluster, reply):
        return
    base = f"/api/v8/k8s/clusters/{cluster}"
    try:
        k8s_flow(panel, host, cluster, base)
    finally:
        # 10. Removed from the panel, then K3s from the host.
        status, reply = panel.call("DELETE", base)
        check("the cluster is removed from the panel", status in (200, 201, 204), reply)
        _, listed = panel.get("/api/v8/k8s/clusters")
        check("the cluster is gone from the list", not any(c.get("id") == cluster for c in listed.get("clusters") or []), listed)
        status, reply = panel.call("POST", f"/api/v8/hosts/{host}/market/uninstall", {"appId": "k3s", "version": K3S_LINE, "confirm": True}, timeout=300)
        task = (reply.get("task") or {}).get("id")
        ok, item = task_done(panel, task, "the K3s removal", 600) if task else (False, reply)
        check("K3s is uninstalled from the host", ok and not os.path.exists("/usr/local/bin/k3s"), item)


def k8s_flow(panel, host, cluster, base):
    def readiness():
        _, answer = panel.get(f"{base}/readiness")
        return answer if answer.get("success") is not False and answer.get("readiness") else None
    check("readiness answers for the new cluster", wait("readiness", readiness, 180, 5))

    # 2. The web app blueprint: project, Deployment, Service.
    values = {"name": "web", "namespace": K8S_NS, "image": "nginx:1.27-alpine", "port": "80", "replicas": "1", "size": "s"}
    status, preview = panel.call("POST", f"{base}/blueprints/k8s-web-app/plan", {"values": values})
    plan, layout = preview.get("plan") or {}, preview.get("blueprint") or {}
    ok = status in (200, 201, 204) and plan.get("digest") and not plan.get("blocked")
    if ok:
        status, applied = panel.call("POST", f"{base}/blueprints/k8s-web-app/apply",
                                     {"values": values, "objects": layout.get("objects") or [], "digest": plan["digest"], "confirmed": confirmed(plan)})
        ok = status in (200, 201, 204) and applied.get("success") is not False
    if not check("the web app blueprint applies", ok, preview if status != 200 else applied):
        return
    check("the web app becomes ready", wait("the web app", deployment_ready("web", 1), 300, 5))
    service = f"http://web.{K8S_NS}.svc"
    check("the web app answers inside the cluster", wait("the service", lambda: reachable_from(K8S_NS, service), 120, 5))

    # 3. Scale, restart, logs.
    def act(action, **fields):
        body = {"resource": "deployments", "namespace": K8S_NS, "name": "web", "action": action, "preview": True, **fields}
        status, preview = panel.call("POST", f"{base}/action", body)
        plan = preview.get("plan") or {}
        if status != 200 or not plan.get("digest"):
            return False, preview
        status, done = panel.call("POST", f"{base}/action", {**body, "preview": False, "digest": plan["digest"], "confirmed": confirmed(plan)})
        return status in (200, 202) and done.get("success") is not False, done
    ok, detail = act("scale", replicas=3)
    check("scaling to 3 replicas is accepted", ok, detail)
    check("3 replicas become ready", wait("3 replicas", deployment_ready("web", 3), 240, 5))
    before = {p["metadata"]["name"] for p in (kjson("-n", K8S_NS, "get", "pods", "-l", "app.kubernetes.io/name=web") or {}).get("items") or []}
    ok, detail = act("restart")
    check("restarting is accepted", ok, detail)
    def replaced():
        now = {p["metadata"]["name"] for p in (kjson("-n", K8S_NS, "get", "pods", "-l", "app.kubernetes.io/name=web") or {}).get("items") or []
               if (p.get("status") or {}).get("phase") == "Running"}
        return len(now) >= 3 and not (now & before) and deployment_ready("web", 3)()
    check("the restart replaces every pod", wait("new pods", replaced, 300, 5), before)
    pod = next(iter({p["metadata"]["name"] for p in (kjson("-n", K8S_NS, "get", "pods", "-l", "app.kubernetes.io/name=web") or {}).get("items") or []}), "")
    status, logs = panel.call("GET", f"{base}/logs?namespace={K8S_NS}&pod={pod}&download=1&tail=50")
    check("a pod's logs can be read", status in (200, 201, 204) and pod, logs)

    # 4. A blue-green release to a new image, then switched back.
    body = {"namespace": K8S_NS, "name": "web", "container": "web", "image": "nginx:1.28-alpine", "strategy": "bluegreen", "preview": True}
    status, preview = panel.call("POST", f"{base}/releases", body)
    plan, release = preview.get("plan") or {}, preview.get("id")
    ok = status in (200, 201, 204) and plan.get("digest") and release
    if ok:
        status, started = panel.call("POST", f"{base}/releases", {**body, "id": release, "preview": False, "digest": plan["digest"], "confirmed": confirmed(plan)})
        ok = status in (200, 201, 204) and started.get("success") is not False
    if check("a blue-green release starts", ok, preview if not ok else ""):
        def state(*wanted):
            def probe():
                _, answer = panel.get(f"{base}/releases/{release}")
                item = answer.get("release") or {}
                return item if item.get("state") in wanted else None
            return probe
        check("the new version comes up and is watched", wait("the release", state("watching", "undecided"), 420, 5))
        status, reverted = panel.call("POST", f"{base}/releases/{release}/revert")
        check("switching back is accepted", status in (200, 202), reverted)
        check("the release ends switched back", wait("the revert", state("reverted"), 300, 5))
        image = ((kjson("-n", K8S_NS, "get", "deployment", "web") or {}).get("spec") or {}).get("template", {}).get("spec", {}).get("containers", [{}])[0].get("image")
        check("the workload still runs the old image", image == "nginx:1.27-alpine", image)
        panel.call("POST", f"{base}/releases/{release}/cleanup")

    # 5. Network policy: only the same project may reach the app.
    kubectl("create", "namespace", K8S_OTHER_NS)
    check("another project reaches the app before the policy", wait("cross-project access", lambda: reachable_from(K8S_OTHER_NS, service), 120, 5))
    ok, detail = planned_apply(panel, f"{base}/network-policies/plan", f"{base}/network-policies/apply", {"namespace": K8S_NS, "preset": "allow-same-namespace"})
    check("the same-project network policy applies", ok, detail)
    check("another project is refused after the policy", wait("the policy to take effect", lambda: not reachable_from(K8S_OTHER_NS, service), 120, 5))
    check("the same project still reaches the app", reachable_from(K8S_NS, service))
    kubectl("delete", "networkpolicy", "-n", K8S_NS, "-l", "app.kubernetes.io/managed-by=server-panel", "--ignore-not-found")
    kubectl("delete", "namespace", K8S_OTHER_NS, "--wait=false")

    # 6. Helm: a chart uploaded here, installed, then upgraded.
    for version, message in (("0.1.0", "first"), ("0.2.0", "second")):
        ok, detail = planned_apply(panel, f"{base}/helm/plan", f"{base}/helm/apply",
                                   {"namespace": K8S_NS, "release": "note", "upload": tiny_chart(version, message), "values": ""})
        check(f"Helm chart {version} installs", ok, detail)
        got = wait(f"the chart's ConfigMap ({message})", lambda: kubectl("-n", K8S_NS, "get", "configmap", "note-note", "-o", "jsonpath={.data.message}").stdout == message, 120, 3)
        check(f"Helm chart {version} wrote its ConfigMap", got)
    _, releases = panel.get(f"{base}/helm/releases?namespace={K8S_NS}")
    check("the Helm release is listed", "note" in json.dumps(releases), releases)

    # 7. Backup, an accidental delete, restore.
    status, started = panel.call("POST", f"{base}/backups", {"namespace": K8S_NS})
    task = (started.get("task") or {}).get("id")
    ok, item = k8s_task_done(panel, cluster, task, "the backup", 600) if task else (False, started)
    backup = (started.get("backup") or {}).get("id")
    if check("the project backup finishes", ok and backup, item):
        status, removed = panel.call("POST", f"{base}/delete", {"resource": "deployments", "namespace": K8S_NS, "name": "web", "confirmName": "web"})
        check("the workload is deleted", status in (200, 201, 204) and wait("the delete", lambda: kubectl("-n", K8S_NS, "get", "deployment", "web").returncode != 0, 120, 3), removed)
        status, started = panel.call("POST", f"{base}/restore", {"backupId": backup, "namespace": K8S_NS})
        task = (started.get("task") or {}).get("id")
        ok, item = k8s_task_done(panel, cluster, task, "the restore", 600) if task else (False, started)
        check("the restore finishes", ok, item)
        check("the workload is back after the restore", wait("the restored workload", lambda: kubectl("-n", K8S_NS, "get", "deployment", "web").returncode == 0, 180, 5))

    # 8. A change made outside the panel is reported.
    kubectl("-n", K8S_NS, "create", "secret", "generic", "outside", "--from-literal=k=v")
    kubectl("-n", K8S_NS, "label", "deployment", "web", "changed-by=kubectl", "--overwrite")
    def drift():
        _, answer = panel.get(f"{base}/external-changes?namespace={K8S_NS}")
        text = json.dumps(answer.get("report") or {})
        return answer if "kubectl" in text else None
    check("a kubectl change is reported as made outside the panel", wait("the outside change", drift, 180, 10))

    # 9. Log retention: the stack collects the app's lines, and the panel
    # finds them by project.
    ok, detail = planned_apply(panel, f"{base}/log-retention/plan", f"{base}/log-retention/apply", {"retentionDays": 1, "diskLimitGiB": 2})
    if check("the log retention stack applies", ok, detail):
        def log_stack():
            _, answer = panel.get(f"{base}/log-retention")
            return answer if answer.get("ready") or (answer.get("status") or {}).get("ready") else None
        check("the log retention stack becomes ready", wait("the log stack", log_stack, 600, 10))
        marker = "e2e-log-" + secrets.token_hex(3)
        last = {}
        def stored_lines():
            reachable_from(K8S_NS, f"{service}/{marker}")
            status, answer = panel.call("POST", f"{base}/log-retention/query", {"namespace": K8S_NS, "keyword": marker, "sinceMinutes": 30})
            last["panel"] = (status, answer)
            lines = (answer.get("result") or {}).get("lines") or []
            return answer if any(marker in (line.get("message") or "") and line.get("namespace") == K8S_NS for line in lines) else None
        if not check("the app's requests are found in the stored logs by project", wait("the stored log lines", stored_lines, 300, 15), last.get("panel")):
            store = "/api/v1/namespaces/server-panel-logs/services/victoria-logs:9428/proxy/select/logsql/query"
            print("  log store, any line with the marker:", kubectl("get", "--raw", store + "?query=" + urllib.parse.quote(f'_time:30m "{marker}"') + "&limit=3").stdout[:1500])
            print("  log store, any line at all:", kubectl("get", "--raw", store + "?query=" + urllib.parse.quote("_time:30m") + "&limit=2").stdout[:1500])
            print("  fluent-bit:", kubectl("-n", "server-panel-logs", "logs", "ds/fluent-bit", "--tail", "25").stdout[-2500:])
            print("  pods:", kubectl("-n", "server-panel-logs", "get", "pods", "-o", "wide").stdout)

    status, reply = panel.call("POST", f"{base}/projects/delete", {"name": K8S_NS, "confirmName": K8S_NS})
    kubectl("delete", "namespace", K8S_NS, "--wait=false")


def ready(_args):
    panel = signed_in()
    host = panel_host(panel)
    check("the panel host's Agent is online", host)
    if host:
        check("the Agent answers through its tunnel", agent_answers(panel, host["id"]))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=["ready", "image-watch", "ledger", "seed", "after-upgrade", "after-restore", "scenarios", "ide", "k8s"])
    parser.add_argument("--state", default="/root/panel-e2e-state.json")
    parser.add_argument("--label")
    parser.add_argument("--no-restart", action="store_true")
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise SystemExit("run as root")
    {"ready": ready, "image-watch": image_watch, "ledger": ledger, "seed": seed, "after-upgrade": after_upgrade, "after-restore": after_restore, "scenarios": scenarios, "ide": ide, "k8s": k8s}[args.command.replace("_", "-")](args)
    print(f"passed {passed} failed {failed}")
    sys.exit(1 if failed or not passed else 0)


if __name__ == "__main__":
    main()
