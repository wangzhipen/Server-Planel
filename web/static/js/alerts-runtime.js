(() => {
  const root = document.querySelector('[data-v4-alerts]');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const status = $('[data-alert-status]');
  const message = $('[data-alert-message]');
  const form = $('[data-alert-rule-form]');
  let rules = [];
  const request = async (url, options) => { const response = await fetch(url, { credentials: 'same-origin', ...options }); const body = await response.json().catch(() => ({})); if (!response.ok) throw new Error(body.message || '请求失败'); return body; };
  const load = async () => {
    const hostID = form.elements.hostId.value;
    const [rulesBody, alertsBody] = await Promise.all([request(`/api/v4/alerts/rules?hostId=${encodeURIComponent(hostID)}`), request(`/api/v4/alerts?hostId=${encodeURIComponent(hostID)}`)]);
    rules = rulesBody.rules || [];
    const alerts = alertsBody.alerts || [];
    $('[data-alert-summary]').innerHTML = `<div class="stat-card"><small>活动告警</small><strong>${alerts.filter((item) => item.State !== 'resolved').length}</strong></div><div class="stat-card"><small>严重</small><strong>${alerts.filter((item) => item.Severity === 'critical' && item.State !== 'resolved').length}</strong></div><div class="stat-card"><small>启用规则</small><strong>${rules.filter((item) => item.Enabled).length}</strong></div>`;
    $('[data-alert-list]').innerHTML = alerts.map((item) => `<tr><td>${escape(item.RuleName)}</td><td>${escape(item.HostName)}</td><td>${escape(item.Metric)}</td><td>${escape(item.Severity)}</td><td>${escape(item.State)}</td><td>${escape(item.CurrentValue)}</td><td><button class="btn btn-secondary btn-sm" data-alert-detail="${escape(item.ID)}">详情</button></td></tr>`).join('') || '<tr><td colspan="7" class="empty-hint">暂无告警历史</td></tr>';
    $('[data-alert-rules]').innerHTML = rules.map((item) => `<tr><td>${escape(item.Name)}</td><td>${escape(item.HostID)}</td><td>${escape(item.Metric)}</td><td>${escape(item.Operator)} ${escape(item.Threshold)}</td><td>${escape(item.Severity)}</td><td>${item.Enabled ? '是' : '否'}</td><td><button class="btn btn-secondary btn-sm" data-alert-edit="${escape(item.ID)}">编辑</button> <button class="btn btn-secondary btn-sm" data-alert-delete="${escape(item.ID)}">删除</button></td></tr>`).join('') || '<tr><td colspan="7" class="empty-hint">暂无告警规则</td></tr>';
    status.textContent = '已更新';
  };
  const reset = () => { form.reset(); form.elements.id.value = ''; form.elements.enabled.checked = true; };
  form.addEventListener('submit', async (event) => { event.preventDefault(); const data = Object.fromEntries(new FormData(form)); const payload = { name: data.name, hostId: data.hostId, metric: data.metric, operator: data.operator, threshold: Number(data.threshold), severity: data.severity, durationSeconds: Number(data.durationSeconds), recoveryDurationSeconds: Number(data.recoveryDurationSeconds), cooldownSeconds: Number(data.cooldownSeconds), enabled: data.enabled === 'on' }; try { const id = data.id; await request(id ? `/api/v4/alerts/rules/${encodeURIComponent(id)}` : '/api/v4/alerts/rules', { method: id ? 'PATCH' : 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) }); message.textContent = '规则已保存'; reset(); await load(); } catch (error) { message.textContent = error.message; } });
  $('[data-alert-reset]').addEventListener('click', reset);
  root.addEventListener('click', async (event) => { const detail = event.target.closest('[data-alert-detail]'); const edit = event.target.closest('[data-alert-edit]'); const remove = event.target.closest('[data-alert-delete]'); try { if (detail) { const body = await request(`/api/v4/alerts/${encodeURIComponent(detail.dataset.alertDetail)}`); alert((body.events || []).map((item) => item.Message).join('\n') || '暂无事件'); } if (edit) { const rule = rules.find((item) => item.ID === edit.dataset.alertEdit); if (rule) { for (const [key, value] of Object.entries({ id: rule.ID, name: rule.Name, hostId: rule.HostID, metric: rule.Metric, operator: rule.Operator, threshold: rule.Threshold, severity: rule.Severity, durationSeconds: rule.DurationSeconds, recoveryDurationSeconds: rule.RecoveryDurationSeconds, cooldownSeconds: rule.CooldownSeconds })) form.elements[key].value = value; form.elements.enabled.checked = rule.Enabled; } } if (remove) { await request(`/api/v4/alerts/rules/${encodeURIComponent(remove.dataset.alertDelete)}`, { method: 'DELETE' }); await load(); } } catch (error) { message.textContent = error.message; } });
  form.elements.hostId.addEventListener('change', () => load().catch((error) => { message.textContent = error.message; }));
  load().catch((error) => { status.textContent = '不可用'; message.textContent = error.message; });
  window.setInterval(() => load().catch(() => {}), 15000);
})();
