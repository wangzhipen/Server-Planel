const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs'); const os = require('node:os'); const path = require('node:path');
const { initDatabase, closeDatabase } = require('../db/database');
const { createAiConversationRepository } = require('../repositories/ai-conversation-repository');

test('AI conversations isolate users and cascade messages on explicit deletion', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v17-conv-')); const db = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'none.json'), application: false });
  try { const repo = createAiConversationRepository(db); const first = await repo.create({ createdByUserId: 'u1', createdByUsername: 'admin', title: 'Ops' }); await repo.addMessage({ conversationId: first.id, createdByUserId: 'u1', role: 'user', content: 'hello' }); assert.equal((await repo.list('u2')).total, 0); assert.equal((await repo.messages(first.id, 'u1')).total, 1); await repo.remove(first.id, 'u1'); await assert.rejects(() => repo.messages(first.id, 'u1'), error => error.code === 'AI_CONVERSATION_NOT_FOUND'); }
  finally { await closeDatabase(db); }
});
