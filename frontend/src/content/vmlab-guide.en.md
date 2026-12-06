# VM lab guide

The VM lab runs Linux virtual machines on your own Windows computer, for practising deployments, building clusters and trying software. A machine can join the panel in one step, and then the panel's monitoring, terminal, files, websites, Docker and Kubernetes pages manage it like any other server.

## Start in 30 minutes

Five steps; the first time takes about 30 minutes, most of it waiting for downloads and installs.

### 1. Check the computer (2 minutes)

- Windows 10 or 11, 64-bit; Home editions work.
- Memory: at least 8 GB for one machine; 16 GB or more for the "Kubernetes, 3 servers (HA)" scenario (2 GB for each of its 3 machines).
- Disk: 30 GB free or more. Machine disks take only the space they use.
- Virtualization turned on in the BIOS (Intel VT-x or AMD-V). Most computers have it on; Task Manager → Performance → CPU shows "Virtualization: Enabled".

### 2. Install the client and sign in to the panel (5 minutes)

1. In the panel's top-right menu choose "Download Windows client" and run ServerPanel.exe (or, where the panel offers it, "Download offline package (with QEMU)", unzipped). QEMU is installed in step 3.
2. Choose Yes to install it on this computer (no administrator rights needed; it adds Start menu and desktop shortcuts).
3. Enter the panel's address and sign in. Scenarios and joining the panel need a panel administrator account.
4. Open "VM lab" on the left.

### 3. Prepare the computer (5–10 minutes)

On the Machines tab press "Open the checklist" (also under Settings → Preparation) and work down it:

| Item | What to do | Notes |
| --- | --- | --- |
| Install QEMU | Press Install QEMU | Unpacked from the offline package or the panel's QEMU pack (about 52 MB) where there is one, with no administrator prompt; otherwise the official QEMU installer for Windows (about 197 MB), with one administrator prompt |
| Hardware acceleration | Press Turn on and restart when asked | Turns on the Windows Hypervisor Platform. The lab works without it but much more slowly; a first boot takes 5–10 minutes |
| Client starts with Windows | Turn it on | After a restart, machines set to Autostart start again |
| Defender exclusion (optional) | Press Exclude | Virus scans of machine disks slow them down |
| Keep awake (optional) | Press Keep awake | Machines stop while the computer sleeps |

### 4. Create the first machine (5 minutes)

1. Press "New machine".
2. System: choose Ubuntu Minimal 24.04 (smallest and fastest). The image downloads the first time.
3. Size: the Standard size is fine (2 vCPUs, 2 GB memory, 20 GB disk).
4. Access: keep "Install the panel Agent and join the panel" ticked. The password is random; copy it if you want to keep it.
5. Confirm → Create. After 1–3 minutes the machine shows Running.

Then:

- The Console tab logs in with SSH or the serial console inside the page, or press "Copy SSH command" to use your own terminal.
- The machine appears in the panel's host list, with monitoring, terminal, files and the rest.

### 5. Build a scenario (10–20 minutes)

1. Open the Scenarios tab and pick a scenario, for example "LNMP web server".
2. Change the name prefix or size if you like; for LNMP you can set the site's domain and a port on this computer (such as 8080).
3. Press Build. The scenario downloads the image, creates the machines, installs the software, sets up the network and joins the panel; progress shows on its card.
4. When it is done: the LNMP site is under Websites in the panel and http://127.0.0.1:8080 on this computer shows its test page; a K8s scenario's cluster is under Kubernetes.

That completes your first run.

## Scenarios

| Scenario | Machines | What you get |
| --- | --- | --- |
| Kubernetes, 3 servers (HA) | 3, each 2 vCPUs / 2 GB / 20 GB | A K3s cluster of three servers with embedded etcd, virtual IP 10.88.0.100 held by kube-vip, under Kubernetes in the panel |
| LNMP web server | 1, 2 vCPUs / 2 GB / 12 GB | Nginx, PHP and MariaDB; the site is under Websites in the panel and its test page queries the database |
| MySQL with a replica | 2, each 2 vCPUs / 2 GB / 12 GB | A primary and a replica that follows it |
| Redis with Sentinel | 3, each 1 vCPU / 1 GB / 10 GB | A primary, two replicas and a sentinel on each machine |

- Passwords a scenario makes (databases and so on) are random and kept only in /root/lab-scenario.txt inside the machines (root only).
- If a scenario fails its card says why; once that is fixed press Retry: the machines already made are kept and it goes on from the step that failed.
- "Remove the scenario" can keep the machines or move them to the recycle bin.
- Scenarios need the client signed in to the panel with an administrator account.

## Everyday use

### Machine list and details

The list on the left can be searched, filtered by group, and several machines selected to start, shut down or snapshot together; right-click a machine for its usual actions. On the right are the selected machine's details:

- Overview: state, addresses, resource use and the last 15 minutes.
- Console: SSH or serial consoles inside the page, several at once; the text size can change and long pastes are sent in pieces.
- Snapshots: take, annotate, go back to and delete snapshots; daily or weekly plans.
- Files: browse the machine's files, upload and download.
- Logs: boot log, first-boot script output and events.
- Settings: CPUs and memory, login password, data disks, port forwards, lab network, autostart, idle power saving, group and note. CPU and memory changes apply after a restart.

### Templates

On a machine with your software installed press "Save as template". "From template" in the new-machine wizard then makes a machine with the same software in seconds. Saving a template clears the machine's identity, so new machines do not clash with the original.

### Network

- Every machine reaches the internet and has a port on this computer for its SSH.
- The lab network gives machines fixed addresses 10.88.0.x to reach each other, which clusters need.
- Port forwards send a port on this computer to a machine; with "Allow the LAN" other computers on your network can use it too.
- The Network tab shows the topology, every address (including the virtual IPs scenarios hold) and every port forward.

### Power and resources

- Idle power saving pauses or shuts a machine down after 15 minutes to 4 hours with no console open and little CPU and network use.
- The top bar shows CPU, memory and disk use, with a warning when machines are given more memory than the computer has.

### Delete and the recycle bin

Deleted machines go to the recycle bin for 7 days and can be restored until then; only after that are their disks removed.

### Import and export

- Export a qcow2 disk, a vmdk disk (for VMware) or a lab package (settings and snapshots, for importing on another computer).
- Import a lab package or a qcow2 or vmdk disk.

## Questions

**A new machine takes a long time to start.**
Hardware acceleration is probably off: press Turn on for it in the checklist and restart the computer. Without it a first boot takes 5–10 minutes.

**It says there is not enough memory.**
Shut down machines you are not using, or give them idle power saving. Keep the machines' total memory below the computer's memory minus 4 GB.

**An image downloads slowly or fails.**
The client picks the fastest of several sources and retries failures. If the same image is already downloaded somewhere on this computer, Images and templates offers to import it.

**A scenario failed.**
Its card says why:

- "Needs a panel administrator": sign in to the panel with an administrator account.
- "Sign in to the panel again": the panel session ended; sign in and press Retry.
- Network errors: press Retry once the network is back; finished steps are not done again.

When the China mirrors cannot be reached, installing K3s goes on with the official sources (GitHub, docker.io).

**Machines cannot reach each other.**
Check each one is on the lab network (the Network tab shows it). The client provides the lab network: while it is fully closed the machines keep running but the network between them stops, and it comes back when the client opens again.

**A machine is not in the panel's host list.**
Tick "Install the panel Agent and join the panel" when creating it, with the client signed in as an administrator. For a machine that already exists, start it and choose "Join the panel" in its actions menu (or right-click).

**I forgot a machine's password.**
While the machine runs, change it in its Settings; the lab key always logs in too (the Console's SSH uses it).

**Machines are gone after the computer slept or restarted.**
They are not deleted, only stopped. Turn on "Client starts with Windows" and set Autostart on machines that should always run. The checklist can keep the computer awake.

**Where are the machines' files, and how do I move them?**
Settings shows where the lab is stored, and "Move the lab" moves it, for example to a larger D: drive; the machines move with it.

**How do I report a problem?**
Press "Export diagnostics" under Settings. The file is saved in Downloads; send it to your administrator. It holds no login passwords and not the lab key.
