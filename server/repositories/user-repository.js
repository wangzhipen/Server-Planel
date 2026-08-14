'use strict';

/** SQLite users and explicit member-to-Host assignments. */
const crypto = require('crypto');

function derive(password, salt) {
  return new Promise((resolve, reject) => crypto.scrypt(String(password), salt, 64, (error, key) => error ? reject(error) : resolve(key.toString('base64'))));
}
function publicUser(row) {
  return row ? { id: row.id, username: row.username, role: row.role, enabled: Boolean(row.enabled), createdAt: row.created_at, updatedAt: row.updated_at } : null;
}
function createUserRepository(database) {
  const select = 'SELECT id, username, role, password_salt, password_hash, enabled, created_at, updated_at FROM users';
  async function create(input = {}) {
    const username = String(input.username || '').trim();
    const role = String(input.role || 'member').toLowerCase();
    const password = String(input.password || '');
    if (!/^[a-zA-Z0-9._-]{3,64}$/.test(username)) throw new Error('Username is invalid');
    if (!['admin', 'member'].includes(role)) throw new Error('User role is invalid');
    if (password.length < 12) throw new Error('Password must contain at least 12 characters');
    const id = input.id || crypto.randomUUID(); const salt = crypto.randomBytes(16).toString('base64'); const hash = await derive(password, salt); const timestamp = new Date().toISOString();
    await database.run('INSERT INTO users (id, username, role, password_salt, password_hash, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)', [id, username, role, salt, hash, timestamp, timestamp]);
    return { id, username, role, enabled: true, createdAt: timestamp, updatedAt: timestamp };
  }
  async function getByUsername(username) { return database.get(`${select} WHERE username = ? COLLATE NOCASE`, [String(username || '').trim()]); }
  async function authenticate(username, password) {
    const row = await getByUsername(username); if (!row || !row.enabled) return null;
    const actual = Buffer.from(await derive(password, row.password_salt), 'base64'); const expected = Buffer.from(row.password_hash, 'base64');
    return actual.length === expected.length && crypto.timingSafeEqual(actual, expected) ? publicUser(row) : null;
  }
  async function changePassword(userId, currentPassword, newPassword) {
    const row = await database.get(`${select} WHERE id = ?`, [String(userId || '')]);
    if (!row || !row.enabled) throw Object.assign(new Error('用户不存在或已禁用'), { code: 'USER_NOT_AVAILABLE' });
    const actual = Buffer.from(await derive(currentPassword, row.password_salt), 'base64'); const expected = Buffer.from(row.password_hash, 'base64');
    if (actual.length !== expected.length || !crypto.timingSafeEqual(actual, expected)) throw Object.assign(new Error('当前密码不正确'), { code: 'CURRENT_PASSWORD_INVALID' });
    if (String(newPassword || '').length < 12) throw Object.assign(new Error('新密码至少需要 12 个字符'), { code: 'PASSWORD_TOO_SHORT' });
    const salt = crypto.randomBytes(16).toString('base64'); const hash = await derive(newPassword, salt); const timestamp = new Date().toISOString();
    await database.run('UPDATE users SET password_salt = ?, password_hash = ?, updated_at = ? WHERE id = ?', [salt, hash, timestamp, row.id]);
    return true;
  }
  async function list() { return (await database.all(`${select} ORDER BY username COLLATE NOCASE`)).map(publicUser); }
  async function assignHosts(userId, hostIds = []) {
    const unique = [...new Set(hostIds.map(String).filter(Boolean))];
    return database.transaction(async tx => {
      const user = await tx.get('SELECT id FROM users WHERE id = ?', [String(userId)]); if (!user) throw new Error('User does not exist');
      for (const hostId of unique) if (!await tx.get('SELECT id FROM hosts WHERE id = ?', [hostId])) throw new Error('Host does not exist');
      await tx.run('DELETE FROM user_host_access WHERE user_id = ?', [String(userId)]);
      const timestamp = new Date().toISOString();
      for (const hostId of unique) await tx.run('INSERT INTO user_host_access (user_id, host_id, created_at) VALUES (?, ?, ?)', [String(userId), hostId, timestamp]);
      return unique;
    });
  }
  async function hostIds(userId) { return (await database.all('SELECT host_id FROM user_host_access WHERE user_id = ? ORDER BY host_id', [String(userId)])).map(row => row.host_id); }
  return { create, authenticate, changePassword, list, assignHosts, hostIds, getByUsername, publicUser };
}

module.exports = { createUserRepository };
