'use strict';

/** Resolves encrypted Credential data only for short-lived server connection use. */
const { decryptCredentialSecret } = require('./credential-crypto');
function createHostConnectionResolver(hosts, credentials, env = process.env) {
  return async function resolveHostConnection(hostId, purpose = 'terminal') {
    const host = await hosts.get(String(hostId || ''));
    if (!host || !host.enabled) throw new Error('Host does not exist or is disabled');
    const credential = await credentials.getInternal(host.credentialId);
    if (!credential) throw new Error('Host credential does not exist');
    const password = decryptCredentialSecret(credential.encryptedPassword, env);
    const privateKey = decryptCredentialSecret(credential.encryptedPrivateKey, env);
    if (purpose === 'remote-desktop' && !password) throw new Error('Remote desktop requires password credential');
    return { hostId: host.id, host: host.address, port: host.sshPort, desktopPort: host.rdpPort, username: credential.username, password, privateKey, platform: host.os, monitorBackend: host.monitorType, purpose };
  };
}
module.exports = { createHostConnectionResolver };
