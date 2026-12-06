// Types and helpers shared by the client lab page and its parts.

export type Engine = { found: boolean; path?: string; version?: string; whpx: boolean; accel: string; cpus: number; memoryMb: number; freeMb: number; diskFreeMb: number; installerMb: number };
export type LabImage = { id: string; name: string; version: string; family: string; sizeMb: number; minDiskGb: number; login: string; homepage: string; file: string; cached: boolean; bytes?: number; busy: boolean; found?: string };
export type LabJob = { id: string; kind: string; target: string; state: "running" | "done" | "failed" | "cancelled"; progress: number; message: string; error?: string; started: string; cancellable?: boolean };
export type LabMachine = {
  id: string; name: string; imageId: string; image: string; cpus: number; memoryMb: number; diskGb: number; diskMb: number; username: string; password: boolean; agent: boolean;
  panelName?: string; status: "running" | "stopped" | "paused"; busy: boolean; sshPort?: number; accel?: string; startedAt?: string; createdAt: string;
  want?: string; event?: string; eventDetail?: string; eventAt?: string; forwards?: LabForward[]; autoSnapshots?: boolean; restartNeeded?: boolean; autostart?: boolean; stats?: LabSample; labIp?: string; labNetPending?: boolean;
  group?: string; note?: string; history?: LabHistory[];
  snapshotEvery?: "" | "daily" | "weekly"; snapshotKeep?: number; template?: string; script?: string; disks?: LabDataDisk[]; autostartOrder?: number;
  idleMinutes?: number; idleAction?: "pause" | "shutdown";
};
export type LabScenario = { id: string; nameZh: string; nameEn: string; summaryZh: string; summaryEn: string; machines: number; cpus: number; memoryMb: number; diskGb: number; minMemoryMb: number; prefix: string; minutes: number };
export type LabScenarioRun = { id: string; scenario: string; prefix: string; machines?: string[]; names: string[]; addresses: string[]; vip?: string; clusterId?: string; domain?: string; forward?: number; panelName?: string; state: "running" | "done" | "failed"; step?: string; error?: string; jobId?: string; createdAt: string; finished?: string };
export type LabDataDisk = { id: number; sizeGb: number; mount?: string; createdAt: string; usedMb: number; device: string };
export type LabTemplate = { id: string; name: string; note?: string; imageId: string; image: string; username: string; cpus: number; memoryMb: number; diskGb: number; standalone?: boolean; source: string; createdAt: string; sizeMb: number; users: string[] };
export type LabTrashItem = { id: string; name: string; image: string; group?: string; note?: string; sizeMb: number; deletedAt: string; purgeAt: string };
export type LabFileEntry = { name: string; dir: boolean; link?: boolean; size: number; modified: string };
export type LabHistory = { at: string; kind: string; detail?: string; failed?: boolean };
export type LabSample = { at: string; cpu: number; memUsedMb?: number; memTotalMb?: number; hostMb?: number; diskUsedMb?: number; diskTotalMb?: number; rxBps: number; txBps: number; hasNet?: boolean };
export type LabSnapshot = { name: string; at: string; auto: boolean; note?: string };
export type LabForward = { proto: "tcp" | "udp"; hostPort: number; guestPort: number; lan?: boolean; note?: string };
export type LabDrive = { root: string; label?: string; freeMb: number; totalMb: number };
export type LabReadiness = { virtFirmware: boolean; platformPending: boolean; defenderExcluded: boolean; autostart: boolean; laptop: boolean; lidSleeps: boolean; storage: string; platformFeature?: string; hypervisorRunning?: boolean; platformState?: "on" | "restart" | "firmware" | "launchOff" | "off" | "unknown"; conflicts?: string[]; proxyTun?: string };
export type LabWarning = { kind: "disk-critical" | "disk-low" | "disk-overcommit" | "memory-low"; level: "critical" | "warning"; freeMb: number; needMb?: number };
export type LabState = { engine: Engine; images: LabImage[]; machines: LabMachine[]; jobs: LabJob[]; root: string; dataRoot: string; keyPath: string; clientAutostart: boolean; drives: LabDrive[]; warnings?: LabWarning[]; readiness?: LabReadiness; lanAddresses?: string[]; templates?: LabTemplate[]; trash?: LabTrashItem[]; autostartDelay?: number; scenarios?: LabScenario[]; scenarioRuns?: LabScenarioRun[]; qemu: { version: string; sizeMb: number; local?: boolean; installerVersion?: string; installerMb?: number } };

export const base = "/__local/vmlab/";

export async function lab<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(base + path, { ...init, headers: init?.body ? { "Content-Type": "application/json" } : undefined });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(typeof body.error === "string" ? body.error : `HTTP ${response.status}`);
  return body as T;
}

// The lab's errors are written in English; in Chinese the common ones read
// in Chinese with what to do next. Others keep their text.
const labErrors: { match: RegExp; zh: string; en: string }[] = [
  { match: /^install QEMU first|^QEMU is not installed/, zh: "还没有安装 QEMU：在「准备工作」里点「安装 QEMU」。", en: "$&" },
  { match: /^security software blocked or removed (\S+)/, zh: "$1 被杀毒软件拦截或删除了：在「准备工作」里添加 Defender 排除，或在你的杀毒软件里放行实验室的 QEMU 文件夹，然后重试。", en: "$&" },
  { match: /^(\S+): the disk was damaged/, zh: "$1 在上次没有正常关机时损坏了：从快照恢复，或用 qemu-img check -r all 修复。", en: "$&" },
  { match: /^(\S+): the disk check did not complete/, zh: "$1 的硬盘检查没有完成：确认没有其他程序打开这块硬盘，然后重试。", en: "$&" },
  // First boot (V-04): the reasons the client reads from the machine's own log.
  { match: /^(?:\S+ is running but not ready: )?the panel refused the Agent's registration[\s\S]*/, zh: "面板拒绝了 Agent 注册（令牌过期或已被用过）：点「重新接入面板」再试。", en: "$&" },
  { match: /^(?:\S+ is running but not ready: )?the Agent download was damaged[\s\S]*/, zh: "Agent 下载不完整：点「重新接入面板」再试。", en: "$&" },
  { match: /^(?:\S+ is running but not ready: )?the machine could not reach the panel or a download source[\s\S]*/, zh: "虚拟机连不上面板或下载源：检查面板地址和这台电脑的网络。", en: "$&" },
  { match: /^(?:\S+ is running but not ready: )?the machine could not reach the package mirror[\s\S]*/, zh: "虚拟机连不上软件源：检查这台电脑的网络或代理。", en: "$&" },
  { match: /^QEMU is needed/, zh: "需要先安装 QEMU。", en: "$&" },
  { match: /^qemu-img cannot read that file as a disk/, zh: "这个文件不是能识别的虚拟硬盘，或者没有下载完整。", en: "$&" },
  { match: /^disks in (\S+) format are not supported/, zh: "不支持 $1 格式的硬盘，请使用 vmdk、vhd、vhdx、vdi、qcow2 或 raw。", en: "$&" },
  { match: /^the disk refers to other files/, zh: "这块硬盘依赖其他文件（快照链），请先在原软件里合并成一个硬盘。", en: "$&" },
  { match: /^the vmdk is split into several files/, zh: "这个 vmdk 被拆成了多个文件，请先在 VMware 里合并成单个文件。", en: "$&" },
  { match: /^the OVA holds no vmdk disk/, zh: "这个 OVA 里没有 vmdk 硬盘。", en: "$&" },
  { match: /^the file is not a valid OVA/, zh: "这个文件不是有效的 OVA。", en: "$&" },
  { match: /^that file does not exist/, zh: "找不到这个文件，请检查路径。", en: "$&" },
  { match: /^choose which kind of system is on the disk/, zh: "请选择硬盘上装的是哪类系统。", en: "$&" },
  { match: /^export as lab, qcow2 or vmdk/, zh: "导出格式只能是实验室导出包、qcow2 或 vmdk。", en: "$&" },
  { match: /^(.*) A system without cloud-init does not take the lab's login key/, zh: "虚拟机已开机，但系统里没有 cloud-init，实验室的登录密钥没有生效：请用串口控制台和硬盘里原来的账号登录。", en: "$&" },
  { match: /^Windows' OpenSSH client/, zh: "这台电脑没有 Windows 自带的 OpenSSH 客户端：在 设置 → 应用 → 可选功能 里添加「OpenSSH 客户端」。", en: "$&" },
  { match: /^it was not allowed at the Windows administrator prompt/, zh: "Windows 管理员确认被取消了，没有做任何更改；需要时再点一次并选择「是」。", en: "$&" },
  { match: /^this computer has (\d+) MB of memory free and (.+) needs (\d+) MB/, zh: "这台电脑只剩 $1 MB 可用内存，$2 需要 $3 MB：先关闭一些程序或其他虚拟机。", en: "$&" },
  { match: /^the disk holding the lab has only (\d+) MB free/, zh: "存放实验室的磁盘只剩 $1 MB：先清理空间，或在「存放位置」里换到空间更大的盘。", en: "$&" },
  { match: /^(.+) has (\d+) MB free; the lab needs (\d+) MB/, zh: "$1 只剩 $2 MB，实验室需要 $3 MB 再加 1 GB 余量：换一个空间更大的盘。", en: "$&" },
  { match: /^another program on this computer already uses port (\d+)/, zh: "这台电脑上已有程序在用端口 $1：换一个端口。", en: "$&" },
  { match: /^a machine with this name already exists/, zh: "已经有同名的虚拟机了：换一个名称。", en: "$&" },
  { match: /^the name must start with a letter/, zh: "名称以字母开头，只用 2–31 个小写字母、数字或 -。", en: "$&" },
  { match: /^a password must have at least 8 characters/, zh: "密码至少 8 个字符。", en: "$&" },
  { match: /^the password must be one line/, zh: "密码只能是一行，最多 128 个字符。", en: "$&" },
  { match: /^start the machine first: the password is set inside it/, zh: "先启动虚拟机：密码是在虚拟机里面修改的。", en: "$&" },
  { match: /^start the machine first|^the machine is not running/, zh: "先启动这台虚拟机。", en: "$&" },
  { match: /^the machine is busy|^(.+) is busy: /, zh: "这台虚拟机正在执行其他操作，等它完成后再试。", en: "$&" },
  { match: /^a disk can only grow/, zh: "磁盘只能扩大，不能缩小：缩小会丢掉系统里超出新大小的数据。", en: "$&" },
  { match: /^a disk can be at most 2048 GB/, zh: "磁盘最大 2048 GB。", en: "$&" },
  { match: /^CPUs must be between 1 and (\d+)/, zh: "CPU 数量在 1 到 $1 之间（这台电脑的逻辑处理器数）。", en: "$&" },
  { match: /^a machine keeps at most (\d+) snapshots/, zh: "每台虚拟机最多保留 $1 个快照：先删除一个。", en: "$&" },
  { match: /^a snapshot with that name exists/, zh: "已有同名快照：换一个名称。", en: "$&" },
  { match: /^names starting with auto- are kept/, zh: "auto- 开头的名称留给自动快照使用。", en: "$&" },
  { match: /^name the snapshot in 1 to 40 characters/, zh: "快照名称为 1–40 个字符。", en: "$&" },
  { match: /^the image is being downloaded/, zh: "镜像正在下载，等下载完成再试。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x800F0922\)/, zh: "Windows 没能开启这个功能：有更新或重启在等待，或者上次更改功能没有完成；先重启电脑、等 Windows 更新装完，再点一次。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x800F(081F|0950)\)/, zh: "Windows 找不到这个功能需要的文件：先运行 Windows 更新，或在「启用或关闭 Windows 功能」里勾选「Windows 虚拟机监控程序平台」。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x800F080C\)/, zh: "这个版本的 Windows 没有「Windows 虚拟机监控程序平台」（需要 Windows 10 1803 或更新版本）：升级 Windows 后再试。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x800F0831\)/, zh: "缺少这个功能依赖的系统更新：先运行 Windows 更新，再点一次。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x800F0902\)/, zh: "Windows 正在安装其他内容：等它完成后再点一次。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x80070005\)/, zh: "Windows 拒绝了这次更改：可能被组策略或安全软件拦截，请在安全软件里放行或联系管理员。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error 0x80070422\)/, zh: "Windows 更新或 Windows 模块安装程序服务被关闭了：在「服务」里把它们改为手动或自动，再点一次。", en: "$&" },
  { match: /^DISM could not turn it on: .*\(error (0x[0-9A-F]+)\)/, zh: "Windows 没能开启这个功能（错误 $1）：可以在「启用或关闭 Windows 功能」里手动勾选「Windows 虚拟机监控程序平台」，详细记录在实验室数据目录的 logs\\hypervisor-platform.log 里。", en: "$&" },
  { match: /^the feature is on, but Windows did not take the setting that starts the hypervisor/, zh: "功能已开启，但 Windows 没有接受启动虚拟机监控程序的设置：以管理员身份打开命令提示符，运行 bcdedit /set {current} hypervisorlaunchtype auto，然后重启电脑。", en: "$&" },
  { match: /^Windows did not show the administrator prompt/, zh: "Windows 没有弹出管理员确认：当前账户或组策略不允许提升权限，请用管理员账户操作。", en: "$&" },
  { match: /^Windows could not start it as administrator: ([\s\S]+)/, zh: "Windows 没能以管理员身份运行：$1", en: "$&" },
  { match: /^could not download (\S+) from any source \(([\s\S]*)\)$/, zh: "镜像 $1 从所有下载源都没能下载成功：可以用浏览器或下载工具自己下载这个文件，放进「下载」文件夹（实验室会自动识别），或在「系统镜像」里导入；各下载源的情况：$2", en: "$&" },
  { match: /^could not download (\S+): no source gave its checksum \(([\s\S]*)\)$/, zh: "镜像 $1 的校验值从所有下载源都没有取到，网络可能不通：检查网络或代理后重试，也可以自己下载这个文件在「系统镜像」里导入；详情：$2", en: "$&" },
  { match: /^QEMU did not start: ([\s\S]*)$/, zh: "QEMU 没有启动：$1", en: "$&" },
  { match: /^could not download QEMU: ([\s\S]*)$/, zh: "QEMU 下载失败：检查网络或代理后再点一次；也可以用浏览器打开 qemu.weilnetz.de/w64/2026/ 下载 qemu-w64-setup-20260811.exe 自己安装到 C:\\Program Files\\qemu，再点「重新检测」；详情：$1", en: "$&" },
  { match: /^the file does not match the published checksum|^the file matches no published checksum/, zh: "文件与官方发布的校验值不一致：可能没有下载完整，重新下载或换一个文件。", en: "$&" },
  { match: /^that file is not a disk image/, zh: "这个文件不是磁盘镜像，或者没有下载完整。", en: "$&" },
  { match: /^no source has a published checksum/, zh: "所有下载源都取不到官方校验值：检查网络或代理后再试。", en: "$&" },
  { match: /^wait for the running downloads and tasks to finish first|^the lab is moving to another folder/, zh: "等正在进行的下载和任务完成后再试。", en: "$&" },
  { match: /^Defender did not take the exclusion/, zh: "Defender 没有接受排除项：可能由其他安全软件或组策略管理，请在那里添加。", en: "$&" },
  { match: /^the panel Agent is not running/, zh: "面板 Agent 没有运行：点「加入面板」重新安装。", en: "$&" },
  { match: /^the machine was created but did not start: (.+)/, zh: "虚拟机已创建但没有启动：$1", en: "$&" },
  { match: /^unknown machine/, zh: "这台虚拟机已不存在，刷新页面。", en: "$&" },
  // SSH to a machine that is still booting.
  { match: /^[\s\S]*(banner exchange|kex_exchange_identification|Connection refused|Connection timed out)[\s\S]*$/, zh: "虚拟机还在启动，暂时连不上 SSH：等一分钟再试。", en: "$&" },
  // Templates, data disks, files, the recycle bin, start order.
  { match: /^a template with this name exists/, zh: "已有同名模板：换一个名称。", en: "$&" },
  { match: /^name the template in 1 to 40 characters|^the template's name is one line/, zh: "模板名称为 1–40 个字符，只能一行。", en: "$&" },
  { match: /^a note is at most 500 characters/, zh: "备注最多 500 个字符。", en: "$&" },
  { match: /^a snapshot note is at most 200 characters/, zh: "快照备注最多 200 个字符。", en: "$&" },
  { match: /^could not seal the template/, zh: "模板封装没有完成：源虚拟机里的系统可能不支持（需要 cloud-init）。", en: "$&" },
  { match: /^machines made from it read its disk: (.+); delete them/, zh: "这些虚拟机是用它建的，还在读取它的硬盘：$1。先删除它们（并从回收站清除）。", en: "$&" },
  { match: /^unknown template|^the template's disk is missing|^the template's settings are damaged/, zh: "模板不存在或已损坏，刷新页面。", en: "$&" },
  { match: /^the template it was made from is gone/, zh: "建它用的模板已经删除，无法还原。", en: "$&" },
  { match: /^not in the recycle bin/, zh: "回收站里已经没有它了，刷新页面。", en: "$&" },
  { match: /^a machine with the same id is in the lab/, zh: "实验室里已有同一台虚拟机。", en: "$&" },
  { match: /^could not move it to the recycle bin/, zh: "没能移到回收站：文件可能被其他程序占用，稍后再试。", en: "$&" },
  { match: /^a data disk is 1 to 2048 GB/, zh: "数据盘大小为 1–2048 GB。", en: "$&" },
  { match: /^a machine has at most (\d+) data disks/, zh: "每台虚拟机最多 $1 块数据盘。", en: "$&" },
  { match: /^shut the machine down first: data disks are (added|removed) while it is off/, zh: "先关机：数据盘只能在关机时添加或移除。", en: "$&" },
  { match: /^a disk only grows: choose more than (\d+) GB/, zh: "磁盘只能扩大：填大于 $1 GB、最多 2048 GB。", en: "$&" },
  { match: /^start the machine first: the disk is formatted from inside/, zh: "先开机：格式化和挂载在虚拟机里面进行。", en: "$&" },
  { match: /^mount it at a folder like \/data/, zh: "挂载到 /data 这样的文件夹。", en: "$&" },
  { match: /^(\/?\S+) belongs to the system; choose another folder/, zh: "$1 是系统目录，换一个文件夹。", en: "$&" },
  { match: /^(\S+) already has a disk mounted/, zh: "$1 已经挂载了另一块盘。", en: "$&" },
  { match: /^could not mount the disk/, zh: "挂载没有成功，详情见事件记录。", en: "$&" },
  { match: /^no such data disk/, zh: "这块数据盘已不存在，刷新页面。", en: "$&" },
  { match: /^start the machine first: files move while it runs/, zh: "先开机：文件传输需要虚拟机在运行。", en: "$&" },
  { match: /^give an absolute path inside the machine/, zh: "填虚拟机里的完整路径，如 /home/lab。", en: "$&" },
  { match: /^the file name is not valid inside the machine|^the name cannot contain/, zh: "文件名不能包含 / \\ , 或引号。", en: "$&" },
  { match: /^(.+) does not exist inside the machine/, zh: "虚拟机里没有 $1。", en: "$&" },
  { match: /^(.+) is not a file inside the machine/, zh: "$1 不是文件。", en: "$&" },
  { match: /^(.+) has (\d+) MB free; the file is (\d+) MB/, zh: "$1 只剩 $2 MB，文件有 $3 MB。", en: "$&" },
  { match: /^a file is at most (\d+) GB/, zh: "单个文件最大 $1 GB。", en: "$&" },
  { match: /^the upload did not finish/, zh: "上传没有完成，连接中断了。", en: "$&" },
  { match: /^that belongs to the system; remove it from the console/, zh: "这是系统文件或目录：确实要删除请在控制台里操作。", en: "$&" },
  { match: /^the folder is not empty/, zh: "文件夹不是空的：先清空，或在控制台里删除。", en: "$&" },
  { match: /^could not reach (\S+) over SSH/, zh: "无法通过 SSH 连接 $1：等它启动完成后再试。", en: "$&" },
  { match: /^(\S+) is ready, but its first-boot script is still running after 30 minutes/, zh: "$1 已就绪，但初始化脚本 30 分钟后仍在运行：在「日志 → 初始化脚本」里查看输出。", en: "$&" },
  { match: /^(\S+) is ready, but (.+)/, zh: "$1 已就绪，但初始化脚本失败：在「日志 → 初始化脚本」里查看输出。", en: "$&" },
  { match: /^(\S+) has no first-boot script/, zh: "$1 没有初始化脚本。", en: "$&" },
  { match: /^automatic snapshots are daily or weekly/, zh: "自动快照只能每天或每周。", en: "$&" },
  { match: /^keep 1 to (\d+) automatic snapshots/, zh: "自动快照保留 1–$1 个。", en: "$&" },
  { match: /^wait 0 to (\d+) seconds between machines/, zh: "间隔为 0–$1 秒。", en: "$&" },
  { match: /^the first-boot script is at most (\d+) KB/, zh: "初始化脚本最多 $1 KB 文本。", en: "$&" },
  { match: /^unknown machine in the order/, zh: "顺序里有已不存在的虚拟机，刷新页面。", en: "$&" },
  { match: /^this window is not connected to a panel/, zh: "这个窗口没有连接面板：从面板窗口打开实验室。", en: "$&" },
  { match: /^the panel session has ended/, zh: "面板登录已过期：重新登录面板后再试。", en: "$&" },
  { match: /^this needs a panel administrator/, zh: "需要面板管理员账号。", en: "$&" },
  { match: /^the name prefix must start with a letter/, zh: "名称前缀以小写字母开头，2–22 个小写字母、数字或 -。", en: "$&" },
  { match: /^a machine named (\S+) already exists; choose another prefix/, zh: "已有名为 $1 的虚拟机，换一个前缀。", en: "$&" },
  { match: /^the panel already has a host named (\S+); choose another prefix/, zh: "面板里已有名为 $1 的主机，换一个前缀。", en: "$&" },
  { match: /^a scenario with this prefix is being built/, zh: "这个前缀的场景正在创建。", en: "$&" },
  { match: /^this scenario needs at least (\d+) MB of memory per machine/, zh: "这个场景每台虚拟机至少需要 $1 MB 内存。", en: "$&" },
  { match: /^(\d+) machines with (\d+) MB each do not fit in this computer's memory \(at most (\d+) MB/, zh: "$1 台各 $2 MB 的虚拟机放不进这台电脑的内存（全部最多 $3 MB，需给 Windows 留 1 GB）。", en: "$&" },
  { match: /^the site's domain must look like/, zh: "网站域名格式如 site.example 或 blog.lab。", en: "$&" },
  { match: /^the scenario is still being built/, zh: "场景还在创建中。", en: "$&" },
  { match: /^the machines' Agents did not appear in the panel's hosts/, zh: "5 分钟内面板主机列表里没有出现这些虚拟机的 Agent。", en: "$&" },
  { match: /^the panel's software market has no K3s version/, zh: "面板软件市场里没有可安装的 K3s 版本。", en: "$&" },
  { match: /^installing K3s on (\S+) (failed|cancelled|interrupted): ([\s\S]*)$/, zh: "在 $1 上安装 K3s 没有成功：$3", en: "$&" },
  { match: /^installing K3s on (\S+) (failed|cancelled|interrupted)/, zh: "在 $1 上安装 K3s 没有成功：到面板任务中心查看日志。", en: "$&" },
  { match: /^only a failed scenario can be retried/, zh: "只有失败的场景可以重试。", en: "$&" },
  { match: /^not all of the scenario's machines were made/, zh: "场景的虚拟机没有全部建好：移除后重新创建。", en: "$&" },
  { match: /^some of the scenario's machines are gone/, zh: "场景的部分虚拟机已不存在：移除后重新创建。", en: "$&" },
  { match: /^turning on high availability (failed|rolledBack|cancelled): ([\s\S]*)$/, zh: "开启高可用没有成功：$2", en: "$&" },
  { match: /^high availability is on, but only (\d+) of (\d+) servers are running K3s/, zh: "高可用已开启，但只有 $1 / $2 台服务器在运行 K3s。", en: "$&" },
  { match: /^choose one of the idle times in the list/, zh: "从列表里选择空闲时间。", en: "$&" },
];

// Job progress the client reports in English, in the person's language.
const labJobs: { match: RegExp; zh: string; en: string }[] = [
  { match: /^Turning on the Windows Hypervisor Platform \((\S+); it usually takes 1 to 5 minutes\)$/, zh: "正在开启 Windows 虚拟机监控程序平台（已用 $1，通常需要 1–5 分钟）", en: "$&" },
  { match: /^Turning on the Windows Hypervisor Platform \(approve the Windows prompt\)$/, zh: "正在开启 Windows 虚拟机监控程序平台（请在 Windows 弹出的管理员确认里点「是」）", en: "$&" },
  { match: /^Turning on the Windows Hypervisor Platform$/, zh: "正在开启 Windows 虚拟机监控程序平台", en: "$&" },
  { match: /^Adding a Defender exclusion \(approve the Windows prompt\)$/, zh: "正在添加 Defender 排除项（请在 Windows 弹出的管理员确认里点「是」）", en: "$&" },
  { match: /^Reading the published checksum of (.+)$/, zh: "正在读取 $1 的官方校验值", en: "$&" },
  { match: /^Waiting for the download of (.+)$/, zh: "等待 $1 下载完成", en: "$&" },
  { match: /^Downloading (.+) from (\S+) \(direct\) \((\d+) \/ (\d+) MB\)$/, zh: "正在下载 $1：$2（绕过代理直连），$3 / $4 MB", en: "$&" },
  { match: /^Downloading (.+) from (\S+) \((\d+) \/ (\d+) MB\)$/, zh: "正在下载 $1：$2，$3 / $4 MB", en: "$&" },
  { match: /^Downloading QEMU \((\d+) \/ (\d+) MB\)$/, zh: "正在下载 QEMU：$1 / $2 MB", en: "$&" },
  { match: /^Downloading QEMU$/, zh: "正在下载 QEMU", en: "$&" },
  { match: /^Unpacking QEMU$/, zh: "正在解压 QEMU", en: "$&" },
  { match: /^Installing QEMU \(approve the Windows prompt\)$/, zh: "正在安装 QEMU（请在 Windows 弹出的管理员确认里点「是」）", en: "$&" },
  { match: /^Downloading (.+)$/, zh: "正在下载 $1", en: "$&" },
  { match: /^Checking (.+) \((\d+) \/ (\d+) MB\)$/, zh: "正在校验 $1：$2 / $3 MB", en: "$&" },
  { match: /^The checksum is not in the published lists; checking the file with qemu-img$/, zh: "官方列表里没有这个校验值，正在用 qemu-img 检查文件", en: "$&" },
  { match: /^Creating the disk$/, zh: "正在创建硬盘", en: "$&" },
  { match: /^Writing first-boot settings$/, zh: "正在写入首次启动设置", en: "$&" },
  { match: /^Starting (.+)$/, zh: "正在启动 $1", en: "$&" },
  { match: /^Machines ready: (\d+) of (\d+)$/, zh: "已就绪的虚拟机：$1 / $2", en: "$&" },
];

export function labJobText(message: string, tx: (zh: string, en: string) => string) {
  for (const { match, zh } of labJobs) {
    if (match.test(message)) return tx(message.replace(match, zh), message);
  }
  return message;
}

export function labErrorText(message: string, tx: (zh: string, en: string) => string) {
  for (const { match, zh, en } of labErrors) {
    if (match.test(message)) return tx(message.replace(match, zh).replace(/^(.*?。)[\s\S]*$/, "$1"), message.replace(match, en));
  }
  return message;
}
export function gb(mb: number) {
  return mb >= 1024 ? `${(mb / 1024).toFixed(mb >= 10240 ? 0 : 1)} GB` : `${mb} MB`;
}
