'use strict';

const fs = require('fs');
const path = require('path');

const INTERNAL_ROOT_ENTRIES = new Set(['.chunks', '.remote-upload-temp', '.gitkeep']);

function normalizeRelativePath(value) {
  return String(value || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
}

function isInternalUploadPath(value) {
  const parts = normalizeRelativePath(value).split('/').filter(Boolean);
  return Boolean(parts.length && INTERNAL_ROOT_ENTRIES.has(parts[0]));
}

function filterVisibleUploadNames(names, directory = '') {
  const atRoot = !normalizeRelativePath(directory);
  return (Array.isArray(names) ? names : []).filter(name => {
    if (name === '.gitkeep') return false;
    return !atRoot || !INTERNAL_ROOT_ENTRIES.has(String(name));
  });
}

function describeFileEntry(name, stat) {
  return {
    name: String(name),
    size: Number(stat.size) || 0,
    isDir: Boolean(stat.isDirectory()),
    isLink: Boolean(stat.isSymbolicLink()),
    modified: stat.mtime instanceof Date && !Number.isNaN(stat.mtime.getTime()) ? stat.mtime.toISOString() : null,
    permissions: (Number(stat.mode || 0) & 0o777).toString(8).padStart(3, '0'),
    owner: `${Number(stat.uid) || 0}:${Number(stat.gid) || 0}`,
  };
}

function listUploadDirectory(fullDirectory, relativeDirectory = '', fsAdapter = fs) {
  const names = filterVisibleUploadNames(fsAdapter.readdirSync(fullDirectory), relativeDirectory);
  const files = names.map(name => {
    try { return describeFileEntry(name, fsAdapter.lstatSync(path.join(fullDirectory, name))); }
    catch { return { name, size: 0, isDir: false, isLink: false, modified: null, permissions: '---', owner: '--' }; }
  });
  files.sort((left, right) => {
    if (left.isDir !== right.isDir) return left.isDir ? -1 : 1;
    return String(right.modified || '').localeCompare(String(left.modified || ''));
  });
  return files;
}

module.exports = { INTERNAL_ROOT_ENTRIES, normalizeRelativePath, isInternalUploadPath, filterVisibleUploadNames, describeFileEntry, listUploadDirectory };
