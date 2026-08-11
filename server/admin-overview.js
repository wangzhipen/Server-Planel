'use strict';

function asNonNegativeInteger(value) {
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? Math.floor(number) : 0;
}

function buildAdminOverview({ username, version, uptimeSeconds, audit = {}, readiness, passwordChangeEnabled = false, now = new Date() }) {
  const overview = {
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
  if (readiness) {
    overview.readiness = {
      status: ['ready', 'attention', 'blocked'].includes(readiness.status) ? readiness.status : 'blocked',
      blockers: asNonNegativeInteger(readiness.blockers),
      warnings: asNonNegativeInteger(readiness.warnings),
      checks: (Array.isArray(readiness.checks) ? readiness.checks : []).map(item => ({
        id: String(item.id || ''),
        label: String(item.label || ''),
        status: ['pass', 'warning', 'fail'].includes(item.status) ? item.status : 'fail',
        message: String(item.message || ''),
      })),
    };
  }
  return overview;
}

module.exports = { buildAdminOverview };
