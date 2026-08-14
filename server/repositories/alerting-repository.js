'use strict';

/** SQLite persistence boundary for alert rules, lifecycle history, and webhook deliveries. */
const crypto = require('crypto');

const METRICS = new Set(['cpu_percent', 'memory_percent', 'disk_percent', 'load_1', 'collection_failed']);
const OPERATORS = new Set(['>', '>=', '<', '<=', '==']);
const SEVERITIES = new Set(['warning', 'critical']);
const ACTIVE_STATES = new Set(['pending', 'firing']);
const DELIVERY_STATES = new Set(['pending', 'sending', 'success', 'failed', 'dead']);

function timestamp(value = new Date().toISOString()) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) throw new Error('Alert timestamp is invalid');
  return date.toISOString();
}
function boundedInteger(value, fallback, minimum, maximum) {
  const number = Number(value === undefined ? fallback : value);
  if (!Number.isInteger(number) || number < minimum || number > maximum) throw new Error('Alert value is invalid');
  return number;
}
function finite(value, minimum, maximum) {
  const number = Number(value);
  if (!Number.isFinite(number) || number < minimum || number > maximum) throw new Error('Alert threshold is invalid');
  return number;
}
function normalizeRule(input = {}, existing = {}) {
  const metric = String(input.metric ?? existing.metric ?? '').trim();
  const operator = String(input.operator ?? existing.operator ?? '').trim();
  const severity = String(input.severity ?? existing.severity ?? '').trim();
  const name = String(input.name ?? existing.name ?? '').trim();
  const hostId = String(input.hostId ?? existing.hostId ?? '').trim();
  if (!name || name.length > 120 || !hostId || !METRICS.has(metric) || !OPERATORS.has(operator) || !SEVERITIES.has(severity)) throw new Error('Alert rule is invalid');
  const threshold = metric === 'collection_failed' ? 1 : finite(input.threshold ?? existing.threshold, metric === 'load_1' ? 0 : 0, metric === 'load_1' ? 1000000 : 100);
  return {
    id: existing.id || String(input.id || crypto.randomUUID()), name, hostId, metric, operator, threshold, severity,
    durationSeconds: boundedInteger(input.durationSeconds, existing.durationSeconds ?? 0, 0, 86400),
    recoveryDurationSeconds: boundedInteger(input.recoveryDurationSeconds, existing.recoveryDurationSeconds ?? 0, 0, 86400),
    cooldownSeconds: boundedInteger(input.cooldownSeconds, existing.cooldownSeconds ?? 0, 0, 86400),
    channelId: input.channelId === undefined ? (existing.channelId || null) : (String(input.channelId || '').trim() || null),
    enabled: input.enabled === undefined ? existing.enabled !== false : Boolean(input.enabled),
  };
}
function ruleFromRow(row) { return row ? { id: row.id, name: row.name, hostId: row.host_id, metric: row.metric, operator: row.operator, threshold: row.threshold, severity: row.severity, durationSeconds: row.duration_seconds, recoveryDurationSeconds: row.recovery_duration_seconds, cooldownSeconds: row.cooldown_seconds, channelId: row.channel_id || null, enabled: Boolean(row.enabled), createdAt: row.created_at, updatedAt: row.updated_at } : null; }
function channelFromRow(row) { return row ? { id: row.id, name: row.name, type: row.type, url: row.url, enabled: Boolean(row.enabled), hasSecret: Boolean(row.encrypted_secret), createdAt: row.created_at, updatedAt: row.updated_at } : null; }
function instanceFromRow(row) {
  return row ? { id: row.id, ruleId: row.rule_id, hostId: row.host_id, mountPoint: row.mount_point || '', state: row.state, hostName: row.host_name_snapshot, hostAddress: row.host_address_snapshot, ruleName: row.rule_name_snapshot, metric: row.metric, operator: row.operator, threshold: row.threshold, severity: row.severity, firstObservedAt: row.first_observed_at, firedAt: row.fired_at, lastObservedAt: row.last_observed_at, normalObservedAt: row.normal_observed_at, resolvedAt: row.resolved_at, resolvedReason: row.resolved_reason, currentValue: row.current_value, peakValue: row.peak_value, createdAt: row.created_at, updatedAt: row.updated_at } : null;
}
function deliveryFromRow(row) { return row ? { id: row.id, channelId: row.channel_id || null, channelName: row.channel_name_snapshot, alertInstanceId: row.alert_instance_id || null, eventType: row.event_type, status: row.status, attemptCount: row.attempt_count, nextAttemptAt: row.next_attempt_at, lastAttemptAt: row.last_attempt_at, responseStatus: row.response_status, errorCode: row.error_code, createdAt: row.created_at, updatedAt: row.updated_at } : null; }

function createAlertingRepository(database) {
  const ruleSelect = 'SELECT id, name, host_id, metric, operator, threshold, severity, duration_seconds, recovery_duration_seconds, cooldown_seconds, channel_id, enabled, created_at, updated_at FROM alert_rules';
  const channelSelect = 'SELECT id, name, type, url, encrypted_secret, enabled, created_at, updated_at FROM notification_channels';
  const instanceSelect = 'SELECT * FROM alert_instances';
  async function channelExists(channelId, source = database) { if (!channelId) return; if (!await source.get('SELECT id FROM notification_channels WHERE id = ?', [channelId])) throw new Error('Notification channel does not exist'); }
  async function createRule(input) {
    return database.transaction(async tx => {
      const rule = normalizeRule(input); if (!await tx.get('SELECT id FROM hosts WHERE id = ?', [rule.hostId])) throw new Error('Host does not exist'); await channelExists(rule.channelId, tx);
      const now = timestamp(); await tx.run(`INSERT INTO alert_rules (id, name, host_id, metric, operator, threshold, severity, duration_seconds, recovery_duration_seconds, cooldown_seconds, channel_id, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, [rule.id, rule.name, rule.hostId, rule.metric, rule.operator, rule.threshold, rule.severity, rule.durationSeconds, rule.recoveryDurationSeconds, rule.cooldownSeconds, rule.channelId, rule.enabled ? 1 : 0, now, now]);
      return { ...rule, createdAt: now, updatedAt: now };
    });
  }
  const listRules = async (hostId = '', hostIds = null) => {
    if (hostId) return (await database.all(`${ruleSelect} WHERE host_id = ? ORDER BY created_at DESC`, [String(hostId)])).map(ruleFromRow);
    if (Array.isArray(hostIds)) {
      const allowed = [...new Set(hostIds.map(String).filter(Boolean))];
      if (!allowed.length) return [];
      return (await database.all(`${ruleSelect} WHERE host_id IN (${allowed.map(() => '?').join(', ')}) ORDER BY created_at DESC`, allowed)).map(ruleFromRow);
    }
    return (await database.all(`${ruleSelect} ORDER BY created_at DESC`)).map(ruleFromRow);
  };
  const getRule = async id => ruleFromRow(await database.get(`${ruleSelect} WHERE id = ?`, [String(id)]));
  async function resolveActiveForRule(ruleId, reason) {
    const rows = await database.all(`${instanceSelect} WHERE rule_id = ? AND state IN ('pending', 'firing')`, [String(ruleId)]);
    for (const row of rows) await resolveInstance(row.id, reason, false);
  }
  async function updateRule(id, input) {
    return database.transaction(async tx => {
      const existing = ruleFromRow(await tx.get(`${ruleSelect} WHERE id = ?`, [String(id)])); if (!existing) throw new Error('Alert rule does not exist');
      const next = normalizeRule(input, existing); if (!await tx.get('SELECT id FROM hosts WHERE id = ?', [next.hostId])) throw new Error('Host does not exist'); await channelExists(next.channelId, tx);
      const structural = ['hostId', 'metric', 'operator', 'threshold'].some(key => next[key] !== existing[key]); const disabled = existing.enabled && !next.enabled; const now = timestamp();
      await tx.run('UPDATE alert_rules SET name = ?, host_id = ?, metric = ?, operator = ?, threshold = ?, severity = ?, duration_seconds = ?, recovery_duration_seconds = ?, cooldown_seconds = ?, channel_id = ?, enabled = ?, updated_at = ? WHERE id = ?', [next.name, next.hostId, next.metric, next.operator, next.threshold, next.severity, next.durationSeconds, next.recoveryDurationSeconds, next.cooldownSeconds, next.channelId, next.enabled ? 1 : 0, now, existing.id]);
      if (structural || disabled) {
        const active = await tx.all(`${instanceSelect} WHERE rule_id = ? AND state IN ('pending', 'firing')`, [existing.id]);
        for (const item of active) await resolveInstance(item.id, structural ? 'rule_changed' : 'rule_disabled', false, tx);
      }
      return { ...next, id: existing.id, createdAt: existing.createdAt, updatedAt: now };
    });
  }
  async function removeRule(id) { return database.transaction(async tx => { const rule = ruleFromRow(await tx.get(`${ruleSelect} WHERE id = ?`, [String(id)])); if (!rule) throw new Error('Alert rule does not exist'); const active = await tx.all(`${instanceSelect} WHERE rule_id = ? AND state IN ('pending', 'firing')`, [rule.id]); for (const item of active) await resolveInstance(item.id, 'rule_deleted', false, tx); await tx.run('DELETE FROM alert_rules WHERE id = ?', [rule.id]); return rule; }); }
  const listEnabledRules = async hostId => (await database.all(`${ruleSelect} WHERE host_id = ? AND enabled = 1 ORDER BY created_at ASC`, [String(hostId)])).map(ruleFromRow);
  async function createChannel(input) {
    const name = String(input.name || '').trim(); const url = String(input.url || '').trim(); const encryptedSecret = input.encryptedSecret || null;
    if (!name || name.length > 120 || !url || url.length > 2048) throw new Error('Notification channel is invalid');
    const now = timestamp(); const item = { id: crypto.randomUUID(), name, type: 'webhook', url, enabled: input.enabled !== false, encryptedSecret };
    await database.run('INSERT INTO notification_channels (id, name, type, url, encrypted_secret, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)', [item.id, item.name, item.type, item.url, item.encryptedSecret ? JSON.stringify(item.encryptedSecret) : null, item.enabled ? 1 : 0, now, now]); return { ...channelFromRow({ ...item, encrypted_secret: item.encryptedSecret, created_at: now, updated_at: now }) };
  }
  const listChannels = async () => (await database.all(`${channelSelect} ORDER BY created_at DESC`)).map(channelFromRow);
  const getChannel = async id => channelFromRow(await database.get(`${channelSelect} WHERE id = ?`, [String(id)]));
  async function getChannelSecret(id) { const row = await database.get(`${channelSelect} WHERE id = ?`, [String(id)]); if (!row) return null; return { ...channelFromRow(row), encryptedSecret: row.encrypted_secret ? JSON.parse(row.encrypted_secret) : null }; }
  async function updateChannel(id, input) {
    return database.transaction(async tx => {
      const row = await tx.get(`${channelSelect} WHERE id = ?`, [String(id)]); if (!row) throw new Error('Notification channel does not exist'); const current = channelFromRow(row); const name = input.name === undefined ? current.name : String(input.name || '').trim(); const url = input.url === undefined ? current.url : String(input.url || '').trim(); if (!name || name.length > 120 || !url || url.length > 2048) throw new Error('Notification channel is invalid');
      let encrypted = row.encrypted_secret; if (input.clearSecret === true) encrypted = null; else if (input.encryptedSecret) encrypted = JSON.stringify(input.encryptedSecret); const enabled = input.enabled === undefined ? current.enabled : Boolean(input.enabled); const now = timestamp();
      await tx.run('UPDATE notification_channels SET name = ?, url = ?, encrypted_secret = ?, enabled = ?, updated_at = ? WHERE id = ?', [name, url, encrypted, enabled ? 1 : 0, now, current.id]); return { ...current, name, url, enabled, hasSecret: Boolean(encrypted), updatedAt: now };
    });
  }
  async function removeChannel(id) { const channel = await getChannel(id); if (!channel) throw new Error('Notification channel does not exist'); await database.run('DELETE FROM notification_channels WHERE id = ?', [channel.id]); return channel; }
  async function findActive(ruleId, hostId, mountPoint = '') { return instanceFromRow(await database.get(`${instanceSelect} WHERE rule_id = ? AND host_id = ? AND mount_point = ? AND state IN ('pending', 'firing') ORDER BY created_at DESC LIMIT 1`, [String(ruleId), String(hostId), String(mountPoint || '')])); }
  async function lastResolved(ruleId, hostId, mountPoint = '') { return instanceFromRow(await database.get(`${instanceSelect} WHERE rule_id = ? AND host_id = ? AND mount_point = ? AND state = 'resolved' ORDER BY resolved_at DESC LIMIT 1`, [String(ruleId), String(hostId), String(mountPoint || '')])); }
  async function createInstance({ rule, host, mountPoint = '', value, at }) {
    const now = timestamp(at); const id = crypto.randomUUID(); await database.transaction(async tx => { await tx.run(`INSERT INTO alert_instances (id, rule_id, host_id, mount_point, state, host_name_snapshot, host_address_snapshot, rule_name_snapshot, metric, operator, threshold, severity, first_observed_at, last_observed_at, current_value, peak_value, created_at, updated_at) VALUES (?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, [id, rule.id, host.id, String(mountPoint || ''), host.name, host.address, rule.name, rule.metric, rule.operator, rule.threshold, rule.severity, now, now, value, value, now, now]); await appendEvent(id, 'pending', 'Alert condition is pending', now, tx); }); return findInstance(id);
  }
  const findInstance = async id => instanceFromRow(await database.get(`${instanceSelect} WHERE id = ?`, [String(id)]));
  async function updateObserved(id, { value, at, normalObservedAt = undefined }) { const now = timestamp(at); const item = await findInstance(id); if (!item) throw new Error('Alert instance does not exist'); const peak = item.peakValue === null || item.peakValue === undefined ? value : Math.max(item.peakValue, value); await database.run('UPDATE alert_instances SET last_observed_at = ?, current_value = ?, peak_value = ?, normal_observed_at = ?, updated_at = ? WHERE id = ?', [now, value, peak, normalObservedAt === undefined ? item.normalObservedAt : normalObservedAt, now, item.id]); return findInstance(item.id); }
  async function fireInstance(id, at) { const now = timestamp(at); await database.transaction(async tx => { await tx.run("UPDATE alert_instances SET state = 'firing', fired_at = COALESCE(fired_at, ?), normal_observed_at = NULL, updated_at = ? WHERE id = ?", [now, now, String(id)]); await appendEvent(id, 'firing', 'Alert is firing', now, tx); }); return findInstance(id); }
  async function resolveInstance(id, reason, notify = true, source = database) { const item = instanceFromRow(await source.get(`${instanceSelect} WHERE id = ?`, [String(id)])); if (!item || item.state === 'resolved') return null; const now = timestamp(); await source.run("UPDATE alert_instances SET state = 'resolved', resolved_at = ?, resolved_reason = ?, updated_at = ? WHERE id = ?", [now, String(reason || 'condition_cleared').slice(0, 80), now, item.id]); await appendEvent(item.id, 'resolved', `Alert resolved: ${String(reason || 'condition_cleared').slice(0, 80)}`, now, source); return { ...(await (source === database ? findInstance(item.id) : Promise.resolve({ ...item, state: 'resolved', resolvedAt: now, resolvedReason: reason, updatedAt: now }))), notify };
  }
  async function appendEvent(instanceId, eventType, message, occurredAt = timestamp(), source = database) { await source.run('INSERT INTO alert_events (alert_instance_id, event_type, message, occurred_at, created_at) VALUES (?, ?, ?, ?, ?)', [String(instanceId), eventType, String(message).slice(0, 512), timestamp(occurredAt), timestamp()]); }
  async function listInstances(filters = {}) {
    const where = []; const values = []; for (const [column, value] of [['state', filters.state], ['severity', filters.severity], ['host_id', filters.hostId], ['rule_id', filters.ruleId]]) if (value) { where.push(`${column} = ?`); values.push(String(value)); }
    if (!filters.hostId && Array.isArray(filters.hostIds)) { const allowed = [...new Set(filters.hostIds.map(String).filter(Boolean))]; where.push(allowed.length ? `host_id IN (${allowed.map(() => '?').join(', ')})` : '1 = 0'); values.push(...allowed); }
    if (filters.from) { where.push('created_at >= ?'); values.push(timestamp(filters.from)); } if (filters.to) { where.push('created_at <= ?'); values.push(timestamp(filters.to)); }
    const pageSize = boundedInteger(filters.pageSize, 30, 1, 100); const page = boundedInteger(filters.page, 1, 1, 100000); const count = await database.get(`SELECT COUNT(*) AS count FROM alert_instances${where.length ? ` WHERE ${where.join(' AND ')}` : ''}`, values); const rows = await database.all(`${instanceSelect}${where.length ? ` WHERE ${where.join(' AND ')}` : ''} ORDER BY CASE severity WHEN 'critical' THEN 0 ELSE 1 END, COALESCE(fired_at, first_observed_at) DESC LIMIT ? OFFSET ?`, [...values, pageSize, (page - 1) * pageSize]); return { alerts: rows.map(instanceFromRow), page, pageSize, total: count.count, totalPages: Math.ceil(count.count / pageSize) };
  }
  const getInstance = async id => findInstance(id);
  const listEvents = async (id, limit = 100) => (await database.all('SELECT event_type, message, occurred_at FROM alert_events WHERE alert_instance_id = ? ORDER BY occurred_at DESC, id DESC LIMIT ?', [String(id), boundedInteger(limit, 50, 1, 100)])).map(row => ({ eventType: row.event_type, message: row.message, occurredAt: row.occurred_at }));
  async function enqueueDelivery({ channel, instance, eventType, payload }) { const now = timestamp(); const id = crypto.randomUUID(); await database.run('INSERT INTO notification_deliveries (id, channel_id, channel_name_snapshot, alert_instance_id, event_type, payload_json, status, next_attempt_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)', [id, channel.id, channel.name, instance?.id || null, String(eventType), JSON.stringify(payload), 'pending', now, now, now]); return deliveryFromRow(await database.get('SELECT * FROM notification_deliveries WHERE id = ?', [id])); }
  async function recoverStaleDeliveries(cutoff) { const now = timestamp(); return database.run("UPDATE notification_deliveries SET status = 'pending', next_attempt_at = ?, updated_at = ?, error_code = 'DELIVERY_RECOVERED_AFTER_RESTART' WHERE status = 'sending' AND last_attempt_at < ?", [now, now, timestamp(cutoff)]); }
  async function claimDelivery(at = timestamp()) { return database.transaction(async tx => { const row = await tx.get("SELECT * FROM notification_deliveries WHERE status = 'pending' AND (next_attempt_at IS NULL OR next_attempt_at <= ?) ORDER BY created_at ASC LIMIT 1", [timestamp(at)]); if (!row) return null; const now = timestamp(at); await tx.run("UPDATE notification_deliveries SET status = 'sending', attempt_count = attempt_count + 1, last_attempt_at = ?, updated_at = ? WHERE id = ? AND status = 'pending'", [now, now, row.id]); return deliveryFromRow(await tx.get('SELECT * FROM notification_deliveries WHERE id = ?', [row.id])); }); }
  async function deliveryPayload(id) { const row = await database.get('SELECT payload_json FROM notification_deliveries WHERE id = ?', [String(id)]); return row ? JSON.parse(row.payload_json) : null; }
  async function finishDelivery(id, result = {}) { const now = timestamp(); const status = DELIVERY_STATES.has(result.status) ? result.status : 'failed'; await database.run('UPDATE notification_deliveries SET status = ?, next_attempt_at = ?, response_status = ?, error_code = ?, updated_at = ? WHERE id = ?', [status, result.nextAttemptAt ? timestamp(result.nextAttemptAt) : null, Number.isInteger(result.responseStatus) ? result.responseStatus : null, result.errorCode ? String(result.errorCode).slice(0, 120) : null, now, String(id)]); }
  const listDeliveries = async (alertId, limit = 20) => (await database.all('SELECT * FROM notification_deliveries WHERE alert_instance_id = ? ORDER BY created_at DESC LIMIT ?', [String(alertId), boundedInteger(limit, 20, 1, 100)])).map(deliveryFromRow);
  async function removeOlderThan({ alertsBefore, deliveriesBefore }) {
    const alertCutoff = timestamp(alertsBefore); const deliveryCutoff = timestamp(deliveriesBefore);
    return database.transaction(async tx => {
      const deliveries = await tx.run("DELETE FROM notification_deliveries WHERE status IN ('success', 'failed', 'dead') AND created_at < ?", [deliveryCutoff]);
      const alerts = await tx.run("DELETE FROM alert_instances WHERE state = 'resolved' AND resolved_at < ?", [alertCutoff]);
      return { alerts: alerts.changes, deliveries: deliveries.changes };
    });
  }
  return { METRICS, OPERATORS, createRule, listRules, getRule, updateRule, removeRule, listEnabledRules, createChannel, listChannels, getChannel, getChannelSecret, updateChannel, removeChannel, findActive, lastResolved, createInstance, updateObserved, fireInstance, resolveInstance, listInstances, getInstance, listEvents, enqueueDelivery, recoverStaleDeliveries, claimDelivery, deliveryPayload, finishDelivery, listDeliveries, removeOlderThan, normalizeRule };
}

module.exports = { createAlertingRepository, normalizeRule, METRICS, OPERATORS };
