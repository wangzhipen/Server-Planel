(() => {
  const root = document.querySelector('[data-v4-audit]');
  if (!root) return;
  const form = root.querySelector('[data-audit-filter]');
  const list = root.querySelector('[data-audit-list]');
  const summary = root.querySelector('[data-audit-summary]');
  const pagination = root.querySelector('[data-audit-pagination]');
  const pageInfo = root.querySelector('[data-audit-page-info]');
  const previous = root.querySelector('[data-audit-previous]');
  const next = root.querySelector('[data-audit-next]');
  const limit = 50;
  let offset = 0;
  let hasMore = false;
  let events = [];
  const escape = value => String(value ?? '').replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const formatTime = value => {
    if (!value) return '--';
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? '--' : date.toLocaleString('zh-CN', { hour12: false });
  };
  const actionText = item => [item.Action, item.Username].map(part => String(part ?? '').trim()).filter(Boolean).join(' ');
  const targetText = item => [item.HostID, item.Target].map(part => String(part ?? '').trim()).filter(Boolean).join(' / ') || '--';
  const outcomeLabel = item => (item.Outcome === 'success' ? '成功' : item.Outcome === 'failed' ? '失败' : '--');
  const actionCell = item => `${item.Action ? `<span class="log-type">${escape(item.Action)}</span>` : '--'}${item.Username ? ` ${escape(item.Username)}` : ''}`;
  const outcomeCell = item => (item.Outcome === 'success' ? '<span class="log-result success">成功</span>' : item.Outcome === 'failed' ? '<span class="log-result failed">失败</span>' : '--');
  const query = () => { const values = new URLSearchParams(); const data = form ? new FormData(form) : new FormData(); for (const [key, value] of data) if (String(value).trim()) values.set(key, value); values.set('limit', String(limit)); values.set('offset', String(offset)); return values; };
  const renderSummary = () => {
    if (!summary) return;
    const successCount = events.filter(item => item.Outcome === 'success').length;
    const failedCount = events.filter(item => item.Outcome === 'failed').length;
    summary.textContent = hasMore
      ? `本页共 ${events.length} 条 · 成功 ${successCount} · 失败 ${failedCount} · 还有更多记录`
      : `共 ${offset + events.length} 条 · 成功 ${successCount} · 失败 ${failedCount}`;
  };
  const renderPagination = () => {
    if (!pagination || !previous || !next || !pageInfo) return;
    const page = Math.floor(offset / limit) + 1;
    const totalPages = hasMore ? page + 1 : page;
    pagination.hidden = page === 1 && !hasMore;
    previous.disabled = offset <= 0;
    next.disabled = !hasMore;
    pageInfo.textContent = `第 ${page} / ${totalPages} 页`;
  };
  const load = async () => {
    if (summary) summary.textContent = '读取中';
    const response = await serverPanelApi.fetch(`/api/v4/audit?${query()}`, { credentials: 'same-origin' });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '审计日志不可用');
    events = body.events || [];
    hasMore = Boolean(body.hasMore);
    if (list) list.innerHTML = events.map(item => {
      const time = formatTime(item.CreatedAt);
      const target = targetText(item);
      return `<tr><td title="${escape(time)}">${escape(time)}</td><td>--</td><td>${actionCell(item)}</td><td title="${escape(target)}">${escape(target)}</td><td>${outcomeCell(item)}</td></tr>`;
    }).join('') || '<tr><td colspan="5" class="empty-hint">暂无匹配的审计事件</td></tr>';
    renderSummary();
    renderPagination();
  };
  const reload = reset => { if (reset) offset = 0; load().catch(error => { if (summary) summary.textContent = error.message; }); };
  const csv = value => { const text = String(value ?? ''); const safe = /^[\t\r ]*[=+\-@]/.test(text) ? `'${text}` : text; return `"${safe.replaceAll('"', '""')}"`; };
  form?.addEventListener('submit', event => { event.preventDefault(); reload(true); });
  form?.addEventListener('change', event => { if (event.target && event.target.tagName === 'SELECT') reload(true); });
  root.querySelector('[data-audit-reset]')?.addEventListener('click', () => { form?.reset(); reload(true); });
  root.querySelector('[data-audit-refresh]')?.addEventListener('click', () => reload(false));
  previous?.addEventListener('click', () => { offset = Math.max(0, offset - limit); reload(false); });
  next?.addEventListener('click', () => { offset += limit; reload(false); });
  root.querySelector('[data-audit-export]')?.addEventListener('click', () => { const rows = [['时间', 'IP', '操作', '目标', '结果'], ...events.map(item => [formatTime(item.CreatedAt), '--', actionText(item), targetText(item), outcomeLabel(item)])]; const link = document.createElement('a'); link.href = URL.createObjectURL(new Blob([rows.map(row => row.map(csv).join(',')).join('\n')], { type: 'text/csv;charset=utf-8' })); link.download = 'audit-events.csv'; link.click(); window.setTimeout(() => URL.revokeObjectURL(link.href), 0); });
  load().catch(error => { if (summary) summary.textContent = error.message; });
})();
