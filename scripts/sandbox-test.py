#!/usr/bin/env python3
"""Runs the background helpers under the systemd units they ship with, on a
machine with a real Docker, and calls what they offer. Unit tests run as an
unrestricted user, so a helper that its unit forbids the network, a capability
or a directory passes them and fails at the user's (the image update check
did). For throwaway machines only (GitHub Actions): it installs the units and
creates and removes containers.

    sudo python3 scripts/sandbox-test.py BIN_DIR    # an installed release
"""
import grp
import json
import os
import pwd
import socket
import subprocess
import sys
import time

BIN = os.path.abspath(sys.argv[1])
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
passed = failed = 0


def run(*args):
    return subprocess.run(args, capture_output=True, text=True)


def check(name, ok, detail=""):
    global passed, failed
    if ok:
        passed += 1
        print("PASS", name, flush=True)
    else:
        failed += 1
        print("FAIL", name, str(detail)[:600], flush=True)


def post(path, url, body, timeout=180):
    data = json.dumps(body).encode()
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(timeout)
        conn.connect(path)
        conn.sendall(b"POST %s HTTP/1.0\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n" % (url.encode(), len(data)) + data)
        raw = b""
        while True:
            part = conn.recv(65536)
            if not part:
                break
            raw += part
    head, _, text = raw.partition(b"\r\n\r\n")
    try:
        return int(head.split()[1]), json.loads(text)
    except (ValueError, IndexError):
        return 0, {"error": raw[:300].decode("utf-8", "replace")}


def unit(name):
    """Installs a unit exactly as it ships and starts it."""
    with open(f"{ROOT}/deploy/systemd/{name}") as source:
        text = source.read().replace("\r", "")
    with open(f"/etc/systemd/system/{name}", "w") as target:
        target.write(text)
    run("systemctl", "daemon-reload")
    run("systemctl", "restart", name)
    time.sleep(2)
    state = run("systemctl", "is-active", name).stdout.strip()
    check(f"{name} starts", state == "active", run("journalctl", "-u", name, "-n", "15", "--no-pager").stdout)
    return state == "active"


def ensure_account(name):
    try:
        pwd.getpwnam(name)
    except KeyError:
        run("useradd", "--system", "--no-create-home", "--shell", "/usr/sbin/nologin", name)


def ensure_group(name):
    try:
        grp.getgrnam(name)
    except KeyError:
        run("groupadd", "--system", name)


def docker_broker():
    ensure_account("server-panel-v8-agent")
    ensure_group("panel-docker-broker")
    os.makedirs("/etc/docker", exist_ok=True)
    docker = run("sh", "-c", "command -v docker").stdout.strip()
    with open("/etc/server-panel-docker-broker.env", "w") as env:
        env.write(f"PANEL_AGENT_USER=server-panel-v8-agent\nPANEL_DOCKER_BINARY={docker}\n")
    run("install", "-m", "755", f"{BIN}/server-panel-docker-broker", "/usr/local/sbin/server-panel-docker-broker")
    if not unit("server-panel-docker-broker.service"):
        return

    def ask(action, **fields):
        return post("/run/server-panel-docker-broker/broker.sock", "/v1/action", {"action": action, **fields}, 600)

    def works(name, action, **fields):
        status, reply = ask(action, **fields)
        check(f"docker: {name}", status == 200 and reply.get("success"), (status, reply))
        return reply

    works("status", "status")
    works("pull an image", "image_pull", imageRef="busybox:1.36", confirm=True)
    for action in ("containers", "images", "volumes", "networks", "compose_ls", "registry_mirrors"):
        works(action, action)
    # The engine asks the registries; the broker has no network of its own.
    reply = works("image update check", "image_updates")
    try:
        items = json.loads(reply.get("output") or "[]")
        mine = [item for item in items if item.get("image") == "busybox:1.36"]
        check("docker: the update check reaches the registry", mine and not mine[0].get("error"), items)
    except ValueError:
        check("docker: the update check answers in JSON", False, reply)
    works("create a network", "network_create", networkName="sandbox-net", networkDriver="bridge", confirm=True)
    works("create a container", "create", commandProfile="custom", containerName="sandbox-box", imageRef="busybox:1.36",
          command=["sleep", "600"], env=["A=b"], binds=["sandbox-data:/data"], ports=["127.0.0.1:18080:80"], restartPolicy="unless-stopped", memoryMiB=64, confirm=True)
    for action in ("stop", "start", "restart"):
        works(action, action, containerId="sandbox-box", confirm=True)
    works("logs", "logs", containerId="sandbox-box", tail=10)
    works("inspect", "inspect", containerId="sandbox-box")
    works("update a container", "container_update", containerId="sandbox-box", confirm=True)
    project = dict(projectOwner="sandbox", projectName="demo", confirm=True)
    compose = ("services:\n  box:\n    image: busybox:1.36\n    command: [\"sleep\", \"600\"]\n    cpus: 0.1\n    mem_limit: 64m\n")
    works("save a project", "project_save", composeContent=compose, **project)
    works("start a project", "project_up", **project)
    for action in ("project_ps", "project_logs", "project_stop", "project_restart", "project_down"):
        works(action, action, **project)
    works("uninstall a project", "project_uninstall", deleteData=True, **project)
    # A running container is not deleted; the page stops it first.
    works("stop before removing", "stop", containerId="sandbox-box", confirm=True)
    works("remove a container", "remove", containerId="sandbox-box", confirm=True)
    listed = ask("networks")[1].get("networks") or []
    network = next((item for item in listed if item.get("name") == "sandbox-net"), {})
    works("remove a network", "network_remove", networkId=network.get("id") or network.get("networkId") or "sandbox-net", confirm=True)
    before = open("/etc/docker/daemon.json").read() if os.path.exists("/etc/docker/daemon.json") else None
    works("set registry mirrors", "registry_mirrors_set", mirrors=["https://mirror.gcr.io"], confirm=True)
    reply = works("mirrors are in use after a reload", "registry_mirrors")
    check("docker: no restart needed", not reply.get("restartRequired"), reply)
    if before is None:
        os.remove("/etc/docker/daemon.json")
    else:
        open("/etc/docker/daemon.json", "w").write(before)
    run("systemctl", "reload", "docker")
    # What the sandbox must keep away.
    status, reply = ask("create", commandProfile="custom", containerName="sandbox-bad", imageRef="busybox:1.36", binds=["/etc:/host"], confirm=True)
    check("docker: system directories stay refused", not reply.get("success"), reply)


def vm_executor():
    ensure_account("server-panel")
    ensure_group("server-panel")
    os.makedirs("/var/lib/server-panel/vm-data", exist_ok=True)
    os.makedirs("/run/libvirt", exist_ok=True)
    run("install", "-m", "755", f"{BIN}/server-panel-vm-executor", "/usr/local/sbin/server-panel-vm-executor")
    if not unit("server-panel-vm-executor.service"):
        return
    # Only the panel's account may ask: root itself is refused.
    status, _ = post("/run/server-panel-vm-executor/executor.sock", "/v1/execute", {"operation": "probe"}, 60)
    check("vm: other accounts are refused", status == 403, status)
    code = ("import sys; sys.argv=['x','/nonexistent']; import socket,json;"
            "s=socket.socket(socket.AF_UNIX); s.settimeout(60); s.connect('/run/server-panel-vm-executor/executor.sock');"
            "b=b'{\"operation\":\"probe\"}';"
            "s.sendall(b'POST /v1/execute HTTP/1.0\\r\\nContent-Type: application/json\\r\\nContent-Length: %d\\r\\n\\r\\n'%len(b)+b);"
            "print(s.recv(65536).decode())")
    out = run("runuser", "-u", "server-panel", "--", "python3", "-c", code)
    check("vm: the panel's account is answered", "HTTP/1" in out.stdout and " 403 " not in out.stdout.split("\r\n")[0] and "invalid_input" not in out.stdout, out.stdout + out.stderr)


def installed_services():
    for name in ("server-panel", "server-panel-software-broker", "server-panel-agent-v8"):
        if run("systemctl", "cat", f"{name}.service").returncode != 0:
            print("SKIP", name, "is not installed")
            continue
        check(f"{name} is active", run("systemctl", "is-active", name).stdout.strip() == "active",
              run("journalctl", "-u", name, "-n", "20", "--no-pager").stdout)
    denied = run("sh", "-c", "journalctl -b --no-pager -u 'server-panel*' | grep -iE 'operation not permitted|permission denied|read-only file system' | head -n 8").stdout
    check("nothing was refused by a sandbox", not denied.strip(), denied)


if os.geteuid() != 0:
    sys.exit("run as root")
docker_broker()
vm_executor()
installed_services()
print(f"passed {passed} failed {failed}")
sys.exit(1 if failed else 0)
