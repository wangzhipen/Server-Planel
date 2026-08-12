'use strict';

/** Server-safe configuration settings persisted in SQLite. */
const SENSITIVE_KEY = /password|private_?key|credential|secret|token|api_?key|jwt/i;
function validKey(key) { return /^[a-z][a-z0-9_.-]{0,127}$/i.test(key) && !SENSITIVE_KEY.test(key); }
function createSettingsRepository(database) {
  async function get(key, source = database) { if (!validKey(String(key))) throw new Error('Setting key is invalid'); return source.get('SELECT key, value, updated_at AS updatedAt FROM settings WHERE key = ?', [key]); }
  async function set(key, value, tx = database) { if (!validKey(String(key)) || typeof value !== 'string' || value.length > 65536) throw new Error('Setting is invalid'); const updatedAt = new Date().toISOString(); await tx.run('INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at', [key, value, updatedAt]); return get(key, tx); }
  return { get, set };
}
module.exports = { createSettingsRepository };
