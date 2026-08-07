/**
 * 工具函数
 */

const $ = (s) => document.querySelector(s);
const $$ = (s) => document.querySelectorAll(s);

/** 格式化文件大小 */
function formatSize(b) {
  if (b === 0) return '0 B';
  if (b < 1024) return b + ' B';
  if (b < 1048576) return (b / 1024).toFixed(1) + ' KB';
  if (b < 1073741824) return (b / 1048576).toFixed(1) + ' MB';
  return (b / 1073741824).toFixed(2) + ' GB';
}

/** HTML 转义 */
function escapeHtml(s) {
  const d = document.createElement('div');
  d.textContent = s;
  return d.innerHTML;
}

/** 获取 API 完整 URL */
function getApiUrl(path) {
  return (CONFIG.apiBase || '') + path;
}

/** 获取 WebSocket URL */
function getWsUrl() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const host = CONFIG.apiBase ? new URL(CONFIG.apiBase).host : location.host;
  const token = AppState.token ? `?token=${encodeURIComponent(AppState.token)}` : '';
  return `${proto}//${host}${CONFIG.wsPath}${token}`;
}

/** 获取文件扩展名（小写） */
function getFileExt(filename) {
  if (!filename) return '';
  const idx = filename.lastIndexOf('.');
  return idx === -1 ? '' : filename.substring(idx + 1).toLowerCase();
}

/** 清理/规范化目录路径 */
function sanitizeDirPath(dir) {
  if (!dir) return '';
  return dir
    .replace(/\\/g, '/')                    // 反斜杠转正斜杠
    .replace(/\/{2,}/g, '/')                // 多个斜杠合并
    .replace(/\.\.\//g, '')                 // 移除 ../
    .replace(/^\//, '')                     // 移除开头斜杠
    .replace(/[^a-zA-Z0-9_\-./\u4e00-\u9fff]/g, '')  // 只允许安全字符
    .replace(/\.\./g, '');                  // 再次移除 ..
}

/** 格式化时间 */
function formatTime(isoStr) {
  if (!isoStr) return '-';
  const d = new Date(isoStr);
  const pad = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 生成唯一 ID */
function uid() {
  return Date.now().toString(36) + Math.random().toString(36).substr(2, 9);
}

/** 防抖 */
function debounce(fn, delay = 300) {
  let timer = null;
  return function (...args) {
    clearTimeout(timer);
    timer = setTimeout(() => fn.apply(this, args), delay);
  };
}
