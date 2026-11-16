package blueprint

import (
	"strconv"
)

// The seven built-in blueprints (design B 4.3). Bump a blueprint's Version
// whenever its steps change; a run records the version it used.

var (
	askDomain   = T("域名", "the domain")
	askRoot     = T("网站目录", "the site folder")
	askPort     = T("本机端口", "the local port")
	askDatabase = T("数据库名", "the database name")
	askDBUser   = T("数据库用户名", "the database user")
)

func domainParam() Param {
	return Param{Name: "domain", Type: "domain", Required: true, Ask: askDomain}
}
func rootParam() Param {
	return Param{Name: "root", Type: "path", Required: true, Default: "/var/www/{domain}", Ask: askRoot}
}
func portParam() Param { return Param{Name: "port", Type: "port", Required: true, Ask: askPort} }
func databaseParams() []Param {
	return []Param{
		{Name: "database", Type: "name", Required: true, Default: "{domain_}", Ask: askDatabase},
		{Name: "dbuser", Type: "name", Required: true, Default: "{database}", Ask: askDBUser},
	}
}

// --- checks -----------------------------------------------------------------

func checkSiteFree(v Values, f Facts) Check {
	if f.Sites[v["domain"]] {
		return Check{ID: "site", Level: Block, Message: T("同名站点已存在："+v["domain"], "A site with this domain exists already: "+v["domain"])}
	}
	return Check{ID: "site", Level: Pass, Message: T("站点名可用", "The domain is free on this host")}
}

func checkWebPorts(_ Values, f Facts) Check {
	for _, port := range []int{80, 443} {
		if owner := f.PortOwners[port]; owner != "" && owner != "nginx" {
			return Check{ID: "ports", Level: Block, Message: T("端口 "+strconv.Itoa(port)+" 被 "+owner+" 占用", "Port "+strconv.Itoa(port)+" is taken by "+owner)}
		}
	}
	if f.Nginx == "foreign" {
		return Check{ID: "ports", Level: Block, Message: T("主机上的 Nginx 不是面板管理的", "The Nginx on this host is not managed by the panel")}
	}
	return Check{ID: "ports", Level: Pass, Message: T("80 与 443 空闲或由面板的 Nginx 使用", "Ports 80 and 443 are free or used by the panel's Nginx")}
}

func checkDisk(needMB int64) func(Values, Facts) Check {
	return func(_ Values, f Facts) Check {
		if f.DiskFreeMB > 0 && f.DiskFreeMB < needMB {
			return Check{ID: "disk", Level: Block, Message: T("磁盘可用空间不足 "+strconv.FormatInt(needMB, 10)+" MB", "Less than "+strconv.FormatInt(needMB, 10)+" MB of disk is free")}
		}
		if f.DiskFreeMB == 0 {
			return Check{ID: "disk", Level: Warn, Message: T("读不到磁盘可用空间", "The free disk space is unknown")}
		}
		return Check{ID: "disk", Level: Pass, Message: T("磁盘空间足够", "Enough disk space")}
	}
}

func checkResolves(v Values, f Facts) Check {
	if !f.Resolves {
		return Check{ID: "dns", Level: Warn, Message: T(v["domain"]+" 还没解析到这台主机：站点先以 HTTP 上线，证书在解析就绪后自动补上", v["domain"]+" does not point at this host yet: the site goes live on HTTP and the certificate follows once it does")}
	}
	return Check{ID: "dns", Level: Pass, Message: T("域名已解析到这台主机", "The domain points at this host")}
}

func checkAdminExtras(_ Values, f Facts) Check {
	if !f.Admin {
		return Check{ID: "admin", Level: Warn, Message: T("你不是管理员：证书、伪静态和拨测会跳过，可请管理员补上", "You are not an administrator: the certificate, pretty links and the probe are skipped; an administrator can add them")}
	}
	return Check{}
}

func checkAdminRequired(_ Values, f Facts) Check {
	if !f.Admin {
		return Check{ID: "admin", Level: Block, Message: T("这份蓝图要管理员来执行（数据库与托管应用只对管理员开放）", "This blueprint needs an administrator (databases and managed apps are for administrators)")}
	}
	return Check{ID: "admin", Level: Pass, Message: T("管理员", "Administrator")}
}

func checkDatabase(v Values, f Facts) Check {
	if !f.DBConnected {
		return Check{ID: "database", Level: Block, Message: T("这台主机的 MySQL 管理连接还没保存：先在“数据库”页安装并连接 MySQL；或改用市场里的 WordPress（Docker）", "The host's MySQL administrator connection is not saved: install and connect MySQL on the Databases page first, or use WordPress from the market (Docker)")}
	}
	if f.Databases[v["database"]] {
		return Check{ID: "database", Level: Block, Message: T("数据库已存在："+v["database"], "The database exists already: "+v["database"])}
	}
	if f.DBUsers[v["dbuser"]] {
		return Check{ID: "database", Level: Block, Message: T("数据库用户已存在："+v["dbuser"], "The database user exists already: "+v["dbuser"])}
	}
	return Check{ID: "database", Level: Pass, Message: T("数据库与用户名可用", "The database and user names are free")}
}

func checkPortListening(v Values, f Facts) Check {
	port, _ := strconv.Atoi(v["port"])
	if f.PortOwners[port] == "" {
		return Check{ID: "upstream", Level: Warn, Message: T("本机端口 "+v["port"]+" 现在没有程序在听；站点会先返回 502", "Nothing listens on local port "+v["port"]+" now; the site answers 502 until it does")}
	}
	return Check{ID: "upstream", Level: Pass, Message: T("端口 "+v["port"]+" 有程序在听", "Something listens on port "+v["port"])}
}

func checkPortFree(v Values, f Facts) Check {
	port, _ := strconv.Atoi(v["port"])
	if owner := f.PortOwners[port]; owner != "" {
		return Check{ID: "upstream", Level: Block, Message: T("端口 "+v["port"]+" 已被 "+owner+" 占用", "Port "+v["port"]+" is taken by "+owner)}
	}
	return Check{ID: "upstream", Level: Pass, Message: T("端口 "+v["port"]+" 空闲", "Port "+v["port"]+" is free")}
}

// --- delivery sheet ---------------------------------------------------------

func siteLines(v Values, out map[string]string) []SheetLine {
	scheme := "http://"
	cert := T("待完成：域名解析过来后自动签发", "Pending: issued once the domain points here").Zh
	if out["cert"] != "" {
		scheme, cert = "https://", "已签发 "+out["certUntil"]
	} else if out["cert.skipped"] != "" {
		cert = "未申请（需要管理员）"
	}
	lines := []SheetLine{
		{Label: T("访问地址", "Address"), Value: scheme + v["domain"] + "/", Link: scheme + v["domain"] + "/"},
		{Label: T("证书", "Certificate"), Value: cert},
	}
	if v["root"] != "" {
		lines = append(lines, SheetLine{Label: T("站点目录", "Site folder"), Value: v["root"]})
	}
	return lines
}

func dbLines(v Values, out map[string]string) []SheetLine {
	lines := []SheetLine{
		{Label: T("数据库", "Database"), Value: v["database"]},
		{Label: T("数据库用户", "Database user"), Value: v["dbuser"]},
	}
	if out["credential"] != "" {
		lines = append(lines, SheetLine{Label: T("口令在哪里", "Where the password is"), Value: "凭据库 Credentials", Link: "/settings?tab=credentials&credential=" + out["credential"]})
	}
	return lines
}

func backupLines(out map[string]string, ids ...string) []SheetLine {
	lines := []SheetLine{}
	for _, id := range ids {
		if out[id+".policy"] == "" {
			continue
		}
		lines = append(lines, SheetLine{Label: T("备份", "Backup"), Value: "每日，保留 7 份；首次 " + out[id+".firstAt"], Link: "/backups?policy=" + out[id+".policy"]})
	}
	return lines
}

func probeLines(out map[string]string) []SheetLine {
	if out["probe"] == "" {
		return nil
	}
	return []SheetLine{{Label: T("拨测与告警", "Probe and alerts"), Value: "每分钟一次，连续 2 次失败告警", Link: "/monitoring?tab=probe&check=" + out["probe"]}}
}

func next(text Text) SheetLine {
	return SheetLine{Label: T("建议下一步", "Next"), Value: text.Zh + " / " + text.En}
}

var dnsNext = T("把域名解析到这台主机", "Point the domain at this host")

func join(parts ...[]SheetLine) []SheetLine {
	out := []SheetLine{}
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

// --- the seven ---------------------------------------------------------------

func builtins() []Blueprint {
	return []Blueprint{
		{
			ID: "static-site", Version: "1", Name: T("静态站点", "Static site"),
			Description: T("站点 → 证书 → 备份 → 拨测", "Site → certificate → backup → probe"),
			Params:      []Param{domainParam(), rootParam()},
			Checks:      []func(Values, Facts) Check{checkSiteFree, checkWebPorts, checkDisk(200), checkResolves, checkAdminExtras},
			Steps:       []Step{stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")), stepSite("static"), stepCert(), stepBackup("backup", "files", T("网站备份", "Site backup")), stepProbe()},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(siteLines(v, out), backupLines(out, "backup"), probeLines(out), []SheetLine{next(dnsNext)})
			},
		},
		{
			ID: "reverse-proxy", Version: "1", Name: T("反向代理", "Reverse proxy"),
			Description: T("站点（反代到本机端口）→ 证书 → 拨测", "Site (proxy to a local port) → certificate → probe"),
			Params:      []Param{domainParam(), portParam()},
			Checks:      []func(Values, Facts) Check{checkSiteFree, checkWebPorts, checkPortListening, checkResolves, checkAdminExtras},
			Steps:       []Step{stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")), stepSite("proxy"), stepCert(), stepProbe()},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(siteLines(v, out), []SheetLine{{Label: T("转发到", "Forwards to"), Value: "127.0.0.1:" + v["port"]}}, probeLines(out), []SheetLine{next(dnsNext)})
			},
		},
		{
			ID: "wordpress", Version: "1", Name: T("WordPress", "WordPress"),
			Description: T("运行环境 → 数据库与用户 → 站点与程序 → 伪静态 → 证书 → 备份 → 拨测", "Runtime → database and user → site and files → pretty links → certificate → backups → probe"),
			Params:      append([]Param{domainParam(), rootParam()}, databaseParams()...),
			Checks:      []func(Values, Facts) Check{checkAdminRequired, checkSiteFree, checkWebPorts, checkDatabase, checkDisk(1024), checkResolves},
			Steps: []Step{
				stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")),
				stepInstall("php", "php", T("安装 PHP", "Install PHP")),
				stepDatabase(), stepDBUser(), stepSite("php"), stepWordPressFiles(), stepRewrite("wordpress"), stepCert(),
				stepBackup("backup", "files", T("网站备份", "Site backup")),
				stepBackup("dbbackup", "database", T("数据库备份", "Database backup")),
				stepProbe(),
			},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				admin := "http://" + v["domain"] + "/wp-admin/"
				return join(siteLines(v, out), []SheetLine{{Label: T("后台地址", "Admin address"), Value: admin, Link: admin}}, dbLines(v, out), backupLines(out, "backup", "dbbackup"), probeLines(out),
					[]SheetLine{next(T("打开网站完成 WordPress 安装（数据库口令在凭据库）", "Open the site to finish installing WordPress (the database password is in Credentials)")), next(dnsNext)})
			},
		},
		{
			ID: "php-mysql", Version: "1", Name: T("PHP 站点加数据库", "PHP site with a database"),
			Description: T("运行环境 → 数据库与用户 → 站点 → 证书 → 备份 → 拨测", "Runtime → database and user → site → certificate → backups → probe"),
			Params:      append([]Param{domainParam(), rootParam()}, databaseParams()...),
			Checks:      []func(Values, Facts) Check{checkAdminRequired, checkSiteFree, checkWebPorts, checkDatabase, checkDisk(500), checkResolves},
			Steps: []Step{
				stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")),
				stepInstall("php", "php", T("安装 PHP", "Install PHP")),
				stepDatabase(), stepDBUser(), stepSite("php"), stepCert(),
				stepBackup("backup", "files", T("网站备份", "Site backup")),
				stepBackup("dbbackup", "database", T("数据库备份", "Database backup")),
				stepProbe(),
			},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(siteLines(v, out), dbLines(v, out), backupLines(out, "backup", "dbbackup"), probeLines(out), []SheetLine{next(T("把程序上传到站点目录", "Upload your program to the site folder")), next(dnsNext)})
			},
		},
		{
			ID: "project-app", Version: "1", Name: T("项目型应用", "Project app"),
			Description: T("托管应用（Java、Node、Python、Go）→ 站点反代 → 证书 → 备份 → 拨测", "Managed app (Java, Node, Python, Go) → proxy site → certificate → backup → probe"),
			Params: []Param{
				domainParam(),
				{Name: "name", Type: "app", Required: true, Ask: T("应用名", "the app name")},
				{Name: "runtime", Type: "enum", Required: true, Options: []string{"java", "node", "python", "go"}, Ask: T("运行时（java、node、python、go）", "the runtime (java, node, python, go)")},
				{Name: "dir", Type: "path", Required: true, Ask: T("项目目录", "the project folder")},
				{Name: "entry", Type: "text", Ask: T("入口（jar、脚本或可执行文件）", "the entry (jar, script or binary)")},
				{Name: "command", Type: "text", Ask: T("启动命令（可选）", "the start command (optional)")},
				portParam(),
				{Name: "root", Type: "path", Default: "{dir}", Ask: T("备份的目录", "the folder to back up")},
			},
			Checks: []func(Values, Facts) Check{checkAdminRequired, checkSiteFree, checkWebPorts, checkPortFree, checkResolves},
			Steps: []Step{
				stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")),
				stepManagedApp(), stepSite("proxy"), stepCert(),
				stepBackup("backup", "files", T("项目备份", "Project backup")),
				stepProbe(),
			},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(siteLines(Values{"domain": v["domain"]}, out), []SheetLine{{Label: T("托管应用", "Managed app"), Value: v["name"] + " · 127.0.0.1:" + v["port"], Link: "/software?tab=apps"}, {Label: T("项目目录", "Project folder"), Value: v["dir"]}}, backupLines(out, "backup"), probeLines(out), []SheetLine{next(dnsNext)})
			},
		},
		{
			ID: "market-app", Version: "1", Name: T("市场应用加域名", "Market app on a domain"),
			Description: T("市场安装 → 站点反代到其端口 → 证书 → 备份（数据目录）→ 拨测", "Market install → proxy site to its port → certificate → backup (data folder) → probe"),
			Params:      []Param{domainParam(), {Name: "app", Type: "app", Required: true, Ask: T("市场应用", "the market app")}, portParam()},
			Checks:      []func(Values, Facts) Check{checkSiteFree, checkWebPorts, checkDisk(2048), checkResolves, checkAdminExtras},
			Steps: []Step{
				stepInstall("nginx", "nginx", T("安装 Nginx", "Install Nginx")),
				stepMarketApp(), stepSite("proxy"), stepCert(),
				stepBackup("backup", "volume", T("应用数据备份", "App data backup")),
				stepProbe(),
			},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(siteLines(Values{"domain": v["domain"]}, out), []SheetLine{{Label: T("应用", "App"), Value: v["app"] + " · 127.0.0.1:" + v["port"], Link: "/market"}}, backupLines(out, "backup"), probeLines(out), []SheetLine{next(T("打开应用完成初始设置", "Open the app to finish its setup")), next(dnsNext)})
			},
		},
		{
			ID: "database", Version: "1", Name: T("仅数据库", "Database only"),
			Description: T("数据库与用户 → 备份", "Database and user → backup"),
			Params:      databaseParams(),
			Checks:      []func(Values, Facts) Check{checkAdminRequired, checkDatabase},
			Steps:       []Step{stepDatabase(), stepDBUser(), stepBackup("dbbackup", "database", T("数据库备份", "Database backup"))},
			Sheet: func(v Values, out map[string]string) []SheetLine {
				return join(dbLines(v, out), backupLines(out, "dbbackup"))
			},
		},
	}
}

// Builtin is the catalog of the seven built-in blueprints.
func Builtin() *Catalog { return NewCatalog(builtins()...) }
