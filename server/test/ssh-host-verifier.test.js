const test = require('node:test');
const assert = require('node:assert/strict');
const crypto = require('crypto');

const { createHostVerifier, fingerprintForKey } = require('../ssh-host-verifier');

test('SSH host verifier accepts the configured fingerprint and rejects mismatches', () => {
  const key = Buffer.from('known-host-key');
  const expected = fingerprintForKey(key);
  const previous = process.env.SSH_HOST_KEY_FINGERPRINTS;
  const required = process.env.REQUIRE_SSH_HOST_KEY;
  process.env.SSH_HOST_KEY_FINGERPRINTS = `example.com:22=${expected}`;
  process.env.REQUIRE_SSH_HOST_KEY = 'true';
  try {
    const verifier = createHostVerifier('example.com', 22);
    assert.equal(verifier(key), true);
    assert.equal(verifier(crypto.randomBytes(32)), false);
  } finally {
    if (previous === undefined) delete process.env.SSH_HOST_KEY_FINGERPRINTS; else process.env.SSH_HOST_KEY_FINGERPRINTS = previous;
    if (required === undefined) delete process.env.REQUIRE_SSH_HOST_KEY; else process.env.REQUIRE_SSH_HOST_KEY = required;
  }
});
