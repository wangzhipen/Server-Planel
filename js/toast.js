/**
 * Toast 提示组件
 */
function showToast(msg, type = 'info') {
  const c = $('#toastContainer');
  const key = `${type}:${String(msg || '')}`;
  const now = Date.now();
  if (showToast._last?.key === key && now - showToast._last.time < 2000) return;
  showToast._last = { key, time: now };
  const el = document.createElement('div');
  el.className = `toast ${type}`;
  el.textContent = msg;
  c.appendChild(el);
  setTimeout(() => {
    el.style.opacity = '0';
    el.style.transform = 'translateX(30px)';
    setTimeout(() => el.remove(), 300);
  }, APP_CONFIG.ui.toastDuration);
}
