'use strict';

/** Canonical MonitoringSample boundary shared by SSH, Prometheus and Agents. */

function finite(value, { min = -Infinity, max = Infinity, integer = false } = {}) {
  if (value === null || value === undefined || value === '') return null;
  const number = Number(value);
  if (!Number.isFinite(number) || number < min || number > max || (integer && !Number.isInteger(number))) return null;
  return number;
}

function text(value, max = 512) {
  const result = String(value ?? '').trim();
  return result ? result.slice(0, max) : null;
}

function timestamp(value, now = () => new Date().toISOString()) {
  const date = new Date(value || now());
  return Number.isNaN(date.getTime()) ? now() : date.toISOString();
}

function normalizeDisk(input = {}) {
  const total = finite(input.totalBytes ?? input.total, { min: 0, integer: true });
  const used = finite(input.usedBytes ?? input.used, { min: 0, integer: true });
  const free = finite(input.freeBytes ?? input.free, { min: 0, integer: true });
  const usage = finite(input.usagePercent ?? input.usage, { min: 0, max: 100 });
  return {
    name: text(input.name ?? input.mountPoint ?? input.mount ?? input.drive),
    filesystem: text(input.filesystem ?? input.fs),
    mount: text(input.mount ?? input.mountPoint ?? input.drive ?? input.name),
    total, used, free, usage,
    readBytesPerSec: finite(input.readBytesPerSec), writeBytesPerSec: finite(input.writeBytesPerSec),
    readOps: finite(input.readOps, { min: 0 }), writeOps: finite(input.writeOps, { min: 0 }),
    totalBytes: total, usedBytes: used, freeBytes: free, usagePercent: usage,
    mountPoint: text(input.mount ?? input.mountPoint ?? input.drive ?? input.name),
  };
}

function normalizeNetwork(input = {}) {
  const rx = finite(input.rxBytes ?? input.networkRxBytes);
  const tx = finite(input.txBytes ?? input.networkTxBytes);
  return {
    interface: text(input.interface ?? input.name, 128),
    addresses: Array.isArray(input.addresses) ? input.addresses.map(value => text(value, 128)).filter(Boolean).slice(0, 32) : [],
    rxBytes: rx, txBytes: tx,
    rxBytesPerSec: finite(input.rxBytesPerSec ?? input.networkRxBytesPerSec),
    txBytesPerSec: finite(input.txBytesPerSec ?? input.networkTxBytesPerSec),
    packetsRx: finite(input.packetsRx, { min: 0 }), packetsTx: finite(input.packetsTx, { min: 0 }),
    errors: finite(input.errors, { min: 0 }), drops: finite(input.drops, { min: 0 }),
    networkRxBytes: rx, networkTxBytes: tx,
  };
}

function normalizeProcess(input = {}) {
  return {
    pid: finite(input.pid ?? input.Id, { min: 0, integer: true }),
    name: text(input.name ?? input.ProcessName, 160), user: text(input.user, 120),
    cpu: finite(input.cpu ?? input.cpuPercent ?? input.CPU, { min: 0 }),
    memory: finite(input.memory ?? input.memoryPercent, { min: 0 }),
    memoryBytes: finite(input.memoryBytes ?? input.WorkingSet64, { min: 0, integer: true }),
    cpuPercent: finite(input.cpuPercent ?? input.cpu, { min: 0 }), memoryPercent: finite(input.memoryPercent ?? input.memory, { min: 0 }),
  };
}

function normalizeMonitoringSample(input = {}, { hostId = input.hostId, source = input.source || input.collectorType || 'unknown', now } = {}) {
  const cpuUsage = finite(input.cpu?.usage ?? input.cpuPercent, { min: 0, max: 100 });
  const memoryTotal = finite(input.memory?.total ?? input.memoryTotalBytes, { min: 0, integer: true });
  const memoryUsed = finite(input.memory?.used ?? input.memoryUsedBytes, { min: 0, integer: true });
  const memoryUsage = finite(input.memory?.usage ?? input.memoryPercent, { min: 0, max: 100 });
  const disks = (Array.isArray(input.disks) ? input.disks : []).slice(0, 64).map(normalizeDisk);
  const networks = (Array.isArray(input.networks) ? input.networks : []).map(normalizeNetwork).filter(item => item.interface && item.interface !== 'lo');
  const processes = (Array.isArray(input.processes) || Array.isArray(input.processTop) ? (input.processes || input.processTop) : []).slice(0, 500).map(normalizeProcess);
  const load = input.load || {};
  const system = {
    hostname: text(input.system?.hostname ?? input.hostname), os: text(input.system?.os ?? input.os),
    osVersion: text(input.system?.osVersion ?? input.osVersion), kernel: text(input.system?.kernel ?? input.kernel),
    architecture: text(input.system?.architecture ?? input.architecture), uptime: finite(input.system?.uptime ?? input.uptimeSeconds, { min: 0, integer: true }),
    bootTime: timestamp(input.system?.bootTime ?? input.bootTime, now), processCount: finite(input.system?.processCount ?? input.processCount, { min: 0, integer: true }),
    tcpConnections: finite(input.system?.tcpConnections ?? input.tcpConnections, { min: 0, integer: true }),
  };
  return {
    hostId: text(hostId, 128), source: text(source, 64) || 'unknown', timestamp: timestamp(input.timestamp ?? input.collectedAt, now),
    system,
    cpu: { usage: cpuUsage, user: finite(input.cpu?.user ?? input.cpuUser), system: finite(input.cpu?.system ?? input.cpuSystem), idle: finite(input.cpu?.idle ?? input.cpuIdle), iowait: finite(input.cpu?.iowait ?? input.cpuIowait), logicalCores: finite(input.cpu?.logicalCores ?? input.logicalCores, { min: 0, integer: true }), perCore: Array.isArray(input.cpu?.perCore ?? input.perCore) ? (input.cpu?.perCore ?? input.perCore).map(value => finite(value, { min: 0, max: 100 })).filter(value => value !== null) : [] },
    memory: { total: memoryTotal, used: memoryUsed, available: finite(input.memory?.available ?? input.memoryAvailableBytes, { min: 0, integer: true }), usage: memoryUsage, cache: finite(input.memory?.cache, { min: 0, integer: true }), buffers: finite(input.memory?.buffers, { min: 0, integer: true }), swapTotal: finite(input.memory?.swapTotal ?? input.swapTotalBytes, { min: 0, integer: true }), swapUsed: finite(input.memory?.swapUsed ?? input.swapUsedBytes, { min: 0, integer: true }), swapUsage: finite(input.memory?.swapUsage, { min: 0, max: 100 }) },
    disks, networks,
    load: { load1: finite(load.load1 ?? input.load1, { min: 0 }), load5: finite(load.load5 ?? input.load5, { min: 0 }), load15: finite(load.load15 ?? input.load15, { min: 0 }) },
    processes,
    // Compatibility aliases keep existing V1.x consumers on the same sample.
    collectedAt: timestamp(input.timestamp ?? input.collectedAt, now), collectorType: text(source, 64) || 'unknown', cpuPercent: cpuUsage,
    memoryUsedBytes: memoryUsed, memoryTotalBytes: memoryTotal, memoryPercent: memoryUsage,
    load1: finite(load.load1 ?? input.load1, { min: 0 }), load5: finite(load.load5 ?? input.load5, { min: 0 }), load15: finite(load.load15 ?? input.load15, { min: 0 }),
    networkRxBytesPerSec: networks.reduce((sum, item) => sum + (item.rxBytesPerSec || 0), 0) || finite(input.networkRxBytesPerSec),
    networkTxBytesPerSec: networks.reduce((sum, item) => sum + (item.txBytesPerSec || 0), 0) || finite(input.networkTxBytesPerSec),
    processCount: system.processCount, uptimeSeconds: system.uptime,
  };
}

module.exports = { normalizeMonitoringSample, normalizeDisk, normalizeNetwork, normalizeProcess };
