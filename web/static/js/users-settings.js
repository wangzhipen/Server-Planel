// User management runtime for the Settings → 用户管理 pane (admin only).
// All mutations go through the admin-only /api/v4/users API; the server enforces
// authorization and last-admin protection regardless of the UI.
(() => {
  const list = document.querySelector('#userList');
  const createBtn = document.querySelector('#btnUserCreate');
  if (!list) return;

  const escapeHtml = (v) => String(v ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const request = async (url, options = {}) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '请求失败');
    return body;
  };
  let users = [];
  let hosts = [];

  const hostName = (id) => (hosts.find((h) => (h.ID || h.id) === id) || {}).Name || id;

  const render = () => {
    list.innerHTML = users.map((u) => {
      const id = u.id || u.ID;
      return `<div class="form-field" data-user-row="${escapeHtml(id)}">
        <label>${escapeHtml(u.username)} · 角色 ${escapeHtml(u.role)} · 状态 ${escapeHtml(u.status)}${u.lastLoginAt ? ` · 最近登录 ${escapeHtml(u.lastLoginAt)}` : ''}</label>
        <div class="settings-actions">
          <button class="btn btn-secondary btn-sm" type="button" data-act="role" data-id="${escapeHtml(id)}" data-role="${escapeHtml(u.role)}">切换角色</button>
          <button class="btn btn-secondary btn-sm" type="button" data-act="status" data-id="${escapeHtml(id)}" data-status="${escapeHtml(u.status)}">${u.status === 'active' ? '禁用' : '启用'}</button>
          <button class="btn btn-secondary btn-sm" type="button" data-act="pass" data-id="${escapeHtml(id)}">重置密码</button>
          <button class="btn btn-secondary btn-sm" type="button" data-act="hosts" data-id="${escapeHtml(id)}">Host 权限</button>
          <button class="btn btn-danger btn-sm" type="button" data-act="del" data-id="${escapeHtml(id)}">删除</button>
        </div>
        <div class="form-grid" data-host-area="${escapeHtml(id)}" hidden></div>
      </div>`;
    }).join('') || '<p class="panel-subtitle">暂无用户。</p>';
    bind();
  };

  const bind = () => {
    list.querySelectorAll('[data-act]').forEach((b) => b.addEventListener('click', async () => {
      const id = b.dataset.id;
      const act = b.dataset.act;
      try {
        if (act === 'role') {
          const next = b.dataset.role === 'admin' ? 'member' : 'admin';
          if (!window.confirm(`将 ${next === 'admin' ? '提升为 admin' : '降为 member'}？`)) return;
          await request(`/api/v4/users/${encodeURIComponent(id)}`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ role: next }) });
        } else if (act === 'status') {
          const next = b.dataset.status === 'active' ? 'disabled' : 'active';
          await request(`/api/v4/users/${encodeURIComponent(id)}`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ status: next }) });
        } else if (act === 'pass') {
          const pw = window.prompt('新密码');
          if (!pw) return;
          await request(`/api/v4/users/${encodeURIComponent(id)}/password`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: pw }) });
        } else if (act === 'del') {
          if (!window.confirm('删除该用户（软删除，保留审计）？')) return;
          await request(`/api/v4/users/${encodeURIComponent(id)}`, { method: 'DELETE' });
        } else if (act === 'hosts') {
          await toggleHostArea(id);
          return;
        }
        await load();
      } catch (e) { window.alert(e.message); }
    }));
  };

  const toggleHostArea = async (id) => {
    const area = list.querySelector(`[data-host-area="${id}"]`);
    if (!area) return;
    if (!area.hidden) { area.hidden = true; return; }
    area.hidden = false;
    try {
      const [granted, all] = await Promise.all([request(`/api/v4/users/${encodeURIComponent(id)}/hosts`), request('/api/v4/hosts')]);
      const grantedIds = new Set(granted.hostIds || []);
      const items = all.hosts || [];
      area.innerHTML = items.map((h) => {
        const hid = h.ID || h.id;
        const has = grantedIds.has(hid);
        return `<div class="form-field"><label>${escapeHtml(h.Name || hid)} · ${escapeHtml(h.Address || '')}</label><div class="settings-actions"><button class="btn ${has ? 'btn-danger' : 'btn-primary'} btn-sm" type="button" data-host-id="${escapeHtml(hid)}" data-user="${escapeHtml(id)}" data-grant="${has ? '1' : ''}">${has ? '取消授权' : '授权'}</button></div></div>`;
      }).join('') || '<p class="panel-subtitle">无可用 Host。</p>';
      area.querySelectorAll('[data-host-id]').forEach((b) => b.addEventListener('click', async () => {
        const uid = b.dataset.user; const hid = b.dataset.hostId;
        try {
          if (b.dataset.grant) await request(`/api/v4/users/${encodeURIComponent(uid)}/hosts/${encodeURIComponent(hid)}`, { method: 'DELETE' });
          else await request(`/api/v4/users/${encodeURIComponent(uid)}/hosts`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hostId: hid }) });
          await toggleHostAreaOpen(uid, area);
        } catch (e) { window.alert(e.message); }
      }));
    } catch (e) { area.innerHTML = `<p class="panel-subtitle">${escapeHtml(e.message)}</p>`; }
  };
  const toggleHostAreaOpen = async (id, area) => { area.hidden = false; await refreshHostArea(id, area); };
  const refreshHostArea = async (id, area) => {
    try {
      const [granted, all] = await Promise.all([request(`/api/v4/users/${encodeURIComponent(id)}/hosts`), request('/api/v4/hosts')]);
      const grantedIds = new Set(granted.hostIds || []);
      area.innerHTML = (all.hosts || []).map((h) => {
        const hid = h.ID || h.id; const has = grantedIds.has(hid);
        return `<div class="form-field"><label>${escapeHtml(h.Name || hid)}</label><div class="settings-actions"><button class="btn ${has ? 'btn-danger' : 'btn-primary'} btn-sm" type="button" data-host-id="${escapeHtml(hid)}" data-user="${escapeHtml(id)}" data-grant="${has ? '1' : ''}">${has ? '取消授权' : '授权'}</button></div></div>`;
      }).join('');
      area.querySelectorAll('[data-host-id]').forEach((b) => b.addEventListener('click', async () => {
        try {
          if (b.dataset.grant) await request(`/api/v4/users/${encodeURIComponent(b.dataset.user)}/hosts/${encodeURIComponent(b.dataset.hostId)}`, { method: 'DELETE' });
          else await request(`/api/v4/users/${encodeURIComponent(b.dataset.user)}/hosts`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hostId: b.dataset.hostId }) });
          await refreshHostArea(b.dataset.user, area);
        } catch (e) { window.alert(e.message); }
      }));
    } catch (e) { /* keep area */ }
  };

  const load = async () => {
    try {
      const body = await request('/api/v4/users');
      users = body.users || [];
      const hb = await request('/api/v4/hosts').catch(() => ({ hosts: [] }));
      hosts = hb.hosts || [];
      render();
    } catch (e) {
      list.innerHTML = `<p class="panel-subtitle">${escapeHtml(e.message)}</p>`;
    }
  };

  createBtn?.addEventListener('click', async () => {
    const username = document.querySelector('#newUserName')?.value.trim() || '';
    const password = document.querySelector('#newUserPass')?.value || '';
    const role = document.querySelector('#newUserRole')?.value || 'member';
    try {
      await request('/api/v4/users', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username, password, role }) });
      await load();
    } catch (e) { window.alert(e.message); }
  });

  load();
})();
