#!/usr/bin/env python3
"""Persistent Agent WSS channel for PTY shells, file uploads, and TCP relays."""
import base64
import fcntl
import hashlib
import json
import os
import posixpath
import pty
import select
import shlex
import signal
import socket
import ssl
import struct
import subprocess
import threading
import time
from urllib.parse import urlparse

INSTALL_DIR = '/opt/server-panel-agent'
MAX_FRAME = 128 * 1024


def read_config():
    result = {}
    with open(INSTALL_DIR + '/agent.env', encoding='utf-8') as handle:
        for line in handle:
            key, _, value = line.strip().partition('=')
            result[key] = shlex.split(value)[0] if value else ''
    return result


class WebSocket:
    def __init__(self, config):
        parsed = urlparse(config['SERVER'])
        host, port = parsed.hostname, parsed.port or 443
        raw = socket.create_connection((host, port), timeout=20)
        context = ssl.create_default_context(cafile=config.get('AGENT_CA') or None)
        self.sock = context.wrap_socket(raw, server_hostname=host)
        key = base64.b64encode(os.urandom(16)).decode()
        path = (parsed.path.rstrip('/') or '') + '/ws/agent?agentId=' + config['AGENT_ID']
        request = (
            f'GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\nUpgrade: websocket\r\n'
            f'Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n'
            f'Authorization: Agent {config["AGENT_TOKEN"]}\r\n\r\n'
        )
        self.sock.sendall(request.encode())
        response = b''
        while b'\r\n\r\n' not in response:
            response += self.sock.recv(4096)
            if len(response) > 16384: raise RuntimeError('WebSocket handshake is too large')
        if not response.startswith(b'HTTP/1.1 101'):
            raise RuntimeError('Agent WebSocket authentication failed')
        expected = base64.b64encode(hashlib.sha1((key + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').encode()).digest())
        if expected.lower() not in response.lower(): raise RuntimeError('WebSocket handshake validation failed')
        # The connect timeout must not become an idle read timeout for the
        # persistent control channel. Server ping/pong owns liveness checks.
        self.sock.settimeout(None)
        self.lock = threading.Lock()

    def send(self, message, opcode=1):
        payload = message.encode() if isinstance(message, str) else message
        mask = os.urandom(4); length = len(payload)
        header = bytearray([0x80 | opcode])
        if length < 126: header.append(0x80 | length)
        elif length < 65536: header.extend([0x80 | 126]); header.extend(struct.pack('!H', length))
        else: header.extend([0x80 | 127]); header.extend(struct.pack('!Q', length))
        masked = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
        with self.lock: self.sock.sendall(bytes(header) + mask + masked)

    def json(self, value): self.send(json.dumps(value, separators=(',', ':')))

    def receive(self):
        head = self._read(2); opcode = head[0] & 0x0f; length = head[1] & 0x7f
        if length == 126: length = struct.unpack('!H', self._read(2))[0]
        elif length == 127: length = struct.unpack('!Q', self._read(8))[0]
        if length > MAX_FRAME: raise RuntimeError('Agent frame is too large')
        payload = self._read(length)
        if opcode == 8: raise EOFError()
        if opcode == 9: self.send(payload, 10); return None
        return json.loads(payload.decode()) if opcode == 1 else None

    def _read(self, length):
        chunks = bytearray()
        while len(chunks) < length:
            chunk = self.sock.recv(length - len(chunks))
            if not chunk: raise EOFError()
            chunks.extend(chunk)
        return bytes(chunks)

    def close(self):
        try: self.sock.close()
        except OSError: pass


class AgentRuntime:
    def __init__(self, ws): self.ws, self.shells, self.tunnels, self.uploads = ws, {}, {}, {}

    def emit(self, value):
        try: self.ws.json(value)
        except OSError: pass

    def open_shell(self, message):
        session_id = str(message.get('sessionId', ''))
        if not session_id or session_id in self.shells: return
        master, slave = pty.openpty()
        process = subprocess.Popen(['/bin/bash', '-l'], stdin=slave, stdout=slave, stderr=slave, close_fds=True, preexec_fn=os.setsid)
        os.close(slave); self.shells[session_id] = (process, master)
        self.resize_shell(message)
        self.emit({'type': 'shell.opened', 'sessionId': session_id})
        def pump():
            try:
                while process.poll() is None:
                    ready, _, _ = select.select([master], [], [], 1)
                    if ready:
                        data = os.read(master, 32768)
                        if data: self.emit({'type': 'shell.output', 'sessionId': session_id, 'data': data.decode('utf-8', 'replace')})
            except OSError: pass
            finally:
                self.close_shell(session_id, notify=False)
                self.emit({'type': 'shell.closed', 'sessionId': session_id, 'message': 'Agent Shell 会话结束'})
        threading.Thread(target=pump, daemon=True).start()

    def resize_shell(self, message):
        session = self.shells.get(str(message.get('sessionId', '')))
        if not session: return
        rows = max(5, min(300, int(message.get('rows', 30)))); cols = max(20, min(500, int(message.get('cols', 120))))
        fcntl.ioctl(session[1], 0x5414, struct.pack('HHHH', rows, cols, 0, 0))

    def close_shell(self, session_id, notify=True):
        session = self.shells.pop(str(session_id), None)
        if not session: return
        process, master = session
        try: os.killpg(os.getpgid(process.pid), signal.SIGHUP)
        except OSError: pass
        try: os.close(master)
        except OSError: pass
        if notify: self.emit({'type': 'shell.closed', 'sessionId': str(session_id)})

    def open_tcp(self, message):
        session_id = str(message.get('sessionId', '')); port = int(message.get('port', 0))
        if not session_id or port not in (22, 3389, 5900): return self.emit({'type': 'tcp.error', 'sessionId': session_id, 'message': 'TCP target is not allowed'})
        try: target = socket.create_connection(('127.0.0.1', port), timeout=10)
        except OSError as error: return self.emit({'type': 'tcp.error', 'sessionId': session_id, 'message': str(error)})
        self.tunnels[session_id] = target; self.emit({'type': 'tcp.opened', 'sessionId': session_id})
        def pump():
            try:
                while True:
                    data = target.recv(32768)
                    if not data: break
                    self.emit({'type': 'tcp.data', 'sessionId': session_id, 'data': base64.b64encode(data).decode()})
            except OSError: pass
            finally: self.close_tcp(session_id); self.emit({'type': 'tcp.closed', 'sessionId': session_id})
        threading.Thread(target=pump, daemon=True).start()

    def close_tcp(self, session_id):
        target = self.tunnels.pop(str(session_id), None)
        if target:
            try: target.close()
            except OSError: pass

    def open_file(self, message):
        transfer_id = str(message.get('transferId', ''))
        directory = posixpath.normpath(str(message.get('directory', '')))
        name = str(message.get('name', ''))
        size = int(message.get('size', -1))
        blocked = directory == '/' or any(directory == prefix or directory.startswith(prefix + '/') for prefix in ('/proc', '/sys', '/dev', '/boot', '/etc'))
        if not transfer_id or transfer_id in self.uploads or not directory.startswith('/') or '..' in directory.split('/') or blocked:
            return self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': 'Upload directory is not allowed'})
        if not name or name != posixpath.basename(name) or '/' in name or '\\' in name or len(name.encode('utf-8')) > 240:
            return self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': 'Upload file name is invalid'})
        if size < 0 or size > 5 * 1024 * 1024 * 1024:
            return self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': 'Upload file size is invalid'})
        try:
            os.makedirs(directory, mode=0o750, exist_ok=True)
            destination = posixpath.join(directory, name)
            temporary = posixpath.join(directory, '.' + name + '.panel-upload-' + transfer_id + '.part')
            handle = open(temporary, 'xb')
            self.uploads[transfer_id] = {'handle': handle, 'temporary': temporary, 'destination': destination, 'expected': size, 'written': 0, 'sequence': 0, 'checksum': hashlib.sha256()}
            self.emit({'type': 'file.opened', 'transferId': transfer_id})
        except (OSError, ValueError) as error:
            self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': str(error)})

    def write_file(self, message):
        transfer_id = str(message.get('transferId', '')); upload = self.uploads.get(transfer_id)
        if not upload: return self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': 'Upload is not open'})
        try:
            sequence = int(message.get('sequence', -1))
            if sequence != upload['sequence']: raise ValueError('Upload chunk sequence is invalid')
            data = base64.b64decode(message.get('data', ''), validate=True)
            if len(data) > 64 * 1024 or upload['written'] + len(data) > upload['expected']: raise ValueError('Upload chunk size is invalid')
            upload['handle'].write(data); upload['checksum'].update(data); upload['written'] += len(data); upload['sequence'] += 1
            self.emit({'type': 'file.ack', 'transferId': transfer_id, 'sequence': sequence})
        except (OSError, ValueError) as error:
            self.abort_file(transfer_id); self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': str(error)})

    def close_file(self, message):
        transfer_id = str(message.get('transferId', '')); upload = self.uploads.pop(transfer_id, None)
        if not upload: return self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': 'Upload is not open'})
        try:
            declared = int(message.get('size', -1))
            if declared != upload['expected'] or upload['written'] != upload['expected']: raise ValueError('Upload size does not match')
            checksum = upload['checksum'].hexdigest()
            if str(message.get('checksum', '')).lower() != checksum: raise ValueError('Upload SHA-256 checksum does not match')
            upload['handle'].flush(); os.fsync(upload['handle'].fileno()); upload['handle'].close()
            if os.path.exists(upload['destination']): raise ValueError('Upload destination already exists')
            os.rename(upload['temporary'], upload['destination'])
            self.emit({'type': 'file.completed', 'transferId': transfer_id, 'path': upload['destination'], 'checksum': checksum})
        except (OSError, ValueError) as error:
            try: upload['handle'].close()
            except OSError: pass
            self.emit({'type': 'file.error', 'transferId': transfer_id, 'message': str(error)})

    def abort_file(self, transfer_id):
        upload = self.uploads.pop(str(transfer_id), None)
        if not upload: return
        try: upload['handle'].close()
        except OSError: pass

    def handle(self, message):
        kind = message.get('type')
        if kind == 'shell.open': self.open_shell(message)
        elif kind == 'shell.input':
            session = self.shells.get(str(message.get('sessionId', '')))
            if session: os.write(session[1], str(message.get('data', '')).encode())
        elif kind == 'shell.resize': self.resize_shell(message)
        elif kind == 'shell.close': self.close_shell(message.get('sessionId'))
        elif kind == 'tcp.open': self.open_tcp(message)
        elif kind == 'tcp.data':
            target = self.tunnels.get(str(message.get('sessionId', '')))
            if target: target.sendall(base64.b64decode(message.get('data', ''), validate=True))
        elif kind == 'tcp.close': self.close_tcp(message.get('sessionId'))
        elif kind == 'file.open': self.open_file(message)
        elif kind == 'file.data': self.write_file(message)
        elif kind == 'file.close': self.close_file(message)
        elif kind == 'file.abort': self.abort_file(message.get('transferId'))
        elif kind == 'agent.ping': self.emit({'type': 'agent.pong'})

    def close(self):
        for session_id in list(self.shells): self.close_shell(session_id, notify=False)
        for session_id in list(self.tunnels): self.close_tcp(session_id)
        for transfer_id in list(self.uploads): self.abort_file(transfer_id)


def main():
    config = read_config(); delay = 1
    # The legacy timer is disabled by the installer; this is the single metric heartbeat.
    def heartbeat_loop():
        while True:
            try: subprocess.run([INSTALL_DIR + '/agent.py'], check=False, timeout=45)
            except Exception as error: print('Agent heartbeat failed:', str(error), flush=True)
            time.sleep(30)
    threading.Thread(target=heartbeat_loop, daemon=True).start()
    while True:
        ws = None; runtime = None
        try:
            ws = WebSocket(config); runtime = AgentRuntime(ws); delay = 1
            while True:
                message = ws.receive()
                if message: runtime.handle(message)
        except Exception as error:
            print('Agent channel disconnected:', str(error), flush=True)
        finally:
            if runtime: runtime.close()
            if ws: ws.close()
        time.sleep(delay); delay = min(delay * 2, 30)


if __name__ == '__main__': main()
