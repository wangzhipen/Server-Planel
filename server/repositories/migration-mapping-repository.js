'use strict';

/** Idempotent source-to-target migration mappings persisted in SQLite. */
function text(value, label) { const result = String(value || '').trim(); if (!result || result.length > 255) throw new Error(`${label} is invalid`); return result; }
function createMigrationMappingRepository(database) {
  async function get(sourceType, sourceId, source = database) { return source.get('SELECT source_type AS sourceType, source_id AS sourceId, target_type AS targetType, target_id AS targetId, created_at AS createdAt FROM migration_mappings WHERE source_type = ? AND source_id = ?', [text(sourceType, 'Migration source type'), text(sourceId, 'Migration source ID')]); }
  async function create(input, tx = database) { const sourceType = text(input.sourceType, 'Migration source type'); const sourceId = text(input.sourceId, 'Migration source ID'); const targetType = text(input.targetType, 'Migration target type'); const targetId = text(input.targetId, 'Migration target ID'); const createdAt = input.createdAt || new Date().toISOString(); await tx.run('INSERT OR IGNORE INTO migration_mappings (source_type, source_id, target_type, target_id, created_at) VALUES (?, ?, ?, ?, ?)', [sourceType, sourceId, targetType, targetId, createdAt]); return tx.get('SELECT source_type AS sourceType, source_id AS sourceId, target_type AS targetType, target_id AS targetId, created_at AS createdAt FROM migration_mappings WHERE source_type = ? AND source_id = ?', [sourceType, sourceId]); }
  return { get, create };
}
module.exports = { createMigrationMappingRepository };
