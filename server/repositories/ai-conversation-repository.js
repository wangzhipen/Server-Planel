'use strict';

/** SQLite repository for user-isolated AI conversations and bounded message history. */
const { randomUUID } = require('node:crypto');

const MAX_TITLE = 120;
const MAX_MESSAGE = 20000;
const MAX_PAGE_SIZE = 100;
function text(value, max) { return String(value ?? '').trim().slice(0, max); }
function rowConversation(row) { return row ? { id: row.id, title: row.title, createdByUserId: row.created_by_user_id, createdByUsername: row.created_by_username, defaultHostId: row.default_host_id || '', createdAt: row.created_at, updatedAt: row.updated_at } : null; }
function rowMessage(row) { return row ? { id: row.id, conversationId: row.conversation_id, role: row.role, content: row.content, model: row.model || '', providerName: row.provider_name || '', hostId: row.host_id || '', contextType: row.context_type || '', createdAt: row.created_at } : null; }
function notFound() { const error = new Error('AI conversation does not exist'); error.code = 'AI_CONVERSATION_NOT_FOUND'; return error; }
function createAiConversationRepository(database, { id = randomUUID, now = () => new Date() } = {}) {
  const timestamp = () => new Date(now()).toISOString();
  async function get(idValue, userId, source = database) { return rowConversation(await source.get('SELECT * FROM ai_conversations WHERE id = ? AND created_by_user_id = ?', [String(idValue), String(userId)])); }
  async function create(input = {}) {
    const userId = text(input.createdByUserId, 160); const username = text(input.createdByUsername, 160); const title = text(input.title || '新建对话', MAX_TITLE) || '新建对话';
    if (!userId || !username) throw new Error('AI conversation owner is required');
    const at = timestamp(); const conversation = { id: id(), title, createdByUserId: userId, createdByUsername: username, defaultHostId: text(input.defaultHostId, 160) || '' };
    await database.run('INSERT INTO ai_conversations (id, title, created_by_user_id, created_by_username, default_host_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)', [conversation.id, conversation.title, userId, username, conversation.defaultHostId || null, at, at]);
    return get(conversation.id, userId);
  }
  async function list(userId, { limit = 30, offset = 0 } = {}) {
    const safeLimit = Math.max(1, Math.min(MAX_PAGE_SIZE, Number(limit) || 30)); const safeOffset = Math.max(0, Number(offset) || 0);
    const total = await database.get('SELECT COUNT(*) AS count FROM ai_conversations WHERE created_by_user_id = ?', [String(userId)]);
    const rows = await database.all('SELECT * FROM ai_conversations WHERE created_by_user_id = ? ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?', [String(userId), safeLimit, safeOffset]);
    return { conversations: rows.map(rowConversation), total: total.count, limit: safeLimit, offset: safeOffset };
  }
  async function update(idValue, userId, input = {}) {
    const current = await get(idValue, userId); if (!current) throw notFound();
    const title = input.title === undefined ? current.title : text(input.title, MAX_TITLE); const defaultHostId = input.defaultHostId === undefined ? current.defaultHostId : text(input.defaultHostId, 160);
    if (!title) throw new Error('AI conversation title is required');
    await database.run('UPDATE ai_conversations SET title = ?, default_host_id = ?, updated_at = ? WHERE id = ? AND created_by_user_id = ?', [title, defaultHostId || null, timestamp(), current.id, String(userId)]);
    return get(current.id, userId);
  }
  async function remove(idValue, userId) { const current = await get(idValue, userId); if (!current) throw notFound(); await database.transaction(async tx => { await tx.run('DELETE FROM ai_conversations WHERE id = ? AND created_by_user_id = ?', [current.id, String(userId)]); }); return current; }
  async function messages(idValue, userId, { limit = 50, offset = 0 } = {}) {
    const current = await get(idValue, userId); if (!current) throw notFound(); const safeLimit = Math.max(1, Math.min(MAX_PAGE_SIZE, Number(limit) || 50)); const safeOffset = Math.max(0, Number(offset) || 0);
    const total = await database.get('SELECT COUNT(*) AS count FROM ai_messages WHERE conversation_id = ?', [current.id]);
    const rows = await database.all('SELECT * FROM ai_messages WHERE conversation_id = ? ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?', [current.id, safeLimit, safeOffset]);
    return { conversation: current, messages: rows.map(rowMessage), total: total.count, limit: safeLimit, offset: safeOffset };
  }
  async function addMessage(input = {}, source = database) {
    const conversation = await get(input.conversationId, input.createdByUserId, source); if (!conversation) throw notFound();
    const role = input.role === 'assistant' ? 'assistant' : input.role === 'user' ? 'user' : ''; const content = String(input.content ?? '');
    if (!role || !content.trim() || content.length > MAX_MESSAGE) throw new Error('AI message is invalid');
    const message = { id: id(), conversationId: conversation.id, role, content, model: text(input.model, 160), providerName: text(input.providerName, 120), hostId: text(input.hostId, 160), contextType: text(input.contextType, 120), createdAt: timestamp() };
    await source.run('INSERT INTO ai_messages (id, conversation_id, role, content, model, provider_name, host_id, context_type, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)', [message.id, message.conversationId, message.role, message.content, message.model || null, message.providerName || null, message.hostId || null, message.contextType || null, message.createdAt]);
    await source.run('UPDATE ai_conversations SET updated_at = ? WHERE id = ?', [message.createdAt, conversation.id]);
    return message;
  }
  return { get, create, list, update, remove, messages, addMessage, rowMessage, rowConversation, MAX_MESSAGE };
}
module.exports = { createAiConversationRepository, MAX_MESSAGE };
