'use strict';

function normalizeTargetDir(value, message = '安装目录包含非法字符') {
  let targetDir = String(value || '').trim();
  if (!targetDir.startsWith('/')) throw new Error(message);
  if (targetDir.length > 180 || !/^\/[\p{L}\p{N}._/@+-]+$/u.test(targetDir) || /(^|\/)\.\.?(\/|$)/.test(targetDir)) {
    throw new Error(message);
  }
  return targetDir.replace(/\/+$/, '') || '/';
}

module.exports = { normalizeTargetDir };
