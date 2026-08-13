/**
 * Toast 提示组件
 */
function friendlyUiMessage(message, type = 'info') {
  const raw = String(message || '').trim();
  if (type !== 'error') return raw;
  const rules = [
    [/ECONNREFUSED|connect\s+EHOSTUNREACH|Host does not exist/i, '连接失败：无法连接目标主机，请检查网络、端口和主机配置。'],
    [/Invalid IP address|ENOTFOUND|getaddrinfo/i, '地址解析失败：请检查填写的域名或 IP 地址。'],
    [/undefined|null is not|is not defined/i, '页面处理失败：部分数据暂时不可用，请刷新后重试。'],
    [/Request failed|Failed to fetch|NetworkError/i, '请求失败：网络或服务暂时不可用，请稍后重试。'],
    [/timeout|ETIMEDOUT|timed out/i, '请求超时：目标服务响应较慢，请稍后重试。'],
  ];
  const matched = rules.find(([pattern]) => pattern.test(raw));
  return matched ? matched[1] : raw || '操作失败，请稍后重试。';
}

function showToast(msg, type = 'info') {
  const c = $('#toastContainer');
  const displayMessage = friendlyUiMessage(msg, type);
  const key = `${type}:${displayMessage}`;
  const now = Date.now();
  if (showToast._last?.key === key && now - showToast._last.time < 2000) return;
  showToast._last = { key, time: now };
  const el = document.createElement('div');
  el.className = `toast ${type}`;
  el.textContent = displayMessage;
  if (type === 'error' && String(msg || '').trim() !== displayMessage) el.title = `技术详情：${String(msg || '').trim()}`;
  c.appendChild(el);
  setTimeout(() => {
    el.style.opacity = '0';
    el.style.transform = 'translateX(30px)';
    setTimeout(() => el.remove(), 300);
  }, APP_CONFIG.ui.toastDuration);
}
