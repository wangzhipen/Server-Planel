'use strict';

/** SQLite repository for provider-reported AI usage and latency statistics. */
const { randomUUID } = require('node:crypto');
function numberOrNull(value) { const n = Number(value); return Number.isInteger(n) && n >= 0 ? n : null; }
function createAiUsageRepository(database, { id = randomUUID, now = () => new Date() } = {}) {
  async function record(input = {}, source = database) {
    const at = new Date(now()).toISOString(); const usage = { id: id(), conversationId: input.conversationId || null, messageId: input.messageId || null, provider: String(input.provider || '').slice(0, 120) || null, model: String(input.model || '').slice(0, 160) || null, promptTokens: numberOrNull(input.promptTokens), completionTokens: numberOrNull(input.completionTokens), totalTokens: numberOrNull(input.totalTokens), latencyMs: numberOrNull(input.latencyMs), streaming: input.streaming ? 1 : 0, vision: input.vision ? 1 : 0, success: input.success ? 1 : 0, errorCode: String(input.errorCode || '').slice(0, 120) || null, createdAt: at };
    await source.run('INSERT INTO ai_usage_records (id, conversation_id, message_id, provider, model, prompt_tokens, completion_tokens, total_tokens, latency_ms, streaming, vision, success, error_code, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)', [usage.id, usage.conversationId, usage.messageId, usage.provider, usage.model, usage.promptTokens, usage.completionTokens, usage.totalTokens, usage.latencyMs, usage.streaming, usage.vision, usage.success, usage.errorCode, usage.createdAt]);
    return usage;
  }
  async function summary(userId, { from } = {}) {
    const start = from ? new Date(from).toISOString() : new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString();
    const row = await database.get(`SELECT COUNT(*) AS requests, SUM(CASE WHEN u.success = 1 THEN 1 ELSE 0 END) AS successes, SUM(CASE WHEN u.total_tokens IS NOT NULL THEN u.total_tokens ELSE 0 END) AS known_tokens, AVG(CASE WHEN u.latency_ms IS NOT NULL THEN u.latency_ms END) AS avg_latency_ms FROM ai_usage_records u LEFT JOIN ai_conversations c ON c.id = u.conversation_id WHERE c.created_by_user_id = ? AND u.created_at >= ?`, [String(userId), start]);
    return { requests: row?.requests || 0, successes: row?.successes || 0, successRate: row?.requests ? Number(((row.successes || 0) / row.requests * 100).toFixed(1)) : 0, knownTokens: row?.known_tokens || 0, averageLatencyMs: row?.avg_latency_ms ? Math.round(row.avg_latency_ms) : null, from: start };
  }
  return { record, summary };
}
module.exports = { createAiUsageRepository };
