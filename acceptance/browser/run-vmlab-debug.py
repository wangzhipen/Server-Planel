"""Run product browser checks through authenticated SSH; never persist secrets."""
import argparse
import getpass
import hashlib
import os
import select
import socketserver
import subprocess
import threading
import re
import json
import time

import paramiko

parser = argparse.ArgumentParser()
parser.add_argument("--base-url", default="http://127.0.0.1:33001", choices=["http://127.0.0.1:33001", "http://192.168.64.126:3302"])
parser.add_argument("--browser", default="acceptance/browser/v11-vmlab-delivery-real.mjs")
parser.add_argument("--commit", required=True)
parser.add_argument("--vm-id", default="")
parser.add_argument("--configure-provider", action="store_true")
parser.add_argument("--deploy-panel", default="")
parser.add_argument("--deploy-executor", default="")
parser.add_argument("--deploy-broker", default="")
parser.add_argument("--deploy-admin", default="")
parser.add_argument("--revision", type=int, default=24)
parser.add_argument("--diagnose-runtime", action="store_true")
parser.add_argument("--configure-backup-storage", action="store_true")
parser.add_argument("--diagnose-network", action="store_true")
parser.add_argument("--diagnose-ai", action="store_true")
parser.add_argument("--configure-vm-forwarding", action="store_true")
parser.add_argument("--test-vmlab", default="")
parser.add_argument("--test-operations", default="")
parser.add_argument("--test-broker-installer", default="")
parser.add_argument("--test-software", default="")
parser.add_argument("--test-broker-projects", default="")
args = parser.parse_args()
if not re.fullmatch(r"[0-9a-f]{40}", args.commit):
    raise ValueError("full source commit required")
ssh = paramiko.SSHClient()
ssh.load_system_host_keys()
ssh.set_missing_host_key_policy(paramiko.RejectPolicy())
secret = getpass.getpass("SSH password for root@192.168.64.126: ")
ssh.connect("192.168.64.126", username="root", password=secret,
            look_for_keys=False, allow_agent=False, timeout=10)
secret = ""
if args.configure_backup_storage:
    # Persistent, isolated storage only; never relocate existing artifacts.
    backup_root = "/var/lib/server-panel/vm-lab-debug-d952c0f6/backups"
    _, output, errors = ssh.exec_command("runuser -u postgres -- psql -d server_panel_vmlab_debug_d952c0f6 -Atc \"SELECT root FROM v88_backup_storage WHERE id='local'; SELECT count(*) FROM v88_backup_artifacts;\"")
    rows = output.read().decode().strip().splitlines()
    if output.channel.recv_exit_status() != 0 or len(rows) != 2:
        raise RuntimeError("isolated backup storage identity unavailable")
    if rows[0] != backup_root and (rows[0] != "data/v8-backups" or rows[1] != "0"):
        raise RuntimeError("existing backup storage requires explicit preservation; no relocation performed")
    with ssh.open_sftp() as files:
        import stat
        for path in ["/var", "/var/lib", "/var/lib/server-panel", "/var/lib/server-panel/vm-lab-debug-d952c0f6"]:
            if not stat.S_ISDIR(files.lstat(path).st_mode):
                raise RuntimeError("isolated backup parent is not a real directory")
        try:
            if not stat.S_ISDIR(files.lstat(backup_root).st_mode):
                raise RuntimeError("isolated backup root is not a real directory")
        except FileNotFoundError:
            pass
    _, output, _ = ssh.exec_command("install -d -o server-panel -g server-panel -m 0700 " + backup_root)
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("isolated backup directory provisioning failed")
    override = "/run/systemd/system/server-panel-vmlab-debug-d952c0f6-panel.service.d/zzzzzz-backup-storage.conf"
    environment_file = "/run/server-panel-vmlab-debug-d952c0f6/backup-storage.env"
    with ssh.open_sftp() as files:
        originals = {}
        for path in [override, environment_file]:
            try:
                with files.file(path, "r") as config:
                    originals[path] = config.read()
            except FileNotFoundError:
                originals[path] = b"[Service]\n" if path == override else b"# no prior backup storage override\n"
    restart_attempted = False
    try:
        with ssh.open_sftp() as files:
            with files.file(environment_file, "w") as config:
                config.write("PANEL_V8_BACKUP_DIR=" + backup_root + "\n")
            files.chmod(environment_file, 0o600)
            with files.file(override, "w") as config:
                config.write("[Service]\nEnvironmentFile=" + environment_file + "\nReadWriteDirectories=" + backup_root + "\n")
        restart_attempted = True
        _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
        if output.channel.recv_exit_status() != 0:
            raise RuntimeError("isolated backup service restart failed")
        healthy = False
        for _ in range(10):
            _, output, _ = ssh.exec_command("curl -sS --max-time 5 http://127.0.0.1:3300/ready")
            try:
                result = json.loads(output.read().decode())
                healthy = result.get("status") == "ready" and result.get("commit") == args.commit and all(result.get("checks", {}).values())
            except (ValueError, UnicodeDecodeError):
                healthy = False
            if healthy:
                break
            time.sleep(1)
        if not healthy:
            raise RuntimeError("configured isolated backup service identity/ready failed")
    except Exception as err:
        if restart_attempted:
            # Panel startup can persist the absolute storage root in PostgreSQL.
            # Keep the matching env and sandbox allowlist so rollback binaries
            # remain able to write the now-canonical root.
            _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
            recovered = output.channel.recv_exit_status() == 0
            raise RuntimeError("backup path may now be persisted; matching write policy retained, service restarted=" + str(recovered)) from None
        with ssh.open_sftp() as files:
            for path, content in originals.items():
                with files.file(path, "w") as config:
                    config.write(content)
            files.chmod(environment_file, 0o600)
        _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
        restored = output.channel.recv_exit_status() == 0
        raise RuntimeError("backup storage setup failed before startup; previous config restored, service active=" + str(restored)) from None
    print("ISOLATED_BACKUP_STORAGE_CONFIGURED=PASS")
if args.configure_vm_forwarding:
    source = "deploy/vm/configure-nat-forwarding.sh"
    remote = "/opt/server-panel/vmlab-debug-d952c0f6/configure-nat-forwarding.sh"
    content = open(source, "rb").read().replace(b"\r\n", b"\n")
    with ssh.open_sftp() as files:
        with files.file(remote, "w") as script:
            script.write(content)
        files.chmod(remote, 0o700)
    _, output, _ = ssh.exec_command("sha256sum " + remote)
    if output.read().decode().split()[0] != hashlib.sha256(content).hexdigest():
        raise RuntimeError("network prerequisite transfer hash mismatch")
    _, output, errors = ssh.exec_command("sh " + remote)
    message = output.read().decode() + errors.read().decode()
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("network prerequisite failed: " + message[:500])
    print(message)
if args.test_vmlab:
    remote = "/opt/server-panel/vmlab-debug-d952c0f6/vmlab-forwarding-test-" + args.commit[:7]
    with ssh.open_sftp() as files:
        files.put(args.test_vmlab, remote)
        files.chmod(remote, 0o700)
    _, output, errors = ssh.exec_command(remote + " -test.run 'TestNATForwarding|TestExecutorErrorCodes|TestEnsureNetworkDoesNotDefine|TestStartDoesNotBoot' -test.v")
    print(output.read().decode() + errors.read().decode())
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("Linux targeted VM tests failed")
if args.test_operations:
    remote = "/opt/server-panel/vmlab-debug-d952c0f6/website-operations-test-" + args.commit[:7]
    with ssh.open_sftp() as files:
        files.put(args.test_operations, remote)
        files.chmod(remote, 0o700)
    _, output, errors = ssh.exec_command(remote + " -test.run 'TestWebsiteACLDoesNotExpose|TestWebsiteTransactionRestores' -test.v")
    print(output.read().decode() + errors.read().decode())
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("Linux Website transaction/ACL tests failed")
for local_binary, test_pattern, name in [(args.test_broker_projects, "TestProject|TestPolicyRejects|TestRegistryFailure|TestSafeDockerOperation", "broker-project-test"), (args.test_broker_installer, "TestBrokerInstaller", "broker-installer-test"), (args.test_software, "TestBroker", "broker-software-test")]:
    if local_binary:
        remote = "/opt/server-panel/vmlab-debug-d952c0f6/" + name + "-" + args.commit[:7]
        with ssh.open_sftp() as files:
            files.put(local_binary, remote)
            files.chmod(remote, 0o700)
        _, output, errors = ssh.exec_command(remote + " -test.run '" + test_pattern + "' -test.v")
        message = output.read().decode() + errors.read().decode()
        print(message)
        if output.channel.recv_exit_status() != 0:
            raise RuntimeError("Linux broker targeted tests failed")
if args.diagnose_network:
    _, output, _ = ssh.exec_command("virsh -c qemu:///system net-list --all; virsh -c qemu:///system net-dumpxml spvm-00e967256099; sysctl net.ipv4.ip_forward; ip -4 route; iptables -S FORWARD; iptables -S LIBVIRT_FWI; iptables -S LIBVIRT_FWO; iptables -t nat -S POSTROUTING; curl -4 -IL --connect-timeout 5 --max-time 12 https://archive.ubuntu.com/ubuntu/dists/noble/Release 2>&1 | tail -n 7")
    print(output.read().decode())
    ssh.close()
    raise SystemExit(0)
if args.diagnose_ai:
    _, output, _ = ssh.exec_command("journalctl -u server-panel-vmlab-debug-d952c0f6-panel.service --since '-30min' --no-pager -o cat")
    lines = output.read().decode(errors="replace").splitlines()
    # Timing-only records contain no prompts, tool output or credentials.
    safe = []
    for line in lines:
        item = re.search(r"ai trace request_id=([a-zA-Z0-9_-]+) stage=([a-zA-Z0-9_-]+) elapsed_ms=([0-9]+)", line)
        if item:
            safe.append({"requestId":item.group(1), "stage":item.group(2), "elapsedMs":int(item.group(3))})
    print(json.dumps(safe[-35:]))
    ssh.close()
    raise SystemExit(0)
if args.diagnose_runtime:
    _, output, _ = ssh.exec_command("curl -sS --max-time 10 http://127.0.0.1:3300/ready; systemctl show server-panel-vmlab-debug-d952c0f6-panel.service -p ActiveState -p ExecStart --no-pager; df -B1 /var/lib/server-panel/vm-lab-debug-d952c0f6/vm-data")
    print(output.read().decode())
    ssh.close()
    raise SystemExit(0)
if args.deploy_executor:
    if not args.deploy_panel or not 24 <= args.revision <= 99:
        raise ValueError("executor update requires matching Panel update")
    directory = "/opt/server-panel/vmlab-debug-d952c0f6/r" + str(args.revision) + "-" + args.commit[:7] + "-taskstage-route"
    service = "server-panel-vmlab-debug-d952c0f6-executor.service"
    override_dir = "/run/systemd/system/" + service + ".d"
    override = override_dir + "/zzzzzzzz-vmlab-current-integration.conf"
    _, output, _ = ssh.exec_command("mkdir -p " + directory + " " + override_dir)
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("executor debug staging creation failed")
    with open(args.deploy_executor, "rb") as binary:
        executor_hash = hashlib.sha256(binary.read()).hexdigest()
    with ssh.open_sftp() as files:
        try:
            with files.file(override, "r") as config:
                previous_executor = config.read()
        except FileNotFoundError:
            previous_executor = b"[Service]\n"
        files.put(args.deploy_executor, directory + "/server-panel-vm-executor")
        files.chmod(directory + "/server-panel-vm-executor", 0o755)
        _, output, _ = ssh.exec_command("sha256sum " + directory + "/server-panel-vm-executor")
        if output.read().decode().split()[0] != executor_hash:
            raise RuntimeError("executor transfer hash mismatch")
        with files.file(override, "w") as config:
            config.write("[Service]\nExecStart=\nExecStart=" + directory + "/server-panel-vm-executor --socket=/run/server-panel-vmlab-debug-d952c0f6-executor-runtime/executor.sock --panel-user=server-panel --data-dir=/var/lib/server-panel/vm-lab-debug-d952c0f6/vm-data\n")
    _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart " + service + " && systemctl is-active --quiet " + service)
    if output.channel.recv_exit_status() != 0:
        with ssh.open_sftp() as files:
            with files.file(override, "w") as config:
                config.write(previous_executor)
        ssh.exec_command("systemctl daemon-reload && systemctl restart " + service)[1].channel.recv_exit_status()
        raise RuntimeError("executor restart failed; previous override restored")
    print("DEBUG_EXECUTOR_SHA256=" + executor_hash)
if args.deploy_panel:
    if args.revision < 24 or args.revision > 99:
        raise ValueError("debug revision outside controlled range")
    directory = "/opt/server-panel/vmlab-debug-d952c0f6/r" + str(args.revision) + "-" + args.commit[:7] + "-taskstage-route"
    _, output, _ = ssh.exec_command("mkdir -p " + directory)
    if output.channel.recv_exit_status() != 0:
        raise RuntimeError("debug directory creation failed")
    with open(args.deploy_panel, "rb") as binary:
        expected_hash = hashlib.file_digest(binary, "sha256").hexdigest() if hasattr(hashlib, "file_digest") else hashlib.sha256(binary.read()).hexdigest()
    if args.deploy_broker:
        with open(args.deploy_broker, "rb") as binary:
            broker_hash = hashlib.sha256(binary.read()).hexdigest()
        with ssh.open_sftp() as broker_files:
            broker_files.put(args.deploy_broker, directory + "/server-panel-docker-broker")
            broker_files.chmod(directory + "/server-panel-docker-broker", 0o755)
            _, output, _ = ssh.exec_command("sha256sum " + directory + "/server-panel-docker-broker")
            if output.read().decode().split()[0] != broker_hash:
                raise RuntimeError("broker component transfer hash mismatch")
            with broker_files.file(directory + "/SHA256SUMS", "w") as checksum_file:
                checksum_file.write(expected_hash + "  server-panel\n" + broker_hash + "  server-panel-docker-broker\n")
            broker_files.chmod(directory + "/SHA256SUMS", 0o644)
        print("DEBUG_BROKER_SHA256=" + broker_hash)
    sftp = ssh.open_sftp()
    override = "/run/systemd/system/server-panel-vmlab-debug-d952c0f6-panel.service.d/zzzzzzz-vmlab-current-integration.conf"
    # Preserve the exact previous integration override; no Release or database
    # files are involved in this component-only update.
    with sftp.file(override, "r") as config:
        previous_override = config.read()
    try:
        sftp.put(args.deploy_panel, directory + "/server-panel")
        sftp.chmod(directory + "/server-panel", 0o755)
        _, output, _ = ssh.exec_command("sha256sum " + directory + "/server-panel")
        if output.read().decode().split()[0] != expected_hash:
            raise RuntimeError("uploaded Panel hash mismatch")
        with sftp.file(override, "w") as config:
            config.write("[Service]\nExecStart=\nExecStart=" + directory + "/server-panel\n")
    finally:
        sftp.close()
    _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
    if output.channel.recv_exit_status() != 0:
        with ssh.open_sftp() as rollback_files:
            with rollback_files.file(override, "w") as config:
                config.write(previous_override)
        _, rollback_output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
        restored = rollback_output.channel.recv_exit_status() == 0
        raise RuntimeError("isolated Panel restart failed; previous override restored=" + str(restored))
    ready = False
    last_ready_response = None
    for _ in range(10):
        _, output, _ = ssh.exec_command("curl -sS --max-time 5 http://127.0.0.1:3300/ready")
        try:
            result = json.loads(output.read().decode())
            last_ready_response = result
            ready = result.get("status") == "ready" and result.get("commit") == args.commit and all(result.get("checks", {}).values())
        except (ValueError, UnicodeDecodeError):
            last_ready_response = {"response": "unparseable"}
            ready = False
        if ready:
            break
        time.sleep(1)
    if not ready:
        # Keep failed isolated updates diagnosable without dumping service logs
        # or any configuration that may contain credentials.
        print("UPDATED_DEBUG_READY_LAST_RESPONSE=" + json.dumps(last_ready_response, sort_keys=True))
        with ssh.open_sftp() as rollback_files:
            with rollback_files.file(override, "w") as config:
                config.write(previous_override)
        _, output, _ = ssh.exec_command("systemctl daemon-reload && systemctl restart server-panel-vmlab-debug-d952c0f6-panel.service")
        restored = output.channel.recv_exit_status() == 0
        raise RuntimeError("updated debug Panel not ready; previous component override restored=" + str(restored))
    print("DEBUG_PANEL_SHA256=" + expected_hash)


admin_remote = "/opt/server-panel/vmlab-debug-d952c0f6/r16-48cccd3/panel-admin"
if args.deploy_admin:
    if args.revision < 24 or args.revision > 99:
        raise ValueError("debug revision outside controlled range")
    admin_remote = "/opt/server-panel/vmlab-debug-d952c0f6/panel-admin-" + args.commit[:7]
    data = open(args.deploy_admin, "rb").read()
    with ssh.open_sftp() as files:
        files.put(args.deploy_admin, admin_remote)
        files.chmod(admin_remote, 0o700)
    _, output, _ = ssh.exec_command("sha256sum " + admin_remote)
    if output.read().decode().split()[0] != hashlib.sha256(data).hexdigest():
        raise RuntimeError("admin tool transfer hash mismatch")

class Forward(socketserver.BaseRequestHandler):
    def handle(self):
        channel = ssh.get_transport().open_channel(
            "direct-tcpip", ("127.0.0.1", 3300), self.request.getpeername())
        try:
            while True:
                readable, _, _ = select.select([channel, self.request], [], [], 10)
                for source in readable:
                    data = source.recv(65536)
                    if not data:
                        return
                    (self.request if source is channel else channel).sendall(data)
        except (ConnectionResetError, BrokenPipeError):
            # Browser navigation closes old forwarded sockets normally.
            return
        finally:
            channel.close()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


server = Server(("127.0.0.1", 33001), Forward)
threading.Thread(target=server.serve_forever, daemon=True).start()
password = ""
try:
    command = ("bash -lc 'set -a; . /run/server-panel-vmlab-debug-d952c0f6/panel.env; "
               "set +a; export PANEL_ADMIN_USER=compose-acceptance-20260928 "
               "PANEL_ADMIN_ACTION=reset-password; exec " +
               admin_remote + "'")
    _, output, _ = ssh.exec_command(command)
    password = output.read().decode().strip()
    if output.channel.recv_exit_status() != 0 or not password:
        raise RuntimeError("temporary administrator reset failed")
    environment = os.environ.copy()
    environment.update(PANEL_ACCEPTANCE_BASE_URL=args.base_url,
                       PANEL_ACCEPTANCE_ADMIN_USER="compose-acceptance-20260928",
                       PANEL_ACCEPTANCE_ADMIN_PASSWORD=password,
                       PANEL_ACCEPTANCE_EXPECT_COMMIT=args.commit)
    if args.vm_id:
        environment["PANEL_ACCEPTANCE_VM_ID"] = args.vm_id
    if args.configure_provider:
        environment["PANEL_ACCEPTANCE_PROVIDER_KEY"] = getpass.getpass("Authorized test Provider API key: ")
    result = subprocess.run(["node", args.browser], env=environment,
                            capture_output=True, text=True, encoding="utf-8")
    output = (result.stdout + result.stderr).replace(password, "[REDACTED]")
    provider_key = environment.get("PANEL_ACCEPTANCE_PROVIDER_KEY", "")
    if provider_key:
        output = output.replace(provider_key, "[REDACTED]")
    print(output)
    raise SystemExit(result.returncode)
finally:
    password = ""
    server.shutdown()
    ssh.close()
