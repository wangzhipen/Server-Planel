import RFB from './vendor/novnc/core/rfb.js?v=phase3-final';

const query = new URLSearchParams(location.search);
const screen = document.querySelector('#screen');
const viewport = document.querySelector('#viewport');
const password = document.querySelector('#password');
const status = document.querySelector('#status');
const protocol = document.querySelector('#protocol');
let rfb = null;
let awaitingCredentials = false;
let sessionPassword = '';

protocol.textContent = (query.get('protocol') || 'vnc').toUpperCase();

function setStatus(value) { status.textContent = value; }
function disconnect(message = '远程桌面已断开') {
  if (rfb) { rfb.disconnect(); rfb = null; }
  if (message) setStatus(message);
}
function connect() {
  disconnect('正在连接远程桌面...');
  const path = query.get('ws');
  if (!path) return setStatus('远程桌面连接地址不可用');
  const socket = new URL(path, location.origin);
  socket.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
  if (password.value) sessionPassword = password.value;
  rfb = new RFB(screen, socket.toString(), { credentials: { password: sessionPassword } });
  password.value = '';
  rfb.scaleViewport = document.body.classList.contains('fit');
  rfb.resizeSession = false;
  rfb.showDotCursor = true;
  rfb.addEventListener('connect', () => setStatus(`已连接: ${rfb.desktopName || 'Windows 桌面'}`));
  rfb.addEventListener('credentialsrequired', () => {
    awaitingCredentials = true;
    setStatus('请输入 VNC 密码后连接');
    password.focus();
  });
  rfb.addEventListener('disconnect', event => setStatus(`连接已断开${event.detail?.clean ? '' : '，请重试'}`));
  rfb.addEventListener('clipboard', () => {});
}

document.querySelector('#connect').addEventListener('click', () => {
  if (password.value) sessionPassword = password.value;
  if (rfb && awaitingCredentials) { rfb.sendCredentials({ password: sessionPassword }); awaitingCredentials = false; }
  else connect();
  password.value = '';
});
document.querySelector('#reconnect').addEventListener('click', connect);
document.querySelector('#disconnect').addEventListener('click', () => disconnect());
document.querySelector('#fit').addEventListener('click', () => { document.body.classList.add('fit'); if (rfb) rfb.scaleViewport = true; });
document.querySelector('#actual').addEventListener('click', () => { document.body.classList.remove('fit'); if (rfb) rfb.scaleViewport = false; });
document.querySelector('#full').addEventListener('click', () => document.fullscreenElement ? document.exitFullscreen() : viewport.requestFullscreen());
password.addEventListener('keydown', event => { if (event.key === 'Enter') document.querySelector('#connect').click(); });
window.addEventListener('beforeunload', () => { sessionPassword = ''; disconnect(''); });
setStatus('请输入 VNC 密码后连接');
