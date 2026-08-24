(function (global) {
  'use strict';
  const api = global.serverPanelApi;
  if (!api) return;
  const esc = value => String(value == null ? '' : value).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const state = { current: sessionStorage.getItem('server-panel-current-host') || '', statuses: {} };
  const fetchJSON = (path, options) => api.fetch(path, Object.assign({ credentials: 'same-origin', headers: { Accept: 'application/json' } }, options || {})).then(async response => { const body = await response.json().catch(() => ({})); if (!response.ok || body.success === false) throw new Error(body.message || ('HTTP ' + response.status)); return body; });
  const remember = id => { if (!id) return; const recent = JSON.parse(sessionStorage.getItem('server-panel-recent-hosts') || '[]').filter(item => item !== id); recent.unshift(id); sessionStorage.setItem('server-panel-recent-hosts', JSON.stringify(recent.slice(0, 8))); };
  const notify = (title, message) => { const container = document.getElementById('toastContainer'); if (!container) return; const item = document.createElement('div'); item.className = 'toast'; item.textContent = title + (message ? ': ' + message : ''); container.appendChild(item); setTimeout(() => item.remove(), 4200); };
  function enhanceSelector() {
    const select = document.getElementById('globalHostSelector'); if (!select) return;
    select.dataset.v74HostSelector = 'true';
    select.addEventListener('change', () => { state.current = select.value; sessionStorage.setItem('server-panel-current-host', state.current); remember(state.current); global.dispatchEvent(new CustomEvent('server-panel-host-context-change', { detail: { hostId: state.current, source: 'selector' } })); });
    const parent = select.closest('.global-host-context'); if (!parent || parent.querySelector('[data-v74-host-search]')) return;
    const input = document.createElement('input'); input.type = 'search'; input.placeholder = '搜索主机'; input.setAttribute('aria-label', '搜索主机'); input.dataset.v74HostSearch = 'true'; input.style.maxWidth = '9rem';
    input.addEventListener('input', () => { const query = input.value.toLowerCase(); Array.from(select.options).forEach(option => { option.hidden = !!query && option.value && !option.textContent.toLowerCase().includes(query); }); });
    parent.appendChild(input);
  }
  function renderDashboard(body) {
    const rows = body.hosts || []; const main = document.querySelector('#panel-dashboard main') || (location.pathname === '/dashboard' ? document.querySelector('.panel.active') : null); if (!main || !rows.length) return;
    let section = main.querySelector('[data-v74-host-overview]'); if (!section) { section = document.createElement('section'); section.className = 'card'; section.dataset.v74HostOverview = 'true'; main.appendChild(section); }
    section.innerHTML = '<div class="panel-heading"><div><h2>多主机总览</h2><p class="panel-subtitle">只显示当前账号已授权主机；切换主机会刷新当前工作区。</p></div><span class="ui-status-badge">' + esc((body.counts || {}).total || 0) + ' 台</span></div><div class="software-grid" data-v74-host-cards>' + rows.map(host => '<article class="card" data-host-card="' + esc(host.id) + '"><strong>' + esc(host.name) + '</strong><small>' + esc(host.address) + ' · ' + esc(host.os || '-') + '</small><span class="ui-status-badge">' + esc(host.status) + '</span><button class="btn btn-secondary btn-sm" data-v74-switch-host="' + esc(host.id) + '" type="button">打开</button></article>').join('') + '</div>';
    section.addEventListener('click', event => { const button = event.target.closest('[data-v74-switch-host]'); if (!button) return; const select = document.getElementById('globalHostSelector'); if (select) { select.value = button.dataset.v74SwitchHost; select.dispatchEvent(new Event('change')); } });
  }
  async function loadOverview() { try { renderDashboard(await fetchJSON('/api/v7/hosts/overview')); } catch (error) { if (location.pathname === '/dashboard') notify('多主机总览加载失败', error.message); } }
  function installUtilityBar() {
    const topbar = document.querySelector('.topbar'); if (!topbar || topbar.querySelector('[data-v74-utility-bar]')) return;
    const bar = document.createElement('div'); bar.dataset.v74UtilityBar = 'true'; bar.className = 'topbar-right'; bar.innerHTML = '<button class="btn btn-secondary btn-sm" data-v74-notifications type="button">通知 <span data-v74-unread>0</span></button><input data-v74-global-search type="search" placeholder="搜索主机、应用、任务" aria-label="全局搜索"><button class="btn btn-secondary btn-sm" data-v74-quick-actions type="button">快捷操作</button>'; topbar.appendChild(bar);
    bar.querySelector('[data-v74-global-search]').addEventListener('keydown', async event => { if (event.key !== 'Enter') return; const query = event.target.value.trim(); if (query.length < 2) return; try { const body = await fetchJSON('/api/v7/search?q=' + encodeURIComponent(query)); notify('搜索结果', (body.results || []).slice(0, 5).map(item => item.name).join('、') || '无结果'); } catch (error) { notify('搜索失败', error.message); } });
    bar.querySelector('[data-v74-notifications]').addEventListener('click', async () => { try { const body = await fetchJSON('/api/v7/notifications'); bar.querySelector('[data-v74-unread]').textContent = body.unread || 0; notify('通知中心', (body.notifications || []).filter(item => !item.read).map(item => item.title).join('、') || '暂无未读通知'); } catch (error) { notify('通知加载失败', error.message); } });
    bar.querySelector('[data-v74-quick-actions]').addEventListener('click', async () => { try { const body = await fetchJSON('/api/v7/quick-actions'); notify('快捷操作', (body.actions || []).map(item => item.label).join('、')); } catch (error) { notify('快捷操作加载失败', error.message); } });
  }
  function subscribeHostEvents() {
    if (!global.EventSource || global.__v74HostEvents) return; global.__v74HostEvents = true; const source = new EventSource('/api/v7/runtime/events'); ['host.added','host.updated','host.removed','host.online','host.offline','host.metrics_changed','host.permission_changed'].forEach(type => source.addEventListener(type, event => { let body = {}; try { body = JSON.parse(event.data || '{}'); } catch (_) {} const hostId = body.hostId; if (hostId) { if (type === 'host.offline') state.statuses[hostId] = 'offline'; if (type === 'host.online') state.statuses[hostId] = 'online'; } if (hostId && hostId === state.current) { if (type === 'host.offline') notify('Host offline', '主机已离线，历史数据保留'); global.dispatchEvent(new CustomEvent('server-panel-host-context-change', { detail: { hostId, source: 'sse', event: type, status: state.statuses[hostId] || '' } })); } loadOverview(); }));
  }
  document.addEventListener('DOMContentLoaded', () => { enhanceSelector(); installUtilityBar(); loadOverview(); subscribeHostEvents(); });
})(globalThis);
