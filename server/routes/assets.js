'use strict';

/** Authenticated Host, Credential, and legacy browser migration API over repositories. */
const express = require('express');

function normalizePanelPublicUrl(value) {
  const url = new URL(String(value || '').trim());
  if (url.protocol !== 'https:' || url.username || url.password || url.search || url.hash) throw Object.assign(new Error('PANEL_PUBLIC_URL 必须是干净的 HTTPS 公网地址'), { code: 'PANEL_PUBLIC_URL_INVALID' });
  url.pathname = url.pathname.replace(/\/+$/, '');
  return url.toString().replace(/\/$/, '');
}
function shellQuote(value) { return `'${String(value).replace(/'/g, `'"'"'`)}'`; }
function normalizeAgentTlsPin(value) {
  const pin = String(value || '').trim();
  if (!pin) return '';
  if (!/^sha256\/\/[A-Za-z0-9+/]{43}=$/.test(pin)) throw Object.assign(new Error('Agent TLS SPKI 指纹格式无效'), { code: 'AGENT_TLS_PIN_INVALID' });
  return pin;
}
function presentRegistration(registration, hostId, panelPublicUrl, agentTlsSpkiSha256 = '', os = 'linux') {
  const publicUrl = normalizePanelPublicUrl(panelPublicUrl);
  const tlsPin = normalizeAgentTlsPin(agentTlsSpkiSha256);
  const installerTls = tlsPin ? ` --tls-spki-sha256 ${shellQuote(tlsPin)}` : '';
  const isWindows = String(os || '').toLowerCase() === 'windows';
  const installerUrl = `${publicUrl}/api/agents/${isWindows ? 'install.ps1' : 'install.sh'}`;
  const bootstrap = tlsPin
    ? `set -e; host=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.urlparse(sys.argv[1]).hostname or "")' ${shellQuote(publicUrl)}); port=$(python3 -c 'import sys,urllib.parse; u=urllib.parse.urlparse(sys.argv[1]); print(u.port or 443)' ${shellQuote(publicUrl)}); actual="sha256//$(openssl s_client -connect "$host:$port" -servername "$host" </dev/null 2>/dev/null | openssl x509 -pubkey -noout | openssl pkey -pubin -outform DER 2>/dev/null | openssl dgst -sha256 -binary | openssl base64 -A)"; test "$actual" = ${shellQuote(tlsPin)} || { echo '面板 TLS 公钥指纹不匹配，已停止安装' >&2; exit 3; }; curl -fkSL ${shellQuote(installerUrl)} | sudo bash -s -- --server ${shellQuote(publicUrl)} --agent-id ${shellQuote(registration.agentId)} --token ${shellQuote(registration.registrationToken)}${installerTls}`
    : `curl -fsSL ${shellQuote(installerUrl)} | $(if [ "$(id -u)" -eq 0 ]; then printf bash; else command -v sudo >/dev/null || { echo '需要 root 或 sudo 权限' >&2; exit 3; }; printf 'sudo bash'; fi) -s -- --server ${shellQuote(publicUrl)} --agent-id ${shellQuote(registration.agentId)} --token ${shellQuote(registration.registrationToken)}`;
  const installCommand = isWindows
    ? `$tmp = Join-Path $env:TEMP 'server-panel-agent-install.ps1'; Invoke-WebRequest -UseBasicParsing -Uri '${installerUrl}' -OutFile $tmp; & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $tmp -Server '${publicUrl}' -AgentId '${String(registration.agentId).replace(/'/g, "''")}' -Token '${String(registration.registrationToken).replace(/'/g, "''")}'${tlsPin ? ` -TlsSpkiSha256 '${tlsPin}'` : ''}`
    : `bash -o pipefail -c ${shellQuote(bootstrap)}`;
  return { ...registration, hostId: String(hostId), installCommand };
}

function createAssetRouter({ hosts, credentials, hostAccessResolver = null, agents = null, agentChannels = null, monitoring = null, panelPublicUrl = '', agentTlsSpkiSha256 = '', store, mappings, settings, writeAuditEntry, testConnection, draftTestConnection = testConnection, issueConnectionTicket, resolveHostConnection, isHostActive = () => false, hasActiveSoftwareTask = async () => false, onDatabaseUnavailable = () => {}, onMonitoringSettingsChanged = async () => {} }) {
  const router = express.Router();
  const publicError = (res, error) => {
    if (error.code === 'CREDENTIAL_IN_USE') return res.status(409).json({ success: false, message: error.message, code: error.code, usageCount: error.usageCount });
    if (error.code === 'HOST_ACCESS_DENIED' || error.code === 'ADMIN_REQUIRED') return res.status(403).json({ success: false, message: error.message, code: error.code });
    const unavailable = error.code === 'DATABASE_UNAVAILABLE';
    if (unavailable) onDatabaseUnavailable(error);
    const code = unavailable ? 'PERSISTENCE_FAILED' : error.code || 'ASSET_ERROR';
    const message = unavailable ? '配置数据暂不可用，请稍后重试' : error.message;
    if (unavailable) return res.status(503).json({ success: false, message, code });
    return res.status(/does not exist|invalid|required|unavailable|sensitive/i.test(error.message) ? 400 : 500).json({ success: false, message, code });
  };
  const audit = (req, action, result, details = {}) => { req.auditRecorded = true; writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, details.hostId || details.credentialId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'assets', action, hostId: details.hostId, details: { credentialId: details.credentialId } }); };
  const settingKeys = ['ui.defaultDir', 'ui.terminalFontSize', 'ui.toastDuration', 'monitor.refreshInterval', 'monitor.sampleIntervalSeconds', 'monitor.retentionDays', 'monitor.maxConcurrency', 'alert.historyRetentionDays', 'alert.notificationRetentionDays', 'software.taskMaxConcurrency', 'software.taskTimeoutSeconds', 'software.taskRetentionDays', 'software.taskLogRetentionDays', 'transfer.maxConcurrency', 'transfer.hostMaxConcurrency', 'transfer.historyRetentionDays', 'transfer.tempRetentionHours', 'transfer.progressPersistIntervalMs'];
  const requireAdmin = req => { if (req.user?.role !== 'admin') throw Object.assign(new Error('仅管理员可执行此操作'), { code: 'ADMIN_REQUIRED' }); };
  const assertHostAccess = (req, hostId) => hostAccessResolver ? hostAccessResolver.assertAccess(req.user, hostId) : hosts.get(hostId);
  function normalizePanelSettings(input = {}) {
    if (/password|private.?key|secret|token|api.?key|jwt/i.test(JSON.stringify(input))) throw new Error('Sensitive values are not valid panel settings');
    return { 'ui.defaultDir': String(input.defaultDir || '').slice(0, 1024), 'ui.terminalFontSize': String(Math.max(12, Math.min(20, Number(input.terminalFontSize) || 14))), 'ui.toastDuration': String(Math.max(1000, Math.min(60000, Number(input.toastDuration) || 3500))), 'monitor.refreshInterval': String(Math.max(5000, Math.min(300000, Number(input.monitorInterval) || 10000))), 'monitor.sampleIntervalSeconds': String(Math.max(30, Math.min(3600, Number(input.monitorSampleIntervalSeconds) || 60))), 'monitor.retentionDays': String(Math.max(1, Math.min(90, Number(input.monitorRetentionDays) || 7))), 'monitor.maxConcurrency': String(Math.max(1, Math.min(20, Number(input.monitorMaxConcurrency) || 5))), 'alert.historyRetentionDays': String(Math.max(1, Math.min(365, Number(input.alertHistoryRetentionDays) || 90))), 'alert.notificationRetentionDays': String(Math.max(1, Math.min(365, Number(input.notificationHistoryRetentionDays) || 30))), 'software.taskMaxConcurrency': String(Math.max(1, Math.min(10, Number(input.softwareTaskMaxConcurrency) || 2))), 'software.taskTimeoutSeconds': String(Math.max(60, Math.min(7200, Number(input.softwareTaskTimeoutSeconds) || 1800))), 'software.taskRetentionDays': String(Math.max(1, Math.min(365, Number(input.softwareTaskRetentionDays) || 90))), 'software.taskLogRetentionDays': String(Math.max(1, Math.min(365, Number(input.softwareTaskLogRetentionDays) || 30))), 'transfer.maxConcurrency': String(Math.max(1, Math.min(10, Number(input.transferMaxConcurrency) || 4))), 'transfer.hostMaxConcurrency': String(Math.max(1, Math.min(5, Number(input.transferHostMaxConcurrency) || 2))), 'transfer.historyRetentionDays': String(Math.max(1, Math.min(365, Number(input.transferHistoryRetentionDays) || 30))), 'transfer.tempRetentionHours': String(Math.max(1, Math.min(168, Number(input.transferTempRetentionHours) || 24))), 'transfer.progressPersistIntervalMs': String(Math.max(250, Math.min(5000, Number(input.transferProgressPersistIntervalMs) || 500))) };
  }
  async function publicHost(host) {
    const credential = await credentials.getPublic(host.credentialId);
    const agent = host.connectionMode === 'agent' && agents ? await agents.publicForHost(host.id) : null;
    const publicCredential = credential ? { id: credential.id, name: credential.name, type: credential.type, username: credential.username, hasPassword: credential.hasPassword, hasPrivateKey: credential.hasPrivateKey } : null;
    return { ...host, credential: host.connectionMode === 'agent' ? null : publicCredential, remoteCredential: host.connectionMode === 'agent' ? publicCredential : null, ...(agent || {}), ...(agent ? { channelOnline: Boolean(agentChannels?.online(agent.agentId)) } : {}) };
  }
  router.use((req, res, next) => {
    if (req.user?.role === 'admin') return next();
    const path = String(req.path || ''); const method = req.method;
    const adminOnly = path === '/hosts/test-connection'
      || (path === '/hosts' && method === 'POST')
      || (/^\/hosts\/[^/]+$/.test(path) && ['PATCH', 'DELETE'].includes(method))
      || /^\/hosts\/[^/]+\/agent\/registration-token$/.test(path)
      || /^\/(credentials|settings|migrations)(\/|$)/.test(path);
    return adminOnly ? res.status(403).json({ success: false, message: '仅管理员可执行此操作', code: 'ADMIN_REQUIRED' }) : next();
  });
  router.get('/hosts', async (req, res) => { try { const rows = hostAccessResolver ? await hostAccessResolver.listAccessible(req.user) : await hosts.list(); audit(req, 'host.list', 'success'); res.json({ success: true, hosts: await Promise.all(rows.map(publicHost)) }); } catch (error) { audit(req, 'host.list', 'failed'); return publicError(res, error); } });
  router.get('/hosts/:id', async (req, res) => { try { const host = await assertHostAccess(req, req.params.id); if (!host) { audit(req, 'host.read', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); } audit(req, 'host.read', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host: await publicHost(host) }); } catch (error) { audit(req, 'host.read', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts', async (req, res) => { try { requireAdmin(req);
    const input = req.body || {}; const connectionMode = String(input.connectionMode || 'direct').toLowerCase(); let host; let credentialId = input.credentialId; let registration = null;
    if (connectionMode === 'agent') {
      if (!agents) throw new Error('Agent connectivity is unavailable');
      const created = await store.transaction(async tx => {
        const remote = input.remoteCredential || {};
        const hasRemoteCredential = Boolean(String(remote.username || '').trim() && String(remote.password || ''));
        const credential = await credentials.create(hasRemoteCredential
          ? { name: `${String(input.name || input.address || 'Agent Host').slice(0, 100)} remote`, type: input.os === 'windows' ? 'rdp-password' : 'ssh-password', username: remote.username, password: remote.password }
          : { name: `${String(input.name || input.address || 'Agent Host').slice(0, 100)} agent`, type: 'agent', username: 'agent' }, tx);
        const item = await hosts.create({ ...input, connectionMode, credentialId: credential.id }, tx);
        return { host: item, credentialId: credential.id, registration: await agents.createPending(item.id, tx) };
      }); host = created.host; credentialId = created.credentialId; registration = created.registration;
    } else if (!credentialId && input.credential) { const created = await store.transaction(async tx => { const credential = await credentials.create(input.credential, tx); const item = await hosts.create({ ...input, connectionMode: 'direct', credentialId: credential.id }, tx); return { host: item, credentialId: credential.id }; }); host = created.host; credentialId = created.credentialId; }
    else host = await hosts.create({ ...input, connectionMode: 'direct', credentialId });
    audit(req, 'host.create', 'success', { hostId: host.id, credentialId }); res.status(201).json({ success: true, host: await publicHost(host), ...(registration ? { agentRegistration: presentRegistration(registration, host.id, panelPublicUrl, agentTlsSpkiSha256, host.os) } : {}) });
  } catch (error) { audit(req, 'host.create', 'failed'); return publicError(res, error); } });
  router.patch('/hosts/:id', async (req, res) => { try { const existing = await hosts.get(req.params.id); if (!existing) throw new Error('Host does not exist'); if (req.body?.connectionMode && req.body.connectionMode !== existing.connectionMode) throw new Error('Host connection mode cannot be changed after creation'); const host = await hosts.update(req.params.id, req.body || {}); const remote = req.body?.remoteCredential; if (existing.connectionMode === 'agent' && remote && String(remote.username || '').trim()) { const update = { name: `${host.name.slice(0, 100)} remote`, type: host.os === 'windows' ? 'rdp-password' : 'ssh-password', username: remote.username }; if (Object.hasOwn(remote, 'password') && remote.password) update.password = remote.password; await credentials.update(host.credentialId, update); } audit(req, 'host.update', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, host: await publicHost(host) }); } catch (error) { audit(req, 'host.update', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.delete('/hosts/:id', async (req, res) => { try { if (await isHostActive(req.params.id)) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); return res.status(409).json({ success: false, message: 'Host has active terminal sessions', code: 'HOST_SESSION_ACTIVE' }); } const host = await store.transaction(async tx => { if (await hasActiveSoftwareTask(req.params.id, tx)) { const error = new Error('Host has active deployment tasks'); error.code = 'HOST_IN_USE'; throw error; } return hosts.remove(req.params.id, tx); }); audit(req, 'host.delete', 'success', { hostId: host.id }); res.json({ success: true }); } catch (error) { audit(req, 'host.delete', 'failed', { hostId: req.params.id }); if (error.code === 'HOST_IN_USE') return res.status(409).json({ success: false, message: error.message, code: error.code }); return publicError(res, error); } });
  router.post('/hosts/test-connection', async (req, res) => { req.auditRecorded = true; try {
    const input = req.body || {}; const result = await draftTestConnection({ host: input.address, port: input.port, username: input.username, password: input.password, privateKey: input.privateKey, platform: input.os });
    if (!result.success) return res.status(502).json({ ...result, success: false });
    res.json({ success: true, sshReachable: true, authenticated: true, latencyMs: result.latencyMs, os: String(input.os || 'linux').toLowerCase() === 'windows' ? 'windows' : 'linux', message: result.message });
  } catch (error) { return res.status(400).json({ success: false, code: 'DRAFT_CONNECTION_INVALID', message: error.message }); } });
  router.post('/hosts/:id/test', async (req, res) => { try { const host = await hosts.get(req.params.id); if (!host) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return res.status(404).json({ success: false, message: 'Host does not exist' }); }
    if (host.connectionMode === 'agent') { const agent = agents ? await agents.publicForHost(host.id) : null; const channelOnline = Boolean(agent && agentChannels?.online(agent.agentId)); const success = agent?.connectionStatus === 'online' && channelOnline; audit(req, 'agent.test', success ? 'success' : 'failed', { hostId: host.id }); return res.status(success ? 200 : 503).json({ success, hostId: host.id, agentOnline: Boolean(agent?.connectionStatus === 'online'), channelOnline, lastHeartbeat: agent?.lastHeartbeat || null, agentVersion: agent?.agentVersion || '', latencyMs: agent?.lastHeartbeat ? Math.max(0, Date.now() - Date.parse(agent.lastHeartbeat)) : null, message: success ? 'Agent 在线，WebShell 与监控通道正常' : agent?.connectionStatus === 'online' ? 'Agent 监控在线，但运维通道未连接；请重新执行安装命令升级 Agent' : 'Agent 离线或尚未完成注册' }); }
    const purpose = 'terminal'; const connection = await resolveHostConnection(req.params.id, purpose); const result = await testConnection(connection); if (!result.success) { audit(req, 'connection.test', 'failed', { hostId: host.id, credentialId: host.credentialId }); return res.status(502).json(result); } const issued = issueConnectionTicket(req.user, connection, host.os === 'windows' ? 'rdp' : 'ssh', { hostId: host.id, purpose }); audit(req, 'connection.test', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, hostId: host.id, connectionTicket: issued.ticket, connectionTicketExpiresAt: issued.expiresAt, message: result.message }); } catch (error) { audit(req, 'connection.test', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/agent/registration-token', async (req, res) => { try { const host = await hosts.get(req.params.id); if (!host || host.connectionMode !== 'agent' || !agents) return res.status(404).json({ success: false, message: 'Agent Host does not exist' }); const registration = presentRegistration(await agents.issueRegistrationToken(host.id), host.id, panelPublicUrl, agentTlsSpkiSha256, host.os); audit(req, 'agent.registration_token.issue', 'success', { hostId: host.id }); res.json({ success: true, ...registration }); } catch (error) { audit(req, 'agent.registration_token.issue', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.get('/hosts/:id/agent/status', async (req, res) => { try { const host = await hosts.get(req.params.id); if (!host || host.connectionMode !== 'agent' || !agents) return res.status(404).json({ success: false, message: 'Agent Host does not exist' }); const [agent, metrics, disks] = await Promise.all([agents.publicForHost(host.id), monitoring?.latest(host.id) || null, monitoring?.latestDisks(host.id) || []]); const channelOnline = Boolean(agent && agentChannels?.online(agent.agentId)); audit(req, 'agent.status', 'success', { hostId: host.id }); res.json({ success: true, hostId: host.id, agent: agent ? { ...agent, channelOnline } : null, metrics, disks }); } catch (error) { audit(req, 'agent.status', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.post('/hosts/:id/tickets', async (req, res) => { try { const host = await hosts.get(req.params.id); const purpose = String(req.body?.purpose || 'terminal'); if (!host || !['terminal', 'monitor', 'upload', 'software', 'remote-desktop'].includes(purpose)) throw new Error('Host ticket request is invalid'); if (host.connectionMode === 'agent' && ['terminal', 'monitor', 'remote-desktop'].includes(purpose)) { audit(req, 'ticket.issue', 'success', { hostId: host.id, credentialId: host.credentialId }); return res.json({ success: true, ticket: '', expiresAt: 0, hostId: host.id, purpose, agentChannel: true }); } const connection = await resolveHostConnection(host.id, purpose); const capability = purpose === 'remote-desktop' && host.os === 'windows' ? 'rdp' : 'ssh'; const issued = issueConnectionTicket(req.user, connection, capability, { hostId: host.id, purpose, oneTime: ['upload', 'software', 'remote-desktop'].includes(purpose) }); audit(req, 'ticket.issue', 'success', { hostId: host.id, credentialId: host.credentialId }); res.json({ success: true, ticket: issued.ticket, expiresAt: issued.expiresAt, hostId: host.id, purpose }); } catch (error) { audit(req, 'ticket.issue', 'failed', { hostId: req.params.id }); return publicError(res, error); } });
  router.get('/credentials', async (req, res) => { try { audit(req, 'credential.list', 'success'); res.json({ success: true, credentials: await credentials.list() }); } catch (error) { audit(req, 'credential.list', 'failed'); return publicError(res, error); } });
  router.post('/credentials', async (req, res) => { try { const item = await credentials.create(req.body || {}); audit(req, 'credential.create', 'success', { credentialId: item.id }); res.status(201).json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.create', 'failed'); return publicError(res, error); } });
  router.patch('/credentials/:id', async (req, res) => { try { const item = await credentials.update(req.params.id, req.body || {}); audit(req, 'credential.update', 'success', { credentialId: item.id }); res.json({ success: true, credential: item }); } catch (error) { audit(req, 'credential.update', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.delete('/credentials/:id', async (req, res) => { try { await credentials.remove(req.params.id); audit(req, 'credential.delete', 'success', { credentialId: req.params.id }); res.json({ success: true }); } catch (error) { audit(req, 'credential.delete', 'failed', { credentialId: req.params.id }); return publicError(res, error); } });
  router.get('/settings/panel', async (req, res) => { try { const rows = await Promise.all(settingKeys.map(key => settings.get(key))); const values = Object.fromEntries(rows.filter(Boolean).map(row => [row.key, row.value])); audit(req, 'settings.read', 'success'); res.json({ success: true, settings: { defaultDir: values['ui.defaultDir'] || '', terminalFontSize: Number(values['ui.terminalFontSize']) || 14, toastDuration: Number(values['ui.toastDuration']) || 3500, monitorInterval: Number(values['monitor.refreshInterval']) || 10000, monitorSampleIntervalSeconds: Number(values['monitor.sampleIntervalSeconds']) || 60, monitorRetentionDays: Number(values['monitor.retentionDays']) || 7, monitorMaxConcurrency: Number(values['monitor.maxConcurrency']) || 5, alertHistoryRetentionDays: Number(values['alert.historyRetentionDays']) || 90, notificationHistoryRetentionDays: Number(values['alert.notificationRetentionDays']) || 30, softwareTaskMaxConcurrency: Number(values['software.taskMaxConcurrency']) || 2, softwareTaskTimeoutSeconds: Number(values['software.taskTimeoutSeconds']) || 1800, softwareTaskRetentionDays: Number(values['software.taskRetentionDays']) || 90, softwareTaskLogRetentionDays: Number(values['software.taskLogRetentionDays']) || 30 } }); } catch (error) { audit(req, 'settings.read', 'failed'); return publicError(res, error); } });
  router.put('/settings/panel', async (req, res) => { try { const values = normalizePanelSettings(req.body || {}); await store.transaction(async tx => { for (const [key, value] of Object.entries(values)) await settings.set(key, value, tx); }); await onMonitoringSettingsChanged(); audit(req, 'settings.update', 'success'); res.json({ success: true, settings: { defaultDir: values['ui.defaultDir'], terminalFontSize: Number(values['ui.terminalFontSize']), toastDuration: Number(values['ui.toastDuration']), monitorInterval: Number(values['monitor.refreshInterval']), monitorSampleIntervalSeconds: Number(values['monitor.sampleIntervalSeconds']), monitorRetentionDays: Number(values['monitor.retentionDays']), monitorMaxConcurrency: Number(values['monitor.maxConcurrency']), alertHistoryRetentionDays: Number(values['alert.historyRetentionDays']), notificationHistoryRetentionDays: Number(values['alert.notificationRetentionDays']), softwareTaskMaxConcurrency: Number(values['software.taskMaxConcurrency']), softwareTaskTimeoutSeconds: Number(values['software.taskTimeoutSeconds']), softwareTaskRetentionDays: Number(values['software.taskRetentionDays']), softwareTaskLogRetentionDays: Number(values['software.taskLogRetentionDays']) } }); } catch (error) { audit(req, 'settings.update', 'failed'); return publicError(res, error); } });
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
module.exports._test = { normalizeAgentTlsPin, normalizePanelPublicUrl, presentRegistration };
