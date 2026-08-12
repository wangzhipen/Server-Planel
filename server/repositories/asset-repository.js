'use strict';

/** Canonical Host/Credential JSON store with serialized atomic persistence. */
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

function clone(value) { return JSON.parse(JSON.stringify(value)); }

function createAssetRepository(options = {}) {
  const dataDir = path.resolve(options.dataDir || process.env.PANEL_DATA_DIR || path.join(__dirname, '..', 'data'));
  const file = path.join(dataDir, 'host-assets.json');
  let writeQueue = Promise.resolve();
  function read() {
    try {
      const parsed = JSON.parse(fs.readFileSync(file, 'utf8'));
      return { hosts: Array.isArray(parsed.hosts) ? parsed.hosts : [], credentials: Array.isArray(parsed.credentials) ? parsed.credentials : [] };
    } catch (error) {
      if (error.code === 'ENOENT') return { hosts: [], credentials: [] };
      throw new Error('Host asset data is unreadable');
    }
  }
  function mutate(mutator) {
    const action = writeQueue.then(async () => {
      const data = read();
      const result = await mutator(data);
      fs.mkdirSync(dataDir, { recursive: true, mode: 0o700 });
      const temp = `${file}.${process.pid}.${crypto.randomBytes(6).toString('hex')}.tmp`;
      fs.writeFileSync(temp, JSON.stringify(data, null, 2), { encoding: 'utf8', mode: 0o600 });
      fs.renameSync(temp, file);
      return clone(result);
    });
    writeQueue = action.catch(() => {});
    return action;
  }
  return { read: () => clone(read()), mutate, file };
}

module.exports = { createAssetRepository };
