(() => {
  const root = document.querySelector('[data-v4-settings]');
  if (!root) return;
  const form = root.querySelector('[data-settings-form]');
  const status = root.querySelector('[data-settings-status]');
  const message = root.querySelector('[data-settings-message]');
  const request = async (url, options) => { const response = await fetch(url, { credentials: 'same-origin', ...options }); const body = await response.json().catch(() => ({})); if (!response.ok) throw new Error(body.message || '请求失败'); return body; };
  const fill = (value) => { for (const [key, item] of Object.entries(value || {})) if (form.elements[key]) form.elements[key].value = item; };
  const load = async () => { const body = await request('/api/v4/settings/panel'); fill(body.settings); status.textContent = '已加载'; };
  form.addEventListener('submit', async (event) => { event.preventDefault(); const data = Object.fromEntries(new FormData(form)); for (const key of Object.keys(data)) if (key !== 'defaultDir') data[key] = Number(data[key]); try { await request('/api/v4/settings/panel', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) }); message.textContent = '设置已保存'; status.textContent = '已保存'; } catch (error) { message.textContent = error.message; } });
  load().catch((error) => { status.textContent = '不可用'; message.textContent = error.message; });
})();
