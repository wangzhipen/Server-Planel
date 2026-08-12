'use strict';

/** HTTPS-only, DNS-pinned and HMAC-signed outbound webhook client. */
const crypto = require('crypto');
const dns = require('dns').promises;
const https = require('https');
const net = require('net');
const { decryptApplicationSecret } = require('./credential-crypto');

function isPrivateAddress(address) {
  const family = net.isIP(String(address || ''));
  if (family === 4) { const [a, b] = String(address).split('.').map(Number); return a === 0 || a === 10 || a === 127 || (a === 169 && b === 254) || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 100 && b >= 64 && b <= 127); }
  if (family === 6) { const value = String(address).toLowerCase(); return value === '::' || value === '::1' || value.startsWith('fe80:') || value.startsWith('fc') || value.startsWith('fd') || value.startsWith('::ffff:127.') || value.startsWith('::ffff:10.') || value.startsWith('::ffff:192.168.') || /^::ffff:172\.(1[6-9]|2\d|3[01])\./.test(value); }
  return false;
}
function allowsPrivateNetwork(env = process.env) { return String(env.ALLOW_PRIVATE_WEBHOOKS || '').toLowerCase() === 'true'; }
function normalizeWebhookUrl(value, env = process.env) {
  const url = new URL(String(value || '').trim()); const insecure = String(env.ALLOW_INSECURE_WEBHOOKS || '').toLowerCase() === 'true';
  if (url.protocol !== 'https:' && !(insecure && url.protocol === 'http:')) throw new Error('Webhook must use HTTPS');
  if (url.username || url.password || url.search || url.hash) throw new Error('Webhook URL cannot contain credentials, query parameters, or fragments');
  const hostname = url.hostname.replace(/^\[|\]$/g, '');
  if (net.isIP(hostname) && isPrivateAddress(hostname) && !allowsPrivateNetwork(env)) throw new Error('Webhook cannot target a private or loopback address');
  return url;
}
async function verifiedLookup(urlValue, env = process.env) {
  const url = normalizeWebhookUrl(urlValue, env); const hostname = url.hostname.replace(/^\[|\]$/g, '');
  if (net.isIP(hostname)) return (_host, _options, callback) => callback(null, hostname, net.isIP(hostname));
  const addresses = await dns.lookup(hostname, { all: true, verbatim: true });
  if (!addresses.length || (!allowsPrivateNetwork(env) && addresses.some(item => isPrivateAddress(item.address)))) throw new Error('Webhook cannot resolve to a private or loopback address');
  const selected = addresses[0]; return (_host, _options, callback) => callback(null, selected.address, selected.family);
}
function sign(body, secret) { return secret ? `sha256=${crypto.createHmac('sha256', secret).update(body).digest('hex')}` : ''; }
function sendWebhook({ url, encryptedSecret, payload, timeoutMs = 10000, env = process.env, request = https.request }) {
  return new Promise(async (resolve, reject) => {
    let parsed; let lookup; try { parsed = normalizeWebhookUrl(url, env); lookup = await verifiedLookup(url, env); } catch (error) { reject(error); return; }
    const body = JSON.stringify(payload); let secret = ''; try { secret = encryptedSecret ? decryptApplicationSecret(encryptedSecret, env) : ''; } catch { reject(new Error('Webhook secret is unavailable')); return; }
    const headers = { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body), 'User-Agent': 'ServerOps-Alerting/1.4B', Accept: 'application/json' }; const signature = sign(body, secret); if (signature) headers['X-Panel-Signature'] = signature;
    const client = parsed.protocol === 'http:' ? require('http') : https;
    const req = client.request(parsed, { method: 'POST', headers, timeout: timeoutMs, lookup, agent: parsed.protocol === 'https:' ? new https.Agent({ keepAlive: true, maxSockets: 16 }) : undefined }, res => { let bytes = 0; res.on('data', chunk => { bytes += chunk.length; if (bytes > 8192) res.destroy(); }); res.on('end', () => resolve({ statusCode: res.statusCode || 0 })); });
    req.on('timeout', () => req.destroy(Object.assign(new Error('Webhook timed out'), { code: 'WEBHOOK_TIMEOUT' }))); req.on('error', reject); req.write(body); req.end();
  });
}

module.exports = { isPrivateAddress, allowsPrivateNetwork, normalizeWebhookUrl, verifiedLookup, sign, sendWebhook };
