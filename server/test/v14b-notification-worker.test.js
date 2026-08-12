'use strict';

/** V1.4B notification worker retry and singleton lifecycle contract. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { NotificationWorker } = require('../services/notification-worker');

test('notification worker is single-instance and records a bounded retry after failure', async () => {
  const finished = []; let intervalCount = 0; let claimed = false;
  const worker = new NotificationWorker({ alerts: { recoverStaleDeliveries: async () => {}, claimDelivery: async () => { if (claimed) return null; claimed = true; return { id: 'delivery-a', channelId: 'channel-a', attemptCount: 1 }; }, deliveryPayload: async () => ({ event: 'alert.firing' }), finishDelivery: async (id, result) => finished.push([id, result]) }, channels: { getChannelSecret: async () => ({ id: 'channel-a', enabled: true, url: 'https://hooks.example.test', encryptedSecret: null }) }, deliver: async () => { throw Object.assign(new Error('timeout'), { code: 'WEBHOOK_TIMEOUT' }); }, setInterval: () => ++intervalCount, clearInterval: () => {}, now: () => '2026-08-12T00:00:00.000Z' });
  await worker.start(); await worker.start(); assert.equal(intervalCount, 1); await worker.runOnce(); assert.equal(finished[0][1].status, 'pending'); assert.equal(finished[0][1].errorCode, 'WEBHOOK_TIMEOUT'); worker.stop();
});
