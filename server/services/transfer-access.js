'use strict';

/** Shared ownership guard for user-created transfer tasks. */
function assertTransferTaskOwner(identity, task) {
  if (!task) return task;
  if (identity?.role === 'admin') return task;
  const owner = String(task.createdByUserId || '');
  const identities = new Set([identity?.id, identity?.username].map(value => String(value || '')).filter(Boolean));
  if (!owner || !identities.has(owner)) {
    const error = new Error('当前账号无权操作该传输任务');
    error.code = 'HOST_ACCESS_DENIED'; error.status = 403;
    throw error;
  }
  return task;
}

module.exports = { assertTransferTaskOwner };
