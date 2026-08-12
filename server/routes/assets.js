'use strict';

/** Authenticated Host, Credential, and legacy browser migration API over repositories. */
const express = require('express');

function createAssetRouter({ hosts, credentials, store, mappings, settings, writeAuditEntry, testConnection, issueConnectionTicket, resolveHostConnection, isHostActive = () => false, onDatabaseUnavailable = () => {}, onMonitoringSettingsChanged = async () => {} }) {
  const router = express.Router();
  const publicError = (res, error) => {
    if (error.code === 'CREDENTIAL_IN_USE') return res.status(409).json({ success: false, message: error.message, code: error.code, usageCount: error.usageCount });
    const unavailable = error.code === 'DATABASE_UNAVAILABLE';
    if (unavailable) onDatabaseUnavailable(error);
    const code = unavailable ? 'PERSISTENCE_FAILED' : error.code || 'ASSET_ERROR';
    const message = unavailable ? '配置数据暂不可用，请稍后重试' : error.message;
    if (unavailable) return res.status(503).json({ success: false, message, code });
    return res.status(/does not exist|invalid|required|unavailable|sensitive/i.test(error.message) ? 400 : 500).json({ success: false, message, code });
  };
  const audit = (req, action, result, details = {}) => { req.auditRecorded = true; writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, details.hostId || details.credentialId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'assets', action, hostId: details.hostId, details: { credentialId: details.credentialId } }); };
  const settingKeys = ['ui.defaultDir', 'ui.terminalFontSize', 'ui.toastDuration', 'monitor.refreshInterval', 'monitor.sampleIntervalSeconds', 'monitor.retentionDays', 'monitor.maxConcurrency'];
  function normalizePanelSettings(input = {}) {
    if (/password|private.?key|secret|token|api.?key|jwt/i.test(JSON.stringify(input))) throw new Error('Sensitive values are not valid panel settings');
    return { 'ui.defaultDir': String(input.defaultDir || '').slice(0, 1024), 'ui.terminalFontSize': String(Math.max(12, Math.min(20, Number(input.terminalFontSize) || 14))), 'ui.toastDuration': String(Math.max(1000, Math.min(60000, Number(input.toastDuration) || 3500))), 'monitor.refreshInterval': String(Math.max(5000, Math.min(300000, Number(input.monitorInterval) || 10000))), 'monitor.sampleIntervalSeconds': String(Math.max(30, Math.min(3600, Number(input.monitorSampleIntervalSeconds) || 60))), 'monitor.retentionDays': String(Math.max(1, Math.min(90, Number(input.monitorRetentionDays) || 7))), 'monitor.maxConcurrency': String(Math.max(1, Math.min(20, Number(input.monitorMaxConcurrency) || 5))) };
  }
  async function publicHost(host) {
    const credential = await credentials.getPublic(host.credentialId);
    return { ...host, credential: credential ? { id: credential.id, name: credential.name, type: credential.type, username: credential.username, hasPassword: credential.hasPassword, hasPrivateKey: credential.hasPrivateKey } : null };
  }
  router.get('/hosts', async (req, res) => { try { const rows = await hosts.list(); audit(req, 'host.list', 'success'); res.json({ success: true, hosts: await Promise.all(rows.map(publicHost)) }); } catch (error) { audit(req, 'host.list', 'failed'); return publicError(res, error); } });
  router.get('/hosts/:id', async (req, res) => { try { const host = await hosts.get(req.params.id); if (!host) { audit(req, 'host.read', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); } audit(req, 'host.read', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host: await publicHost(host) }); } catch (error) { audit(req, 'host.read', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts', async (req, res) => { try { const input = req.body || {}; let host; let credentialId = input.credentialId; if (!credentialId && input.credential) { const created = await store.transaction(async tx => { const credential = await credentials.create(input.credential, tx); const item = await hosts.create({ ...input, credentialId: credential.id }, tx); return { host: item, credentialId: credential.id }; }); host = created.host; credentialId = created.credentialId; } else host = await hosts.create({ ...input, credentialId }); audit(req, 'host.create', 'success', { hostId: host.id, credentialId }); res.status(201).json({ success: true, host: await publicHost(host) }); } catch (error) { audit(req, 'host.create', 'failed'); return publicError(res, error); } });
  router.patch('/hosts/:id', async (req, res) => { try { const host = await hosts.update(req.params.id, req.body || {}); audit(req, 'host.update', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host: await publicHost(host) }); } catch (error) { audit(req, 'host.update', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.delete('/hosts/:id', async (req, res) => { try { if (isHostActive(req.params.id)) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); return res.status(409).json({ success: false, message: 'Host has active terminal sessions', code: 'HOST_SESSION_ACTIVE' }); } const host = await hosts.remove(req.params.id); audit(req, 'host.delete', 'success', { hostId: host.id }); res.json({ success: true }); } catch (error) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/test', async (req, res) => { try { const host = await hosts.get(req.params.id); if (!host) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); } const purpose = 'terminal'; const connection = await resolveHostConnection(req.params.id, purpose); const result = await testConnection(connection); if (!result.success) { audit(req, 'connection.test', 'failed', { hostId: host.id, credentialId: host.credentialId }); return res.status(502).json(result); } const issued = issueConnectionTicket(req.user, connection, host.os === 'windows' ? 'rdp' : 'ssh', { hostId: host.id, purpose }); audit(req, 'connection.test', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, hostId: host.id, connectionTicket: issued.ticket, connectionTicketExpiresAt: issued.expiresAt, message: result.message }); } catch (error) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/tickets', async (req, res) => { try { const host = await hosts.get(req.params.id); const purpose = String(req.body?.purpose || 'terminal'); if (!host || !['terminal', 'monitor', 'upload', 'software', 'remote-desktop'].includes(purpose)) throw new Error('Host ticket request is invalid'); const connection = await resolveHostConnection(host.id, purpose); const capability = purpose === 'remote-desktop' && host.os === 'windows' ? 'rdp' : 'ssh'; const issued = issueConnectionTicket(req.user, connection, capability, { hostId: host.id, purpose, oneTime: ['upload', 'software', 'remote-desktop'].includes(purpose) }); audit(req, 'ticket.issue', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, ticket: issued.ticket, expiresAt: issued.expiresAt, hostId: host.id, purpose }); } catch (error) { audit(req, 'ticket.issue', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.get('/credentials', async (req, res) => { try { audit(req, 'credential.list', 'success'); res.json({ success: true, credentials: await credentials.list() }); } catch (error) { audit(req, 'credential.list', 'failed'); return publicError(res, error); } });
  router.post('/credentials', async (req, res) => { try { const item = await credentials.create(req.body || {}); audit(req, 'credential.create', 'success', { credentialId: item.id }); res.status(201).json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.create', 'failed'); return publicError(res, error); } });
  router.patch('/credentials/:id', async (req, res) => { try { const item = await credentials.update(req.params.id, req.body || {}); audit(req, 'credential.update', 'success', { credentialId: item.id }); res.json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.update', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.delete('/credentials/:id', async (req, res) => { try { await credentials.remove(req.params.id); audit(req, 'credential.delete', 'success', { credentialId: req.params.id }); res.json({ success: true }); } catch (error) { audit(req, 'credential.delete', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.get('/settings/panel', async (req, res) => { try { const rows = await Promise.all(settingKeys.map(key => settings.get(key))); const values = Object.fromEntries(rows.filter(Boolean).map(row => [row.key, row.value])); audit(req, 'settings.read', 'success'); res.json({ success: true, settings: { defaultDir: values['ui.defaultDir'] || '', terminalFontSize: Number(values['ui.terminalFontSize']) || 14, toastDuration: Number(values['ui.toastDuration']) || 3500, monitorInterval: Number(values['monitor.refreshInterval']) || 10000, monitorSampleIntervalSeconds: Number(values['monitor.sampleIntervalSeconds']) || 60, monitorRetentionDays: Number(values['monitor.retentionDays']) || 7, monitorMaxConcurrency: Number(values['monitor.maxConcurrency']) || 5 } }); } catch (error) { audit(req, 'settings.read', 'failed'); return publicError(res, error); } });
  router.put('/settings/panel', async (req, res) => { try { const values = normalizePanelSettings(req.body || {}); await store.transaction(async tx => { for (const [key, value] of Object.entries(values)) await settings.set(key, value, tx); }); await onMonitoringSettingsChanged(); audit(req, 'settings.update', 'success'); res.json({ success: true, settings: { defaultDir: values['ui.defaultDir'], terminalFontSize: Number(values['ui.terminalFontSize']), toastDuration: Number(values['ui.toastDuration']), monitorInterval: Number(values['monitor.refreshInterval']), monitorSampleIntervalSeconds: Number(values['monitor.sampleIntervalSeconds']), monitorRetentionDays: Number(values['monitor.retentionDays']), monitorMaxConcurrency: Number(values['monitor.maxConcurrency']) } }); } catch (error) { audit(req, 'settings.update', 'failed'); return publicError(res, error); } });
  router.post('/migrations/browser-hosts', async (req, res) => {
    const input = req.body || {};
    try {
      const legacyHostId = String(input.legacyHostId || '').trim();
      if (!legacyHostId || !input.host || !input.credential) throw new Error('Migration record is incomplete');
      const migrated = await store.transaction(async tx => {
        const existing = await mappings.get('legacy_browser_host', legacyHostId, tx);
        if (existing) return { host: await hosts.get(existing.targetId, tx), credentialId: '', alreadyMigrated: true };
        const credential = await credentials.create(input.credential, tx);
        const host = await hosts.create({ ...input.host, credentialId: credential.id, migrationSourceId: legacyHostId }, tx);
        await mappings.create({ sourceType: 'legacy_browser_host', sourceId: legacyHostId, targetType: 'host', targetId: host.id, createdAt: host.createdAt }, tx);
        return { host, credentialId: credential.id, alreadyMigrated: false };
      });
      if (!migrated.host) throw new Error('Migration target does not exist');
      const credentialId = migrated.credentialId || migrated.host.credentialId;
      audit(req, 'legacy.migrate', 'success', { hostId: migrated.host.id, credentialId });
      return res.status(migrated.alreadyMigrated ? 200 : 201).json({ success: true, legacyHostId, hostId: migrated.host.id, credentialId, migrated: !migrated.alreadyMigrated, alreadyMigrated: migrated.alreadyMigrated });
    } catch (error) { audit(req, 'legacy.migrate', 'failed'); return publicError(res, error); }
  });
  return router;
}

module.exports = createAssetRouter;
