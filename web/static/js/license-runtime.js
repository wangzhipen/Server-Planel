(function () {
  'use strict';
  const ready = (fn) => document.readyState === 'loading' ? document.addEventListener('DOMContentLoaded', fn) : fn();
  ready(function () {
    const root = document.querySelector('[data-v4-license]'); if (!root) return;
    const form = root.querySelector('[data-license-form]'), summary = root.querySelector('[data-license-summary]'), message = root.querySelector('[data-license-message]');
    const fields = ['version', 'edition', 'expiresAt', 'maxUsers', 'maxAgents'];
    async function request(url, options) { const response = await serverPanelApi.fetch(url, Object.assign({ credentials: 'same-origin', headers: { Accept: 'application/json' } }, options || {})); const data = await response.json().catch(() => ({})); if (!response.ok) throw new Error(data.message || ('HTTP ' + response.status)); return data; }
    function setMessage(text, hidden) { message.hidden = hidden; message.textContent = text || ''; }
    async function load() { try { const data = await request('/api/v4/license'); const item = data.license || {}; fields.forEach((key) => { const input = form.elements[key]; if (!input) return; let value = item[key] ?? item[key.charAt(0).toUpperCase() + key.slice(1)] ?? ''; if (key === 'expiresAt' && value) value = new Date(value).toISOString().slice(0, 16); input.value = value; }); summary.textContent = 'License ' + (item.version || '未配置'); setMessage('', true); } catch (error) { summary.textContent = '未配置有效 License'; setMessage(error.message, false); } }
    root.querySelector('[data-license-save]').addEventListener('click', async function () { if (!form.checkValidity()) { form.reportValidity(); return; } const data = Object.fromEntries(new FormData(form).entries()); data.maxUsers = Number(data.maxUsers); data.maxAgents = Number(data.maxAgents); const expires = new Date(data.expiresAt); if (Number.isNaN(expires.getTime())) { setMessage('有效期格式无效', false); return; } data.expiresAt = expires.toISOString(); try { await request('/api/v4/license', { method: 'PUT', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify(data) }); await load(); setMessage('License 已保存', false); } catch (error) { setMessage(error.message, false); } });
    load();
  });
}());
