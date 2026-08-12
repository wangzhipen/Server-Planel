'use strict';

const MONITOR_COMMAND = `
printf '%s\\n' '__CPU__'; top -bn1 | grep -E 'Cpu\\(s\\)|%Cpu' | head -1
printf '%s\\n' '__MEM__'; free -m | grep -E '^Mem:'
printf '%s\\n' '__DISK__'; df -P -k -x tmpfs -x devtmpfs 2>/dev/null | tail -n +2
printf '%s\\n' '__UPTIME__'; uptime -p 2>/dev/null || uptime
printf '%s\\n' '__UPTIME_SECONDS__'; cut -d' ' -f1 /proc/uptime 2>/dev/null || true
printf '%s\\n' '__PROCESSES__'; ps aux | wc -l
printf '%s\\n' '__LOAD__'; cat /proc/loadavg 2>/dev/null || printf '0 0 0\\n'
printf '%s\\n' '__NETWORK__'; cat /proc/net/dev 2>/dev/null || true
`;

const WINDOWS_MONITOR_COMMAND = `
Write-Output '__PLATFORM__:windows'
Write-Output '__CPU__'; try { (Get-CimInstance Win32_Processor | Measure-Object -Property LoadPercentage -Average).Average } catch { }
Write-Output '__MEM__'; try { $m=Get-CimInstance Win32_OperatingSystem; Write-Output ("{0} {1}" -f $m.TotalVisibleMemorySize,$m.FreePhysicalMemory) } catch { }
Write-Output '__DISK__'; try { Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | ForEach-Object { Write-Output ("{0}|{1}|{2}|{3}" -f $_.DeviceID,$_.FileSystem,$_.Size,$_.FreeSpace) } } catch { }
Write-Output '__UPTIME__'; try { $os=Get-CimInstance Win32_OperatingSystem; Write-Output ((Get-Date)-$os.LastBootUpTime).TotalSeconds } catch { }
Write-Output '__PROCESSES__'; try { (Get-Process).Count } catch { }
Write-Output '__LOAD__'; Write-Output ''
Write-Output '__NETWORK__'; try { Get-NetAdapterStatistics | Where-Object Name -NotLike 'Loopback*' | ForEach-Object { Write-Output ("{0} {1}" -f $_.ReceivedBytes,$_.SentBytes) } } catch { }
`;

function section(output, marker) {
  const lines = String(output || '').replace(/\r/g, '').split('\n');
  const start = lines.indexOf(marker);
  if (start < 0) return [];
  const result = [];
  for (let i = start + 1; i < lines.length && !lines[i].startsWith('__'); i += 1) if (lines[i].trim()) result.push(lines[i].trim());
  return result;
}

function parseLinuxMonitorOutput(output) {
  const cpuLine = section(output, '__CPU__')[0] || '';
  const cpuMatch = cpuLine.match(/([\d.]+)\s*%?\s*(?:us|usr).*?([\d.]+)\s*%?\s*(?:sy|sys).*?([\d.]+)\s*%?\s*(?:id|idle)/i);
  const cpuPercent = cpuMatch ? (100 - Number(cpuMatch[3])).toFixed(1) : null;
  const memory = (section(output, '__MEM__')[0] || '').split(/\s+/);
  const memoryTotal = Number(memory[1]);
  const memoryUsed = Number(memory[2]);
  const memoryPercent = Number.isFinite(memoryTotal) && memoryTotal > 0 ? ((memoryUsed / memoryTotal) * 100).toFixed(1) : null;
  const diskLines = section(output, '__DISK__');
  const disks = diskLines.map(line => {
    const fields = line.split(/\s+/);
    const percent = Number((fields[4] || '').replace('%', ''));
    const totalKb = Number(fields[1]); const usedKb = Number(fields[2]); const freeKb = Number(fields[3]);
    if (fields.length < 6 || !Number.isFinite(percent) || !Number.isFinite(totalKb) || !Number.isFinite(usedKb) || !Number.isFinite(freeKb)) return null;
    return { filesystem: fields[0], totalBytes: totalKb * 1024, usedBytes: usedKb * 1024, freeBytes: freeKb * 1024, usagePercent: percent, mountPoint: fields.slice(5).join(' ') };
  }).filter(Boolean);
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
    diskPercent: disks.find(disk => disk.mountPoint === '/')?.usagePercent ?? disks[0]?.usagePercent ?? null,
    disks,
    uptime: section(output, '__UPTIME__')[0] || '-',
    uptimeSeconds: Number.isFinite(Number(section(output, '__UPTIME_SECONDS__')[0])) ? Math.max(0, Math.floor(Number(section(output, '__UPTIME_SECONDS__')[0]))) : null,
    processes: section(output, '__PROCESSES__')[0] || '-',
    load1: load[0] || null,
    load5: load[1] || null,
    load15: load[2] || null,
    networkRxBytes: networkSeen ? networkRxBytes : null,
    networkTxBytes: networkSeen ? networkTxBytes : null,
  };
}

function parseWindowsMonitorOutput(output) {
  const cpu = Number(section(output, '__CPU__')[0]);
  const memory = (section(output, '__MEM__')[0] || '').split(/\s+/).map(Number);
  const uptimeSeconds = Number(section(output, '__UPTIME__')[0]);
  const totalMemory = memory[0] / 1024;
  const freeMemory = memory[1] / 1024;
  const diskLines = section(output, '__DISK__');
  const disks = diskLines.map(line => {
    const [mountPoint, filesystem, totalRaw, freeRaw] = line.split('|'); const totalBytes = Number(totalRaw); const freeBytes = Number(freeRaw);
    if (!mountPoint || !Number.isFinite(totalBytes) || !Number.isFinite(freeBytes) || totalBytes < 0 || freeBytes < 0) return null;
    const usedBytes = totalBytes - freeBytes;
    return { mountPoint, filesystem: filesystem || null, totalBytes, usedBytes, freeBytes, usagePercent: totalBytes > 0 ? Number(((usedBytes / totalBytes) * 100).toFixed(1)) : null };
  }).filter(Boolean);
  if (!disks.length && diskLines[0]) {
    const [totalBytes, freeBytes] = diskLines[0].split(/\s+/).map(Number);
    if (Number.isFinite(totalBytes) && Number.isFinite(freeBytes) && totalBytes >= 0 && freeBytes >= 0) disks.push({ mountPoint: 'C:', filesystem: null, totalBytes, usedBytes: totalBytes - freeBytes, freeBytes, usagePercent: totalBytes > 0 ? Number((((totalBytes - freeBytes) / totalBytes) * 100).toFixed(1)) : null });
  }
  let rx = 0; let tx = 0; let networkSeen = false;
  section(output, '__NETWORK__').forEach(line => {
    const values = line.split(/\s+/).map(Number);
    if (values.length >= 2 && values.every(Number.isFinite)) { networkSeen = true; rx += values[0]; tx += values[1]; }
  });
  return {
    cpuPercent: Number.isFinite(cpu) ? cpu.toFixed(1) : null,
    memoryPercent: Number.isFinite(totalMemory) && totalMemory > 0 ? ((1 - freeMemory / totalMemory) * 100).toFixed(1) : null,
    memoryUsedMb: Number.isFinite(totalMemory - freeMemory) ? totalMemory - freeMemory : null,
    memoryTotalMb: Number.isFinite(totalMemory) ? totalMemory : null,
    diskPercent: disks.find(disk => disk.mountPoint === 'C:')?.usagePercent ?? disks[0]?.usagePercent ?? null,
    disks,
    uptime: Number.isFinite(uptimeSeconds) ? `up ${Math.floor(uptimeSeconds)} seconds` : '-',
    uptimeSeconds: Number.isFinite(uptimeSeconds) && uptimeSeconds >= 0 ? Math.floor(uptimeSeconds) : null,
    processes: section(output, '__PROCESSES__')[0] || '-',
    load1: null, load5: null, load15: null,
    networkRxBytes: networkSeen ? rx : null,
    networkTxBytes: networkSeen ? tx : null,
  };
}

function parseMonitorOutput(output) {
  return String(output || '').includes('__PLATFORM__:windows') ? parseWindowsMonitorOutput(output) : parseLinuxMonitorOutput(output);
}

function monitorCommandForPlatform(platform) {
  return String(platform || '').toLowerCase() === 'windows' ? WINDOWS_MONITOR_COMMAND : MONITOR_COMMAND;
}

module.exports = { MONITOR_COMMAND, WINDOWS_MONITOR_COMMAND, monitorCommandForPlatform, parseMonitorOutput, parseWindowsMonitorOutput };
