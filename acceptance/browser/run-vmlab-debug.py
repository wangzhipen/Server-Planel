"""Run product browser checks through authenticated SSH; never persist secrets."""
import argparse
import getpass
import os
import select
import socketserver
import subprocess
import threading

import paramiko

parser = argparse.ArgumentParser()
parser.add_argument("--browser", default="acceptance/browser/v11-vmlab-delivery-real.mjs")
parser.add_argument("--commit", required=True)
parser.add_argument("--vm-id", default="")
parser.add_argument("--configure-provider", action="store_true")
args = parser.parse_args()
ssh = paramiko.SSHClient()
ssh.load_system_host_keys()
ssh.set_missing_host_key_policy(paramiko.RejectPolicy())
secret = getpass.getpass("SSH password for root@192.168.64.126: ")
ssh.connect("192.168.64.126", username="root", password=secret,
            look_for_keys=False, allow_agent=False, timeout=10)
secret = ""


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
               "PANEL_ADMIN_ACTION=reset-password; exec "
               "/opt/server-panel/vmlab-debug-d952c0f6/r16-48cccd3/panel-admin'")
    _, output, _ = ssh.exec_command(command)
    password = output.read().decode().strip()
    if output.channel.recv_exit_status() != 0 or not password:
        raise RuntimeError("temporary administrator reset failed")
    environment = os.environ.copy()
    environment.update(PANEL_ACCEPTANCE_BASE_URL="http://127.0.0.1:33001",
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
