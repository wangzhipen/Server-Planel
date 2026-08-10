'use strict';

const MONITOR_COMMAND = `
printf '%s\\n' '__CPU__'; top -bn1 | grep -E 'Cpu\\(s\\)|%Cpu' | head -1
printf '%s\\n' '__MEM__'; free -m | grep -E '^Mem:'
printf '%s\\n' '__DISK__'; df -P -k / | tail -1
printf '%s\\n' '__UPTIME__'; uptime -p 2>/dev/null || uptime
printf '%s\\n' '__PROCESSES__'; ps aux | wc -l
printf '%s\\n' '__LOAD__'; cat /proc/loadavg 2>/dev/null || printf '0 0 0\\n'
printf '%s\\n' '__NETWORK__'; cat /proc/net/dev 2>/dev/null || true
`;

function section(output, marker) {
  const lines = String(output || '').replace(/\r/g, '').split('\n');
  const start = lines.indexOf(marker);
  if (start < 0) return [];
  const result = [];
  for (let i = start + 1; i < lines.length && !lines[i].startsWith('__'); i += 1) if (lines[i].trim()) result.push(lines[i].trim());
  return result;
}

function parseMonitorOutput(output) {
  const cpuLine = section(output, '__CPU__')[0] || '';
  const cpuMatch = cpuLine.match(/([\d.]+)\s*%?\s*(?:us|usr).*?([\d.]+)\s*%?\s*(?:sy|sys).*?([\d.]+)\s*%?\s*(?:id|idle)/i);
  const cpuPercent = cpuMatch ? (100 - Number(cpuMatch[3])).toFixed(1) : null;
  const memory = (section(output, '__MEM__')[0] || '').split(/\s+/);
  const memoryTotal = Number(memory[1]);
  const memoryUsed = Number(memory[2]);
  const memoryPercent = Number.isFinite(memoryTotal) && memoryTotal > 0 ? ((memoryUsed / memoryTotal) * 100).toFixed(1) : null;
  const diskMatch = (section(output, '__DISK__')[0] || '').match(/(\d+)%/);
  const load = (section(output, '__LOAD__')[0] || '').split(/\s+/);
  let networkRxBytes = 0; let networkTxBytes = 0; let networkSeen = false;
  section(output, '__NETWORK__').forEach(line => {
    const separator = line.indexOf(':');
    if (separator < 0 || line.slice(0, separator).trim() === 'lo') return;
    const fields = line.slice(separator + 1).trim().split(/\s+/).map(Number);
    if (fields.length < 9 || !Number.isFinite(fields[0]) || !Number.isFinite(fields[8])) return;
    networkSeen = true;
    networkRxBytes += fields[0]; networkTxBytes += fields[8];
  });
  return {
    cpuPercent,
    memoryPercent,
    memoryUsedMb: Number.isFinite(memoryUsed) ? memoryUsed : null,
    memoryTotalMb: Number.isFinite(memoryTotal) ? memoryTotal : null,
    diskPercent: diskMatch ? Number(diskMatch[1]) : null,
    uptime: section(output, '__UPTIME__')[0] || '-',
    processes: section(output, '__PROCESSES__')[0] || '-',
    load1: load[0] || null,
    load5: load[1] || null,
    load15: load[2] || null,
    networkRxBytes: networkSeen ? networkRxBytes : null,
    networkTxBytes: networkSeen ? networkTxBytes : null,
  };
}

module.exports = { MONITOR_COMMAND, parseMonitorOutput };
