'use strict';

/** Authenticated Host, Credential and legacy browser migration API. */
const express = require('express');

function createAssetRouter({ hosts, credentials, store, writeAuditEntry, testConnection, issueConnectionTicket, resolveHostConnection, isHostActive = () => false }) {
  const router = express.Router();
  const publicError = (res, error) => {
    if (error.code === 'CREDENTIAL_IN_USE') return res.status(409).json({ success: false, message: error.message, code: error.code, usageCount: error.usageCount });
    return res.status(/does not exist|invalid|required|unavailable/i.test(error.message) ? 400 : 500).json({ success: false, message: error.message, code: error.code || 'ASSET_ERROR' });
  };
  const audit = (req, action, result, details = {}) => { req.auditRecorded = true; writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, details.hostId || details.credentialId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'assets', action, hostId: details.hostId, details: { credentialId: details.credentialId } }); };
  function publicHost(host) {
    const credential = credentials.getPublic(host.credentialId);
    return { ...host, credential: credential ? { id: credential.id, name: credential.name, type: credential.type, username: credential.username, hasPassword: credential.hasPassword, hasPrivateKey: credential.hasPrivateKey } : null };
  }
  router.get('/hosts', (req, res) => { audit(req, 'host.list', 'success'); res.json({ success: true, hosts: hosts.list().map(publicHost) }); });
  router.get('/hosts/:id', (req, res) => { const host = hosts.get(req.params.id); if (!host) { audit(req, 'host.read', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); } audit(req, 'host.read', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host: publicHost(host) }); });
  router.post('/hosts', async (req, res) => { try { const input = req.body || {}; let host; let credentialId = input.credentialId; if (!credentialId && input.credential) { const created = await store.mutate(data => { const credential = credentials.createInData(data, input.credential); const item = hosts.createInData(data, { ...input, credentialId: credential.id }); return { host: item, credentialId: credential.id }; }); host = created.host; credentialId = created.credentialId; } else host = await hosts.create({ ...input, credentialId }); audit(req, 'host.create', 'success', { hostId: host.id, credentialId }); res.status(201).json({ success: true, host }); } catch (error) { audit(req, 'host.create', 'failed'); return publicError(res, error); } });
  router.patch('/hosts/:id', async (req, res) => { try { const host = await hosts.update(req.params.id, req.body || {}); audit(req, 'host.update', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host }); } catch (error) { audit(req, 'host.update', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.delete('/hosts/:id', async (req, res) => { try { if (isHostActive(req.params.id)) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); return res.status(409).json({ success: false, message: 'Host has active terminal sessions', code: 'HOST_SESSION_ACTIVE' }); } const host = await hosts.remove(req.params.id); audit(req, 'host.delete', 'success', { hostId: host.id }); res.json({ success: true }); } catch (error) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/test', async (req, res) => { try { const host = hosts.get(req.params.id); if (!host) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); } const purpose = 'terminal'; const connection = resolveHostConnection(req.params.id, purpose); const result = await testConnection(connection); if (!result.success) { audit(req, 'connection.test', 'failed', { hostId: host.id, credentialId: host.credentialId }); return res.status(502).json(result); } const issued = issueConnectionTicket(req.user, connection, host.os === 'windows' ? 'rdp' : 'ssh', { hostId: host.id, purpose }); audit(req, 'connection.test', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, hostId: host.id, connectionTicket: issued.ticket, connectionTicketExpiresAt: issued.expiresAt, message: result.message }); } catch (error) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/tickets', (req, res) => { try { const host = hosts.get(req.params.id); const purpose = String(req.body?.purpose || 'terminal'); if (!host || !['terminal', 'monitor', 'upload', 'software', 'remote-desktop'].includes(purpose)) throw new Error('Host ticket request is invalid'); const connection = resolveHostConnection(host.id, purpose); const capability = purpose === 'remote-desktop' && host.os === 'windows' ? 'rdp' : 'ssh'; const issued = issueConnectionTicket(req.user, connection, capability, { hostId: host.id, purpose, oneTime: ['upload', 'software', 'remote-desktop'].includes(purpose) }); audit(req, 'ticket.issue', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, ticket: issued.ticket, expiresAt: issued.expiresAt, hostId: host.id, purpose }); } catch (error) { audit(req, 'ticket.issue', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.get('/credentials', (req, res) => { audit(req, 'credential.list', 'success'); res.json({ success: true, credentials: credentials.list() }); });
  router.post('/credentials', async (req, res) => { try { const item = await credentials.create(req.body || {}); audit(req, 'credential.create', 'success', { credentialId: item.id }); res.status(201).json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.create', 'failed'); return publicError(res, error); } });
  router.patch('/credentials/:id', async (req, res) => { try { const item = await credentials.update(req.params.id, req.body || {}); audit(req, 'credential.update', 'success', { credentialId: item.id }); res.json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.update', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.delete('/credentials/:id', async (req, res) => { try { await credentials.remove(req.params.id); audit(req, 'credential.delete', 'success', { credentialId: req.params.id }); res.json({ success: true }); } catch (error) { audit(req, 'credential.delete', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.post('/migrations/browser-hosts', async (req, res) => {
    const input = req.body || {};
    try {
      const legacyHostId = String(input.legacyHostId || '').trim();
      if (!legacyHostId || !input.host || !input.credential) throw new Error('Migration record is incomplete');
      const migrated = await store.mutate(data => {
        const existing = data.hosts.find(host => host.migrationSourceId === legacyHostId);
        if (existing) return { host: existing, credentialId: existing.credentialId, alreadyMigrated: true };
        const credential = credentials.createInData(data, input.credential);
        const host = hosts.createInData(data, { ...input.host, credentialId: credential.id, migrationSourceId: legacyHostId });
        return { host, credentialId: credential.id, alreadyMigrated: false };
      });
      if (migrated.alreadyMigrated) { audit(req, 'legacy.migrate', 'success', { hostId: migrated.host.id, credentialId: migrated.credentialId }); return res.json({ success: true, legacyHostId, hostId: migrated.host.id, credentialId: migrated.credentialId, migrated: false, alreadyMigrated: true }); }
      audit(req, 'legacy.migrate', 'success', { hostId: migrated.host.id, credentialId: migrated.credentialId });
      return res.status(201).json({ success: true, legacyHostId, hostId: migrated.host.id, credentialId: migrated.credentialId, migrated: true });
    } catch (error) { audit(req, 'legacy.migrate', 'failed'); return publicError(res, error); }
  });
  return router;
}

module.exports = createAssetRouter;
