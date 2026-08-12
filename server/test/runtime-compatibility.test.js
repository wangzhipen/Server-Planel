'use strict';

/** Deployment runtime contract for the supported Node.js and SQLite versions. */
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const test = require('node:test');

const packagePath = path.join(__dirname, '..', 'package.json');
const lockPath = path.join(__dirname, '..', 'package-lock.json');

test('server package and lockfile retain the supported Node 20 deployment compatibility contract', () => {
  const manifest = JSON.parse(fs.readFileSync(packagePath, 'utf8'));
  const lockfile = JSON.parse(fs.readFileSync(lockPath, 'utf8'));
  assert.equal(manifest.engines.node, '>=20.17.0');
  assert.equal(manifest.dependencies.sqlite3, '6.0.1');
  assert.equal(lockfile.packages[''].engines.node, '>=20.17.0');
  assert.equal(lockfile.packages['node_modules/sqlite3'].version, '6.0.1');
});
