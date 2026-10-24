package market

import (
	"regexp"
	"strconv"
	"strings"
)

// Facts is what ProbeScript reports about a host.
type Facts struct {
	OSID        string            `json:"osId"`
	OSLike      string            `json:"osLike"`
	OSVersion   string            `json:"osVersion"`
	OSPretty    string            `json:"osPretty"`
	Family      string            `json:"family"`
	EL          int               `json:"el,omitempty"`
	Kernel      string            `json:"kernel"`
	Arch        string            `json:"arch"`
	Libc        string            `json:"libc"`
	Glibc       string            `json:"glibc,omitempty"`
	CPUs        int               `json:"cpus"`
	MemTotalMB  int               `json:"memTotalMb"`
	MemAvailMB  int               `json:"memAvailMb"`
	DiskFreeMB  int               `json:"diskFreeMb"`
	Load1       float64           `json:"load1"`
	Systemd     bool              `json:"systemd"`
	PM          string            `json:"packageManager"`
	Gcc         string            `json:"gcc,omitempty"`
	GccToolsets []int             `json:"gccToolsets,omitempty"`
	OpenSSL     string            `json:"openssl,omitempty"`
	Java        int               `json:"java,omitempty"`
	MarketJava  []int             `json:"marketJava,omitempty"`
	Root        bool              `json:"root"`
	Sudo        bool              `json:"sudo"`
	Ports       []int             `json:"ports"`
	Tools       []string          `json:"tools"`
	DockerDist  string            `json:"dockerDistro,omitempty"`
	SELinux     string            `json:"selinux,omitempty"`
	Installed   []string          `json:"installed"`
	System      []string          `json:"system,omitempty"`
	Network     map[string]bool   `json:"network"`
	Probe       int               `json:"probe"`
	AVX         bool              `json:"avx"`
	AVXKnown    bool              `json:"-"`
	Docker      string            `json:"docker,omitempty"`
	Compose     string            `json:"compose,omitempty"`
	DockerUp    bool              `json:"dockerRunning,omitempty"`
	K3s         string            `json:"k3s,omitempty"`
	Cgroup      string            `json:"cgroup,omitempty"`
	Raw         map[string]string `json:"-"`
}

var javaVersionRE = regexp.MustCompile(`version "(\d+)(?:\.(\d+))?`)

func ParseFacts(output string) Facts {
	f := Facts{Raw: map[string]string{}, Network: map[string]bool{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case key == "installed":
			f.Installed = append(f.Installed, value)
		case key == "system":
			f.System = append(f.System, value)
		case key == "java.market":
			if m := javaMajorOf(value); m > 0 {
				f.MarketJava = append(f.MarketJava, m)
			}
		case strings.HasPrefix(key, "net."):
			code := strings.TrimSpace(value)
			f.Network[strings.TrimPrefix(key, "net.")] = code != "" && code != "000"
		default:
			f.Raw[key] = value
		}
	}
	r := f.Raw
	f.OSID, f.OSLike, f.OSVersion, f.OSPretty = r["os.id"], r["os.like"], r["os.version"], r["os.pretty"]
	f.Family = familyOf(f.OSID, f.OSLike)
	if f.Family == "rhel" {
		f.EL = compatibleEL(f.OSID, f.OSVersion)
	}
	f.Kernel, f.Arch, f.Libc, f.Glibc = r["kernel"], normalizeArch(r["arch"]), r["libc"], r["glibc"]
	f.CPUs = atoi(r["cpus"])
	f.MemTotalMB, f.MemAvailMB, f.DiskFreeMB = atoi(r["mem.total"]), atoi(r["mem.avail"]), atoi(r["disk.free"])
	f.Load1, _ = strconv.ParseFloat(r["load1"], 64)
	f.Systemd = r["systemd"] == "1"
	f.PM = r["pm"]
	f.Gcc, f.OpenSSL, f.DockerDist, f.SELinux = r["gcc"], r["openssl"], r["docker.distro"], r["selinux"]
	for _, s := range strings.Fields(r["gcc.toolsets"]) {
		if n := atoi(s); n > 0 {
			f.GccToolsets = append(f.GccToolsets, n)
		}
	}
	if m := javaVersionRE.FindStringSubmatch(r["java.raw"]); m != nil {
		f.Java = atoi(m[1])
		if f.Java == 1 {
			f.Java = atoi(m[2])
		}
	}
	f.Root, f.Sudo = r["uid"] == "0", r["sudo"] == "1"
	for _, s := range strings.Fields(r["ports"]) {
		if n := atoi(s); n > 0 {
			f.Ports = append(f.Ports, n)
		}
	}
	f.Tools = strings.Fields(r["tools"])
	f.Probe = atoi(r["probe"])
	if v, ok := r["cpu.avx"]; ok {
		f.AVXKnown, f.AVX = true, v == "1"
	}
	f.Cgroup = r["cgroup"]
	f.Docker, f.Compose, f.DockerUp, f.K3s = r["docker.version"], r["compose.version"], r["docker.running"] == "1", r["k3s"]
	return f
}

func javaMajorOf(dir string) int {
	// Temurin directory names: 8u504b01, 21.0.12.1_1, 17.0.20.1_1
	n := 0
	for _, c := range dir {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

func familyOf(id, like string) string {
	all := " " + strings.ToLower(id+" "+like) + " "
	for _, k := range []string{"rhel", "centos", "fedora", "rocky", "almalinux", "ol", "anolis", "openeuler", "opencloudos", "kylin"} {
		if strings.Contains(all, " "+k+" ") {
			return "rhel"
		}
	}
	for _, k := range []string{"debian", "ubuntu"} {
		if strings.Contains(all, " "+k+" ") {
			return "debian"
		}
	}
	if strings.Contains(all, " alpine ") {
		return "alpine"
	}
	return "unknown"
}

func normalizeArch(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return a
}

// Reason is one bilingual finding. Level: block, warn or info.
type Reason struct {
	Level string `json:"level"`
	Code  string `json:"code"`
	Zh    string `json:"zh"`
	En    string `json:"en"`
}

type LineCheck struct {
	Line    string   `json:"line"`
	Status  string   `json:"status"` // ok | warn | deps | blocked
	Reasons []Reason `json:"reasons"`
	// Needs are market apps to install first (status "deps").
	Needs       []Need `json:"needs,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
	JavaHome    int    `json:"javaMajor,omitempty"`
}

type AppCheck struct {
	ID        string      `json:"id"`
	Status    string      `json:"status"` // best line status
	Lines     []LineCheck `json:"lines"`
	Installed []string    `json:"installed,omitempty"`
	System    []string    `json:"system,omitempty"`
}

// Mode describes how installs will run: "direct" needs root or sudo on the
// SSH account; "agent" uses the Agent's root broker.
func Evaluate(e Entry, facts Facts, mode string) AppCheck {
	result := AppCheck{ID: e.ID}
	for _, inst := range facts.Installed {
		if app, version, ok := strings.Cut(inst, "@"); ok && app == e.ID {
			result.Installed = append(result.Installed, version)
		}
	}
	for _, inst := range facts.System {
		if app, version, ok := strings.Cut(inst, "@"); ok && app == e.ID {
			result.System = append(result.System, version)
		}
	}
	rank := map[string]int{"ok": 0, "warn": 1, "deps": 2, "blocked": 3}
	best := ""
	recommended := -1
	for i, line := range e.Lines {
		if len(line.Versions) == 0 {
			continue
		}
		check := evaluateLine(e, line, facts, mode)
		result.Lines = append(result.Lines, check)
		if best == "" || rank[check.Status] < rank[best] {
			best = check.Status
		}
		if check.Status != "blocked" && !line.EOL {
			recommended = len(result.Lines) - 1
		}
		_ = i
	}
	if recommended >= 0 {
		// Prefer the newest LTS line that is not blocked.
		for i := len(result.Lines) - 1; i >= 0; i-- {
			for _, l := range e.Lines {
				if l.ID == result.Lines[i].Line && l.LTS && result.Lines[i].Status != "blocked" {
					recommended = i
					goto done
				}
			}
		}
	done:
		result.Lines[recommended].Recommended = true
	}
	if best == "" {
		best = "blocked"
	}
	result.Status = best
	return result
}

func evaluateLine(e Entry, line Line, f Facts, mode string) LineCheck {
	req := e.Effective(line)
	c := LineCheck{Line: line.ID, Reasons: []Reason{}}
	add := func(level, code, zh, en string) { c.Reasons = append(c.Reasons, Reason{level, code, zh, en}) }
	if e.Since > 0 && mode == "agent" && f.Probe < e.Since {
		add("block", "AGENT_OLD", "这台主机的 Agent 版本较旧，还不支持该应用：请先在主机详情里升级 Agent", "This host's Agent is too old for this app: upgrade the Agent first")
	}
	if e.Kind == KindStack {
		evaluateStack(e, f, mode, &c)
		c.Status = statusOf(c)
		return c
	}
	if req.MinCPUs > 0 && f.CPUs > 0 && f.CPUs < req.MinCPUs {
		add("block", "CPUS", "CPU 核数不足：需要 "+itoa(req.MinCPUs)+" 核，主机 "+itoa(f.CPUs)+" 核", "Needs "+itoa(req.MinCPUs)+" CPUs, the host has "+itoa(f.CPUs))
	}
	if req.AVX && f.AVXKnown && !f.AVX {
		add("block", "AVX", "CPU 不支持 AVX 指令集（MongoDB 5 及以上版本需要）", "The CPU lacks AVX, which MongoDB 5+ requires")
	}
	if e.Kind == KindCompose {
		dockerNeeds(f, mode, &c)
	}
	if e.ID == "k3s" {
		if f.K3s != "" {
			add("info", "K3S_PRESENT", "已安装 K3s "+f.K3s+"，将按所选版本升级或重新配置", "K3s "+f.K3s+" is installed; it will be upgraded or reconfigured")
		} else if containsInt(f.Ports, 6443) {
			add("block", "PORT_6443", "6443 端口已被占用（可能已经运行着其他 Kubernetes）", "Port 6443 is in use (another Kubernetes?)")
		}
		if compareVersion(strings.TrimPrefix(line.ID, "v"), "1.35") >= 0 && f.Cgroup != "" && f.Cgroup != "cgroup2fs" {
			add("block", "CGROUP_V1", "Kubernetes 1.35 起不再支持 cgroup v1，而这台主机使用的是 cgroup v1（如 CentOS 7）：请选择 1.34", "Kubernetes 1.35+ no longer runs on cgroup v1, which this host uses: pick 1.34")
		}
		if f.CPUs > 0 && f.CPUs < 2 {
			add("warn", "K8S_CPU", "建议至少 2 核 CPU，1 核可以运行但会比较慢", "2+ CPUs are recommended")
		}
		if f.MemTotalMB > 0 && f.MemTotalMB < 3800 {
			add("warn", "K8S_MEMORY", "建议 4 GB 以上内存；当前 "+itoa(f.MemTotalMB)+" MB 只适合运行少量工作负载", "4 GB+ memory is recommended; "+itoa(f.MemTotalMB)+" MB fits only a few workloads")
		}
		if containsInt(f.Ports, 80) || containsInt(f.Ports, 443) {
			add("info", "K8S_INGRESS", "80/443 已被占用：将不启用内置的 Traefik 入口，避免与现有网站冲突", "80/443 are taken: the bundled Traefik ingress stays off")
		}
	}
	if f.Libc == "musl" && e.Kind != KindPackage && e.Kind != KindSource {
		add("block", "MUSL", "Alpine/musl 系统不支持该官方二进制构建", "Official glibc builds do not run on musl (Alpine)")
	}
	if len(req.Arch) > 0 && f.Arch != "" && !contains(req.Arch, f.Arch) {
		add("block", "ARCH", "不支持的 CPU 架构 "+f.Arch, "Unsupported CPU architecture "+f.Arch)
	}
	if len(req.Families) > 0 && !contains(req.Families, f.Family) && !contains(req.Families, f.OSID) {
		add("block", "OS_FAMILY", "此系统（"+nonEmpty(f.OSPretty, f.OSID)+"）不在支持列表："+strings.Join(req.Families, "、"), "Not supported on "+nonEmpty(f.OSPretty, f.OSID)+"; supported: "+strings.Join(req.Families, ", "))
	}
	if e.Kind == KindPackage && len(req.Families) == 0 && len(e.recipe.Packages) > 0 && e.recipe.Packages[f.Family] == "" {
		add("block", "OS_FAMILY", "没有适用于此发行版的软件包", "No package for this distribution")
	}
	if req.MinEL > 0 && f.Family == "rhel" && f.EL > 0 && f.EL < req.MinEL {
		add("block", "EL_VERSION", "需要 RHEL/CentOS "+itoa(req.MinEL)+"+（当前 "+itoa(f.EL)+"）", "Needs RHEL/CentOS "+itoa(req.MinEL)+"+ (found "+itoa(f.EL)+")")
	}
	if req.MinGlibc != "" && f.Libc != "musl" && f.Glibc != "" && compareVersion(f.Glibc, req.MinGlibc) < 0 && e.Kind != KindPackage {
		if req.Glibc217 && f.Arch == "amd64" {
			add("info", "GLIBC_COMPAT", "glibc "+f.Glibc+" 低于官方要求 "+req.MinGlibc+"，将使用 glibc 2.17 兼容构建", "glibc "+f.Glibc+" is below "+req.MinGlibc+"; the glibc 2.17 compatible build will be used")
		} else {
			add("block", "GLIBC", "需要 glibc ≥ "+req.MinGlibc+"（当前 "+f.Glibc+"）", "Needs glibc ≥ "+req.MinGlibc+" (found "+f.Glibc+")")
		}
	}
	if req.MinKernel != "" && f.Kernel != "" && compareVersion(kernelBase(f.Kernel), req.MinKernel) < 0 {
		add("block", "KERNEL", "需要 Linux 内核 ≥ "+req.MinKernel+"（当前 "+kernelBase(f.Kernel)+"）", "Needs Linux kernel ≥ "+req.MinKernel+" (found "+kernelBase(f.Kernel)+")")
	}
	if req.MinMemoryMB > 0 && f.MemTotalMB > 0 {
		if memoryShort(f.MemTotalMB, req.MinMemoryMB) {
			add("block", "MEMORY", "内存不足：需要 "+itoa(req.MinMemoryMB)+" MB，主机共 "+itoa(f.MemTotalMB)+" MB", "Not enough memory: needs "+itoa(req.MinMemoryMB)+" MB, host has "+itoa(f.MemTotalMB)+" MB")
		} else if f.MemAvailMB > 0 && f.MemAvailMB < req.MinMemoryMB {
			add("warn", "MEMORY_AVAILABLE", "当前可用内存 "+itoa(f.MemAvailMB)+" MB 低于建议的 "+itoa(req.MinMemoryMB)+" MB", "Only "+itoa(f.MemAvailMB)+" MB available, below the recommended "+itoa(req.MinMemoryMB)+" MB")
		}
	}
	if req.MinDiskMB > 0 && f.DiskFreeMB > 0 && f.DiskFreeMB < req.MinDiskMB {
		add("block", "DISK", "磁盘空间不足：需要 "+itoa(req.MinDiskMB)+" MB，剩余 "+itoa(f.DiskFreeMB)+" MB", "Not enough disk: needs "+itoa(req.MinDiskMB)+" MB, "+itoa(f.DiskFreeMB)+" MB free")
	}
	if req.Java > 0 {
		best := 0
		for _, m := range append([]int{f.Java}, f.MarketJava...) {
			if m >= req.Java && (best == 0 || m < best) {
				best = m
			}
		}
		if best == 0 {
			javaNeed(req.Java, f, mode, &c)
		} else {
			c.JavaHome = best
			add("info", "JAVA_OK", "将使用 Java "+itoa(best), "Will use Java "+itoa(best))
		}
	}
	if e.Kind == KindSource {
		gcc := majorOf(f.Gcc)
		need := req.Gcc
		if need > 0 && gcc < need {
			tool := 0
			for _, t := range f.GccToolsets {
				if t >= need && t > tool {
					tool = t
				}
			}
			if tool > 0 {
				add("info", "GCC_TOOLSET", "系统 gcc "+nonEmpty(f.Gcc, "未安装")+" 过旧，将使用 devtoolset/gcc-toolset "+itoa(tool), "System gcc "+nonEmpty(f.Gcc, "missing")+" is too old; devtoolset/gcc-toolset "+itoa(tool)+" will be used")
			} else if f.Gcc == "" && distroGcc(f) >= need {
				add("info", "GCC_INSTALL", "将自动安装编译工具链", "The compiler toolchain will be installed")
			} else {
				add("block", "GCC", "需要 gcc ≥ "+itoa(need)+"（当前 "+nonEmpty(f.Gcc, "未安装")+"），请先安装 devtoolset/gcc-toolset", "Needs gcc ≥ "+itoa(need)+" (found "+nonEmpty(f.Gcc, "none")+"); install devtoolset/gcc-toolset first")
			}
		} else if f.Gcc == "" {
			add("info", "GCC_INSTALL", "将自动安装编译工具链", "The compiler toolchain will be installed")
		}
		if f.CPUs > 0 && f.Load1 > float64(f.CPUs)*1.5 {
			add("warn", "LOAD", "主机当前负载较高（"+strconv.FormatFloat(f.Load1, 'f', 1, 64)+"），源码编译会较慢并占用 CPU", "The host is busy (load "+strconv.FormatFloat(f.Load1, 'f', 1, 64)+"); compiling will be slow")
		}
		add("info", "BUILD", "源码编译安装，预计需要数分钟", "Built from source; expect a few minutes")
	}
	if len(e.recipe.Units) > 0 && !f.Systemd && e.Kind != KindPackage {
		add("warn", "SYSTEMD", "未检测到 systemd：将安装但不注册后台服务", "No systemd: it will be installed without a service")
	}
	if mode != "agent" && !f.Root && !f.Sudo {
		add("block", "PRIVILEGE", "SSH 账号既不是 root 也没有免密 sudo，无法安装", "The SSH account is neither root nor has passwordless sudo")
	}
	if e.ID == "docker-ce" && f.DockerDist != "" && line.ID != "replace" {
		add("block", "DOCKER_DISTRO", "已安装发行版 Docker（"+f.DockerDist+"），请选择「替换旧版 Docker」安装", "A distribution Docker ("+f.DockerDist+") is installed; pick \"replace the old Docker\"")
	}
	if e.ID == "docker-ce" && line.ID == "replace" {
		if f.DockerDist == "" {
			add("block", "NOTHING_TO_REPLACE", "主机上没有需要替换的系统自带 Docker，请选择普通安装", "There is no distribution Docker to replace; use the normal install")
		} else {
			add("warn", "DOCKER_REPLACE", "将停止并卸载系统自带的 Docker（"+f.DockerDist+"）后安装 Docker CE；镜像、容器数据保留在 /var/lib/docker，旧配置备份到 /etc/docker.distro-backup", "The distribution Docker ("+f.DockerDist+") is stopped and removed before Docker CE is installed; data stays in /var/lib/docker and the old config is backed up to /etc/docker.distro-backup")
		}
	}
	if e.ID == "wireguard" && compareVersion(kernelBase(f.Kernel), "5.6") < 0 {
		add("warn", "WG_KMOD", "内核 < 5.6 不含 WireGuard 模块，只安装用户态工具，需另装 kmod", "Kernels before 5.6 lack the WireGuard module; only the tools are installed")
	}
	if hosts := e.DownloadHosts(); e.Kind != KindPackage && len(hosts) > 0 && len(f.Network) > 0 {
		// Any one of the official site and its mirrors is enough.
		reachable := false
		for _, s := range hosts {
			if ok, probed := f.Network[s]; ok || !probed {
				reachable = true
			}
		}
		switch {
		case reachable:
		case e.Relayable():
			add("warn", "RELAY", "主机无法直接访问下载源（"+strings.Join(hosts, "、")+"），将由面板下载后传给主机", "The host cannot reach "+strings.Join(hosts, ", ")+"; the panel downloads it and sends it to the host")
		default:
			add("block", "NETWORK", "主机无法访问下载源 "+strings.Join(hosts, "、")+"（安装程序需要主机自己联网下载）", "The host cannot reach "+strings.Join(hosts, ", ")+" (the installer downloads by itself)")
		}
	}
	if f.Family == "rhel" && f.OSID == "centos" && (f.EL == 7 || f.EL == 8) && (len(e.recipe.Deps) > 0 || e.Kind == KindPackage || e.Kind == KindSource) {
		add("info", "REPO_VAULT", "CentOS "+itoa(f.EL)+" 已停止维护：系统软件源不可用时会自动改用阿里云归档源（原配置先备份）", "CentOS "+itoa(f.EL)+" is end-of-life: if its repositories fail, the Aliyun vault mirror is used (the old files are backed up)")
	}
	for _, p := range e.Ports {
		if containsInt(f.Ports, p) {
			add("info", "PORT_BUSY", "默认端口 "+itoa(p)+" 已被占用，安装时将自动选择下一个空闲端口", "Default port "+itoa(p)+" is in use; the next free port will be chosen")
			if e.Kind == KindPackage {
				c.Reasons[len(c.Reasons)-1] = Reason{"warn", "PORT_BUSY", "端口 " + itoa(p) + " 已被占用，系统服务可能无法启动", "Port " + itoa(p) + " is in use; the service may fail to start"}
			}
		}
	}
	if line.EOL {
		add("warn", "EOL", "该版本线已停止维护，仅用于兼容旧应用", "This release line is end-of-life")
	}
	c.Status = statusOf(c)
	return c
}

// distroGcc is the default compiler major of a distribution release.
func distroGcc(f Facts) int {
	v := majorOf(f.OSVersion)
	switch f.OSID {
	case "centos", "rhel", "rocky", "almalinux", "ol":
		return map[int]int{7: 4, 8: 8, 9: 11, 10: 14}[v]
	case "debian":
		return map[int]int{10: 8, 11: 10, 12: 12, 13: 14}[v]
	case "ubuntu":
		return map[int]int{18: 7, 20: 9, 22: 11, 24: 13}[v]
	}
	return 0
}

func majorOf(v string) int { return atoi(strings.SplitN(strings.TrimSpace(v), ".", 2)[0]) }

func kernelBase(k string) string {
	k = strings.SplitN(k, "-", 2)[0]
	return k
}

func contains(values []string, v string) bool {
	for _, x := range values {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func containsInt(values []int, v int) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// compatibleEL is the Enterprise Linux release a RHEL-family system takes
// packages for: Alibaba Cloud Linux 3 reports "3" but is EL8, Anolis 23 is
// EL9. The install script maps it the same way (EL in the prelude).
func compatibleEL(osID, version string) int {
	major, _ := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	switch strings.ToLower(osID) {
	case "alinux":
		switch major {
		case 2:
			return 7
		case 3:
			return 8
		}
		return 9
	case "anolis", "opencloudos", "tencentos":
		if major >= 23 {
			return 9
		}
	case "kylin":
		return 8
	case "fedora", "openeuler":
		return 0
	}
	return major
}
