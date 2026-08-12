'use strict';

/** Single-instance durable webhook delivery worker with bounded retries. */
const RETRY_DELAYS_MS = [0, 60 * 1000, 5 * 60 * 1000];
class NotificationWorker {
  constructor({ alerts, channels, deliver, setInterval: createInterval = setInterval, clearInterval: clear = clearInterval, now = () => new Date().toISOString() }) { this.alerts = alerts; this.channels = channels; this.deliver = deliver; this.createInterval = createInterval; this.clearInterval = clear; this.now = now; this.timer = null; this.active = null; }
  isRunning() { return this.timer !== null; }
  async start() { if (this.isRunning()) return false; await this.alerts.recoverStaleDeliveries(new Date(Date.parse(this.now()) - 5 * 60 * 1000).toISOString()); this.timer = this.createInterval(() => this.runOnce().catch(error => console.error('[NOTIFICATION_WORKER_FAILED]', JSON.stringify({ code: error?.code || 'NOTIFICATION_WORKER_FAILED' }))), 1000); this.timer.unref?.(); return true; }
  stop() { if (!this.isRunning()) return false; this.clearInterval(this.timer); this.timer = null; return true; }
  async waitForIdle() { if (this.active) await this.active; }
  async runOnce() { if (this.active) return false; const task = this.runDelivery(); this.active = task; try { await task; return true; } finally { if (this.active === task) this.active = null; } }
  async runDelivery() {
    const delivery = await this.alerts.claimDelivery(this.now()); if (!delivery) return;
    const channel = delivery.channelId ? await this.channels.getChannelSecret(delivery.channelId) : null;
    if (!channel || !channel.enabled) { await this.alerts.finishDelivery(delivery.id, { status: 'dead', errorCode: 'CHANNEL_UNAVAILABLE' }); return; }
    try { const response = await this.deliver({ url: channel.url, encryptedSecret: channel.encryptedSecret, payload: await this.alerts.deliveryPayload(delivery.id) }); if (response.statusCode >= 200 && response.statusCode < 300) await this.alerts.finishDelivery(delivery.id, { status: 'success', responseStatus: response.statusCode }); else throw Object.assign(new Error('Webhook returned an unsuccessful response'), { code: `HTTP_${response.statusCode}`, responseStatus: response.statusCode }); }
    catch (error) { const attempts = delivery.attemptCount; const retryDelay = RETRY_DELAYS_MS[attempts] || 0; await this.alerts.finishDelivery(delivery.id, retryDelay ? { status: 'pending', nextAttemptAt: new Date(Date.parse(this.now()) + retryDelay).toISOString(), responseStatus: error.responseStatus, errorCode: error.code || 'WEBHOOK_FAILED' } : { status: 'dead', responseStatus: error.responseStatus, errorCode: error.code || 'WEBHOOK_FAILED' }); }
  }
}
module.exports = { NotificationWorker, RETRY_DELAYS_MS };
