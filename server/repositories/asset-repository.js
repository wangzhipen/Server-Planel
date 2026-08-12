'use strict';

/** SQLite transaction facade retained for coordinated Host and Credential writes. */
function createAssetRepository(database) {
  if (!database || typeof database.transaction !== 'function') throw new Error('SQLite database is required');
  return {
    transaction(work) { return database.transaction(work); },
    database,
  };
}
module.exports = { createAssetRepository };
