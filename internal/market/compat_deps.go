package market

import (
	"strconv"
	"strings"
)

// statusOf: any block wins, then missing dependencies ("deps": installable
// once the needs are installed), then warnings.
func statusOf(c LineCheck) string {
	status := "ok"
	for _, r := range c.Reasons {
		switch r.Level {
		case "block":
			return "blocked"
		case "dep":
			status = "deps"
		case "warn":
			if status == "ok" {
				status = "warn"
			}
		}
	}
	return status
}

// needOn adds a dependency on app/line, or a block when that app cannot be
// installed on this host either.
func needOn(app, lineID, code, zh, en string, f Facts, mode string, c *LineCheck) {
	dep, ok := index[app]
	if !ok {
		c.Reasons = append(c.Reasons, Reason{"block", code, zh, en})
		return
	}
	var line Line
	for _, l := range dep.Lines {
		if l.ID == lineID {
			line = l
		}
	}
	check := evaluateLine(*dep, line, f, mode)
	if check.Status == "blocked" {
		var why []string
		var whyEn []string
		for _, r := range check.Reasons {
			if r.Level == "block" {
				why = append(why, r.Zh)
				whyEn = append(whyEn, r.En)
			}
		}
		c.Reasons = append(c.Reasons, Reason{"block", code, zh + "，但这台主机无法安装 " + dep.Name + "：" + strings.Join(why, "；"), en + ", but " + dep.Name + " cannot be installed here: " + strings.Join(whyEn, "; ")})
		return
	}
	c.Reasons = append(c.Reasons, Reason{"dep", code, zh, en})
	for _, n := range c.Needs {
		if n.App == app {
			return
		}
	}
	c.Needs = append(c.Needs, Need{App: app, Line: lineID, Name: dep.Name, Zh: zh, En: en})
}

func dockerNeeds(f Facts, mode string, c *LineCheck) {
	switch {
	case f.Docker == "" && f.DockerDist == "":
		needOn("docker-ce", "repo", "NEED_DOCKER", "需要 Docker（含 Compose）：主机还没有安装", "Needs Docker with Compose, which is not installed", f, mode, c)
	case f.DockerDist != "" && (f.Docker == "" || compareVersion(f.Docker, "20.10") < 0 || f.Compose == ""):
		// The distribution's own Docker (CentOS 7 ships 1.13) cannot pull
		// current images; Docker CE's "replace" line swaps it out.
		needOn("docker-ce", "replace", "DOCKER_DISTRO_OLD", "主机上是系统自带的旧版 Docker "+nonEmpty(f.Docker, f.DockerDist)+"，无法运行现在的镜像：需要替换为 Docker CE（会卸载旧版 Docker 软件包，镜像和容器数据保留在 /var/lib/docker）", "The distribution Docker "+nonEmpty(f.Docker, f.DockerDist)+" cannot run current images: it is replaced by Docker CE (its packages are removed; data stays in /var/lib/docker)", f, mode, c)
	case f.Docker != "" && compareVersion(f.Docker, "20.10") < 0:
		c.Reasons = append(c.Reasons, Reason{"block", "DOCKER_OLD", "Docker " + f.Docker + " 版本太旧（需要 20.10 以上），请先升级 Docker", "Docker " + f.Docker + " is too old (20.10+ is needed); upgrade it first"})
	case f.Compose == "":
		needOn("docker-ce", "repo", "NEED_COMPOSE", "Docker "+f.Docker+" 已安装，但缺少 Compose 插件", "Docker "+f.Docker+" is installed but the Compose plugin is missing", f, mode, c)
	default:
		c.Reasons = append(c.Reasons, Reason{"info", "DOCKER_OK", "Docker " + f.Docker + " · Compose " + f.Compose, "Docker " + f.Docker + " · Compose " + f.Compose})
		if !f.DockerUp {
			c.Reasons = append(c.Reasons, Reason{"warn", "DOCKER_STOPPED", "Docker 服务当前没有运行，安装时会自动启动", "Docker is not running; it is started during the install"})
		}
	}
}

// javaLine is the smallest LTS JDK line the market can install that
// satisfies a minimum Java version.
func javaLine(min int) string {
	jdk, ok := index["jdk"]
	if !ok {
		return ""
	}
	best := ""
	bestN := 0
	for _, l := range jdk.Lines {
		n, err := strconv.Atoi(l.ID)
		if err != nil || n < min || len(l.Fallback) == 0 {
			continue
		}
		if best == "" || n < bestN {
			best, bestN = l.ID, n
		}
	}
	return best
}

func javaNeed(min int, f Facts, mode string, c *LineCheck) {
	line := javaLine(min)
	if line == "" {
		c.Reasons = append(c.Reasons, Reason{"block", "JAVA", "需要 Java " + itoa(min) + "+", "Needs Java " + itoa(min) + "+"})
		return
	}
	needOn("jdk", line, "JAVA", "需要 Java "+itoa(min)+"+ 运行环境（将安装 OpenJDK "+line+"）", "Needs Java "+itoa(min)+"+ (OpenJDK "+line+" will be installed)", f, mode, c)
}

// evaluateStack merges the checks of the components a stack still has to
// install. Needs met by another component of the stack (Tomcat's JDK) are
// dropped; infos are kept only where they tell the user something.
func evaluateStack(e Entry, f Facts, mode string, c *LineCheck) {
	inStack := map[string]bool{}
	for _, comp := range e.Components {
		inStack[comp.App] = true
	}
	installed := map[string]string{}
	for _, item := range f.Installed {
		if app, version, ok := strings.Cut(item, "@"); ok {
			installed[app] = version
		}
	}
	req := e.Req
	if req.MinMemoryMB > 0 && f.MemTotalMB > 0 && memoryShort(f.MemTotalMB, req.MinMemoryMB) {
		c.Reasons = append(c.Reasons, Reason{"block", "MEMORY", "内存不足：整套环境需要 " + itoa(req.MinMemoryMB) + " MB，主机共 " + itoa(f.MemTotalMB) + " MB", "Not enough memory: the stack needs " + itoa(req.MinMemoryMB) + " MB, the host has " + itoa(f.MemTotalMB) + " MB"})
	}
	if req.MinDiskMB > 0 && f.DiskFreeMB > 0 && f.DiskFreeMB < req.MinDiskMB {
		c.Reasons = append(c.Reasons, Reason{"block", "DISK", "磁盘空间不足：整套环境需要 " + itoa(req.MinDiskMB) + " MB，剩余 " + itoa(f.DiskFreeMB) + " MB", "Not enough disk: the stack needs " + itoa(req.MinDiskMB) + " MB, " + itoa(f.DiskFreeMB) + " MB free"})
	}
	if len(req.Families) > 0 && !contains(req.Families, f.Family) && !contains(req.Families, f.OSID) {
		c.Reasons = append(c.Reasons, Reason{"block", "OS_FAMILY", "此系统（" + nonEmpty(f.OSPretty, f.OSID) + "）不在支持列表：" + strings.Join(req.Families, "、"), "Not supported on " + nonEmpty(f.OSPretty, f.OSID)})
	}
	for _, comp := range e.Components {
		ce, ok := index[comp.App]
		if !ok {
			continue
		}
		if v, done := installed[comp.App]; done {
			c.Reasons = append(c.Reasons, Reason{"info", "REUSE", ce.Name + " " + v + " 已安装，直接复用", ce.Name + " " + v + " is installed and reused"})
			continue
		}
		var line Line
		for _, l := range ce.Lines {
			if l.ID == comp.Line {
				line = l
			}
		}
		check := evaluateLine(*ce, line, f, mode)
		for _, r := range check.Reasons {
			if r.Code == "JAVA" && inStack["jdk"] || r.Code == "JAVA_OK" || r.Code == "EOL" || r.Code == "MEMORY" || r.Code == "DISK" {
				continue
			}
			if r.Level == "info" && r.Code != "BUILD" && r.Code != "GCC_TOOLSET" && r.Code != "GLIBC_COMPAT" {
				continue
			}
			r.Zh, r.En = ce.Name+"："+r.Zh, ce.Name+": "+r.En
			c.Reasons = append(c.Reasons, r)
		}
		for _, n := range check.Needs {
			if inStack[n.App] {
				continue
			}
			c.Needs = append(c.Needs, n)
		}
	}
	for _, p := range e.Ports {
		if containsInt(f.Ports, p) {
			c.Reasons = append(c.Reasons, Reason{"info", "PORT_BUSY", "默认站点端口 " + itoa(p) + " 已被占用，将自动选择下一个空闲端口", "Site port " + itoa(p) + " is in use; the next free port is chosen"})
		}
	}
}

// memoryShort: a "2 GB" cloud server reports about 1.9 GB after the kernel's
// reservations, so totals within 10% of the need still count as enough.
func memoryShort(total, need int) bool {
	return need > 0 && total > 0 && total*10 < need*9
}
