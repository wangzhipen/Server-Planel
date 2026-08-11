'use strict';

function asNonNegativeInteger(value) {
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? Math.floor(number) : 0;
}

function buildAdminOverview({ username, version, uptimeSeconds, audit = {}, passwordChangeEnabled = false, now = new Date() }) {
  return {
    account: {
      username: String(username || ''),
      passwordChangeEnabled: Boolean(passwordChangeEnabled),
    },
    panel: {
      version: String(version || ''),
      serverTime: new Date(now).toISOString(),
      uptimeSeconds: asNonNegativeInteger(uptimeSeconds),
    },
    audit: {
      total: asNonNegativeInteger(audit.total),
      successCount: asNonNegativeInteger(audit.successCount),
      failedCount: asNonNegativeInteger(audit.failedCount),
    },
  };
}

module.exports = { buildAdminOverview };
