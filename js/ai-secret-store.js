/** 当前浏览器会话内按服务商隔离保存 AI API Key，不写入服务器或持久化配置。 */
const AISecretStore = (() => {
  const prefix = 'ai.providerSecrets.';
  const legacyMapKey = 'panel_ai_api_keys';
  const legacyKey = 'panel_ai_api_key';
  const listeners = new Set();
  const knownKeys = new Set();

  function storageKey(providerId) { return `${prefix}${String(providerId || '').trim()}`; }
  function get(providerId) {
    const id = String(providerId || '').trim();
    if (!id) return '';
    try {
      const scopedKey = storageKey(id); knownKeys.add(scopedKey);
      const current = sessionStorage.getItem(scopedKey);
      if (current) return current;
      // One-way migration from pre-3.1.1 session state, followed by cleanup.
      const legacyMap = JSON.parse(sessionStorage.getItem(legacyMapKey) || '{}');
      const migrated = typeof legacyMap?.[id] === 'string' ? legacyMap[id].trim() : '';
      const legacy = sessionStorage.getItem(legacyKey) || '';
      const value = migrated || legacy.trim();
      if (value) set(id, value);
      return value;
    } catch { return ''; }
  }
  function set(providerId, value) {
    const id = String(providerId || '').trim(); if (!id) return '';
    const key = String(value || '').trim();
    try {
      knownKeys.add(storageKey(id));
      if (key) sessionStorage.setItem(storageKey(id), key);
      else sessionStorage.removeItem(storageKey(id));
      sessionStorage.removeItem(legacyMapKey); sessionStorage.removeItem(legacyKey);
    } catch { /* sessionStorage can be unavailable in restricted browser contexts. */ }
    listeners.forEach(listener => { try { listener({ providerId: id, available: Boolean(key) }); } catch {} });
    EventBus?.emit?.('ai-secret:changed', { providerId: id, available: Boolean(key) });
    return key;
  }
  function remove(providerId) { return set(providerId, ''); }
  function has(providerId) { return Boolean(get(providerId)); }
  function clear() {
    try {
      Object.keys(sessionStorage).filter(key => key.startsWith(prefix)).forEach(key => knownKeys.add(key));
      knownKeys.forEach(key => { if (key.startsWith(prefix)) sessionStorage.removeItem(key); });
      knownKeys.clear();
      sessionStorage.removeItem(legacyMapKey); sessionStorage.removeItem(legacyKey);
    } catch {}
    EventBus?.emit?.('ai-secret:cleared');
  }
  function onChange(listener) { if (typeof listener === 'function') listeners.add(listener); return () => listeners.delete(listener); }
  return Object.freeze({ get, set, remove, has, clear, onChange });
})();
if (typeof window !== 'undefined') window.AISecretStore = AISecretStore;
