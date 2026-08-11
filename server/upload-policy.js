'use strict';

const path = require('path');

function safeUploadFileName(value) {
  const original = String(value || '');
  if (!original || original.length > 255 || /[\0-\x1f\x7f]/.test(original)) throw new Error('上传文件名无效');
  const base = path.basename(original.replace(/\\/g, '/'));
  const safe = base.replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_').replace(/^\.+$/, 'file');
  if (!safe || safe.length > 180) throw new Error('上传文件名过长或无效');
  return safe;
}

function validateUploadContentType(value) {
  const type = String(value || 'application/octet-stream').toLowerCase();
  if (type.length > 160 || /[\r\n]/.test(type)) throw new Error('上传内容类型无效');
  return type;
}

module.exports = { safeUploadFileName, validateUploadContentType };
