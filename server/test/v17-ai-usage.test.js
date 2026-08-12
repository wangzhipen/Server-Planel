const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs'); const os = require('node:os'); const path = require('node:path');
const { initDatabase, closeDatabase } = require('../db/database'); const { createAiConversationRepository } = require('../repositories/ai-conversation-repository'); const { createAiUsageRepository } = require('../repositories/ai-usage-repository');
test('AI usage summary only counts conversations owned by the requesting user', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v17-usage-')); const db = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'none.json'), application: false });
  try { const conversations = createAiConversationRepository(db); const usage = createAiUsageRepository(db); const c1 = await conversations.create({ createdByUserId: 'u1', createdByUsername: 'admin' }); const c2 = await conversations.create({ createdByUserId: 'u2', createdByUsername: 'other' }); await usage.record({ conversationId: c1.id, provider: 'mock', model: 'm', totalTokens: 4, latencyMs: 20, success: true }); await usage.record({ conversationId: c2.id, provider: 'mock', model: 'm', totalTokens: 9, latencyMs: 40, success: false }); const summary = await usage.summary('u1'); assert.equal(summary.requests, 1); assert.equal(summary.knownTokens, 4); }
  finally { await closeDatabase(db); }
});
