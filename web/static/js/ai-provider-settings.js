// Provider management for the Settings AI pane. API keys are stored encrypted
// server-side; this page only ever sees redacted hints and never plaintext keys.
(() => {
  const list = document.querySelector('#aiProvList');
  const save = document.querySelector('#btnAiProvSave');
  const test = document.querySelector('#btnAiProvTest');
  if (!list && !save) return;

  const escapeHtml = (v) => String(v ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const request = async (url, options = {}) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '请求失败');
    return body;
  };
  let managed = [];
  let selectedId = '';
  const capabilityText = (capability) => capability ? `Chat: ${capability.chat ? 'YES' : 'NO'} · Stream: ${capability.stream ? 'YES' : 'NO'} · Tools: ${capability.tools ? 'YES' : 'NO'} · Fallback: ${capability.fallback ? 'YES' : 'NO'}` : '能力待测试';

  const render = () => {
    if (!list) return;
    if (!managed.length) { list.innerHTML = '<p class="panel-subtitle">尚未保存 Provider。</p>'; return; }
    list.innerHTML = managed.map((p) => `<div class="form-field"><label>${escapeHtml(p.name)} · ${escapeHtml(p.kind)} · ${escapeHtml(p.model)}${p.hasKey ? ` · ${escapeHtml(p.keyHint)}` : ''}</label><small class="form-hint ai-capability-report">${escapeHtml(capabilityText(p.capabilities))}</small><div class="settings-actions"><button class="btn btn-secondary btn-sm" type="button" data-prov-select="${escapeHtml(p.id)}">选用</button><button class="btn btn-danger btn-sm" type="button" data-prov-delete="${escapeHtml(p.id)}">删除</button></div></div>`).join('');
    list.querySelectorAll('[data-prov-select]').forEach((b) => b.addEventListener('click', () => { selectedId = b.dataset.provSelect; }));
    list.querySelectorAll('[data-prov-delete]').forEach((b) => b.addEventListener('click', async () => {
      if (!window.confirm('删除该 Provider？')) return;
      try { await request(`/api/v4/ai/providers/${encodeURIComponent(b.dataset.provDelete)}`, { method: 'DELETE' }); await load(); } catch (e) { window.alert(e.message); }
    }));
  };

  const load = async () => {
    try {
      const body = await request('/api/v4/ai/providers');
      managed = body.managed || [];
      render();
    } catch (_) { managed = []; render(); }
  };

  const collect = () => ({
    name: document.querySelector('#aiProvName')?.value.trim() || '',
    kind: document.querySelector('#aiProvKind')?.value || 'openai',
    baseUrl: document.querySelector('#aiProvBase')?.value.trim() || '',
    model: document.querySelector('#aiProvModel')?.value.trim() || '',
    apiKey: document.querySelector('#aiProvKey')?.value.trim() || '',
  });

  save?.addEventListener('click', async () => {
    const payload = collect();
    try {
      const body = await request(`/api/v4/ai/providers${selectedId ? '/' + encodeURIComponent(selectedId) : ''}`, { method: selectedId ? 'PATCH' : 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
      selectedId = body.provider?.id || '';
      const key = document.querySelector('#aiProvKey'); if (key) key.value = '';
      await load();
    } catch (e) { window.alert(e.message); }
  });

  test?.addEventListener('click', async () => {
    if (!selectedId) { window.alert('先在列表中选用一个已保存的 Provider。'); return; }
    try {
      const body = await request(`/api/v4/ai/providers/${encodeURIComponent(selectedId)}/test`, { method: 'POST' });
      const item = managed.find((provider) => provider.id === selectedId);
      if (item && body.capabilities) item.capabilities = body.capabilities;
      render();
      window.alert(`连接成功。${capabilityText(body.capabilities)}`);
    } catch (e) { window.alert('连接失败：' + e.message); }
  });

  load();
})();
