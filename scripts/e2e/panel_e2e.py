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
import ssl
import subprocess
import sys
import time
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
                    if is_open == state_open and (not state_open or image in (event.get("text") or "")):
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


def ready(_args):
    panel = signed_in()
    host = panel_host(panel)
    check("the panel host's Agent is online", host)
    if host:
        check("the Agent answers through its tunnel", agent_answers(panel, host["id"]))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=["ready", "image-watch", "ledger", "seed", "after-upgrade"])
    parser.add_argument("--state", default="/root/panel-e2e-state.json")
    parser.add_argument("--label")
    parser.add_argument("--no-restart", action="store_true")
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise SystemExit("run as root")
    {"ready": ready, "image-watch": image_watch, "ledger": ledger, "seed": seed, "after-upgrade": after_upgrade}[args.command.replace("_", "-")](args)
    print(f"passed {passed} failed {failed}")
    sys.exit(1 if failed or not passed else 0)


if __name__ == "__main__":
    main()
