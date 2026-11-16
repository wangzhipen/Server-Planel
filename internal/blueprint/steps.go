package blueprint

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The steps call only these panel routes (TestStepsCallContractRoutes checks
// each one exists in the API contract, so a blueprint cannot drift from the
// code it drives).

func esc(value string) string { return url.PathEscape(value) }

func websitePath(x *Exec) string { return "/api/v8/hosts/" + esc(x.HostID) + "/operations/website" }

// website runs a website operation; the route answers 200 even when the
// command on the host failed, so the result status is checked too.
func website(ctx context.Context, x *Exec, body map[string]any) (string, error) {
	body["area"] = "website"
	response, err := x.Do(ctx, "POST", websitePath(x), body)
	if err != nil {
		return "", err
	}
	output := text(response.Body, "result", "output")
	if status := text(response.Body, "result", "status"); status != "" && status != "completed" {
		reason := firstLine(text(response.Body, "result", "error"), output, status)
		return output, errors.New(reason)
	}
	return output, nil
}

func firstLine(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			if len(value) > 400 {
				value = value[len(value)-400:]
			}
			return value
		}
	}
	return ""
}

func text(body map[string]any, keys ...string) string {
	var current any = body
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	switch value := current.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(value)
	}
	return ""
}

func list(body map[string]any, key string) []map[string]any {
	items, _ := body[key].([]any)
	out := []map[string]any{}
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			out = append(out, object)
		}
	}
	return out
}

func pause(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		wait = 3 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// waitTask polls a task until it ends; key is the response field holding it.
func waitTask(ctx context.Context, x *Exec, path string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		response, err := x.Do(ctx, "GET", path, nil)
		if err != nil {
			return err
		}
		status := strings.ToLower(text(response.Body, "task", "status"))
		switch status {
		case "success", "succeeded", "completed", "done":
			return nil
		case "failed", "cancelled", "canceled", "interrupted":
			reason := text(response.Body, "task", "errorMessage")
			if reason == "" {
				reason = text(response.Body, "task", "message")
			}
			if reason == "" {
				reason = status
			}
			return errors.New(reason)
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for " + path)
		}
		if err := pause(ctx, x.Wait); err != nil {
			return err
		}
	}
}

func password() string {
	buffer := make([]byte, 18)
	_, _ = rand.Read(buffer)
	return strings.NewReplacer("+", "A", "/", "b", "=", "").Replace(base64.StdEncoding.EncodeToString(buffer))
}

var keepSoftware = T("已安装的软件不卸载：主机上别的东西可能在用它", "Installed software is not removed: something else on the host may use it")

// stepInstall installs a package from Software unless it is there.
func stepInstall(id, software string, title Text) Step {
	return Step{
		ID: id, Title: title, Kind: "install", Keep: keepSoftware,
		Skip: func(_ Values, f Facts) bool {
			return f.Installed[software] || software == "nginx" && f.Nginx == "installed"
		},
		Why: T("已安装", "Already installed"),
		Run: func(ctx context.Context, x *Exec) error {
			created, err := x.Do(ctx, "POST", "/api/v8/software/tasks", map[string]any{"hostId": x.HostID, "operation": "install", "softwareId": software, "targetDir": "/opt/server-panel/software"})
			if err != nil {
				return err
			}
			task := text(created.Body, "task", "id")
			if task == "" {
				return errors.New("the software task has no id")
			}
			x.Out[id+".task"] = task
			if _, err := x.Do(ctx, "POST", "/api/v8/software/tasks/"+esc(task)+"/start", map[string]any{}); err != nil {
				return err
			}
			return waitTask(ctx, x, "/api/v8/software/tasks/"+esc(task), 40*time.Minute)
		},
	}
}

// siteListed: the site shows in the host's website list.
func siteListed(ctx context.Context, x *Exec, domain string) (bool, error) {
	output, err := website(ctx, x, map[string]any{"action": "list"})
	if err != nil {
		return false, err
	}
	return strings.Contains(output, "site\t"+domain+"\t"), nil
}

// stepSite creates the site (static, php or a proxy to a local port).
func stepSite(kind string) Step {
	return Step{
		ID: "site", Title: T("创建网站", "Create the site"), Kind: "create",
		Run: func(ctx context.Context, x *Exec) error {
			body := map[string]any{"action": "create", "domain": x.Values["domain"], "port": 80, "confirm": true}
			switch kind {
			case "proxy":
				body["proxy"] = "http://127.0.0.1:" + x.Values["port"]
				body["root"] = "/var/www/" + x.Values["domain"]
			case "php":
				body["kind"] = "php"
				body["root"] = x.Values["root"]
			default:
				body["root"] = x.Values["root"]
			}
			if _, err := website(ctx, x, body); err != nil {
				return err
			}
			listed, err := siteListed(ctx, x, x.Values["domain"])
			if err != nil {
				return err
			}
			if !listed {
				return errors.New("the site was created but does not show in the website list")
			}
			x.Out["site"] = x.Values["domain"]
			return nil
		},
		Undo: func(ctx context.Context, x *Exec) error {
			_, err := website(ctx, x, map[string]any{"action": "delete", "domain": x.Values["domain"], "confirm": true})
			return err
		},
	}
}

// stepWordPressFiles copies WordPress into the new site's folder.
func stepWordPressFiles() Step {
	return Step{
		ID: "files", Title: T("放入 WordPress 程序", "Put WordPress in place"), Kind: "files",
		Keep: T("程序文件留在网站目录里；删除网站不会删目录，需要时到文件管理删除", "The program files stay in the site folder; deleting a site keeps its folder, delete it in Files if you want"),
		Run: func(ctx context.Context, x *Exec) error {
			_, err := website(ctx, x, map[string]any{"action": "app_wordpress", "domain": x.Values["domain"], "root": x.Values["root"], "confirm": true})
			return err
		},
	}
}

var adminOnly = T("需要管理员；网站先以 HTTP 上线，管理员可在网站页补上", "Needs an administrator; the site goes live on HTTP first and an administrator can add it on the site's page")

// stepRewrite turns on a rewrite template (pretty links).
func stepRewrite(template string) Step {
	body := func(x *Exec, on bool) map[string]any {
		var rewrite any
		if on {
			rewrite = map[string]any{"template": template, "custom": ""}
		}
		return map[string]any{"hostId": x.HostID, "domain": x.Values["domain"], "aliases": []string{}, "redirect": nil, "allow": []string{}, "deny": []string{}, "auth": []any{}, "waf": false, "upstream": nil, "rewrite": rewrite, "paths": []any{}}
	}
	return Step{
		ID: "rewrite", Title: T("伪静态", "Pretty links"), Kind: "config",
		Skip: func(_ Values, f Facts) bool { return !f.Admin }, Why: adminOnly,
		Run: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "POST", "/api/v8/site-ssl/settings/save", body(x, true))
			return err
		},
		Undo: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "POST", "/api/v8/site-ssl/settings/save", body(x, false))
			return err
		},
	}
}

// stepCert asks for a certificate; until the domain points here it waits
// ("later") and the site stays on HTTP.
func stepCert() Step {
	return Step{
		ID: "cert", Title: T("申请证书", "Get a certificate"), Kind: "cert", Later: true,
		Skip: func(_ Values, f Facts) bool { return !f.Admin }, Why: adminOnly,
		Run: func(ctx context.Context, x *Exec) error {
			response, err := x.Do(ctx, "POST", "/api/v8/site-ssl/request", map[string]any{"hostId": x.HostID, "domain": x.Values["domain"], "autoRenew": true})
			if err != nil {
				return err
			}
			x.Out["cert"] = text(response.Body, "cert", "id")
			x.Out["certUntil"] = text(response.Body, "cert", "notAfter")
			return nil
		},
		Undo: func(ctx context.Context, x *Exec) error {
			if x.Out["cert"] == "" {
				return nil
			}
			_, err := x.Do(ctx, "POST", "/api/v8/site-ssl/remove", map[string]any{"id": x.Out["cert"]})
			return err
		},
	}
}

func backupSource(x *Exec, kind string) map[string]any {
	source := map[string]any{"kind": kind, "hostId": x.HostID, "path": "", "engine": "", "port": 0, "database": "", "credentialId": "", "applicationInstanceId": "", "includes": []string{}, "excludes": []string{}}
	switch kind {
	case "files":
		source["id"], source["name"], source["path"] = "site-"+x.Values["domain"], "网站 "+x.Values["domain"], x.Values["root"]
	case "database":
		engine := x.Facts.DBEngine
		if engine == "" {
			engine = "mysql"
		}
		source["id"] = "database-" + x.HostID + "-" + engine + "-" + x.Values["database"]
		source["name"], source["engine"], source["port"], source["database"], source["credentialId"] = "数据库 "+x.Values["database"], engine, 3306, x.Values["database"], x.Facts.DBCred
	case "volume":
		source["id"], source["name"], source["path"] = "app-"+x.Values["app"], "应用 "+x.Values["app"], "/opt/server-panel/data/"+x.Values["app"]
		source["kind"] = "files"
	}
	return source
}

// stepBackup sets up a daily backup (seven kept) and makes the first one.
func stepBackup(id, kind string, title Text) Step {
	return Step{
		ID: id, Title: title, Kind: "backup",
		Run: func(ctx context.Context, x *Exec) error {
			source := backupSource(x, kind)
			created, err := x.Do(ctx, "POST", "/api/v8/backups/policies", map[string]any{"id": "", "name": fmt.Sprint(source["name"]) + " 每日备份", "source": source, "storageId": "local", "schedule": "daily", "cron": "", "retentionCount": 7, "maxAgeDays": 7, "enabled": true})
			if err != nil {
				return err
			}
			policy := text(created.Body, "policy", "id")
			if policy == "" {
				return errors.New("the backup policy has no id")
			}
			x.Out[id+".policy"] = policy
			first, err := x.Do(ctx, "POST", "/api/v8/backups/artifacts", map[string]any{"source": source, "policyId": policy, "storageId": "local", "confirm": true, "planId": "", "idempotencyKey": "blueprint-" + id + "-" + policy})
			if err != nil {
				return fmt.Errorf("the backup policy is set, but the first backup did not start: %w", err)
			}
			if task := text(first.Body, "task", "id"); task != "" {
				x.Out[id+".firstTask"] = task
				if err := waitTask(ctx, x, "/api/v8/tasks/"+esc(task), 30*time.Minute); err != nil {
					return fmt.Errorf("the first backup failed: %w", err)
				}
			}
			x.Out[id+".firstAt"] = time.Now().UTC().Format(time.RFC3339)
			return nil
		},
		Undo: func(ctx context.Context, x *Exec) error {
			if x.Out[id+".policy"] == "" {
				return nil
			}
			_, err := x.Do(ctx, "DELETE", "/api/v8/backups/policies/"+esc(x.Out[id+".policy"]), map[string]any{"confirm": true})
			return err
		},
	}
}

// stepProbe makes sure the site is watched: creating a site already adds a
// probe; this finds it, or adds one.
func stepProbe() Step {
	return Step{
		ID: "probe", Title: T("可用性拨测", "Availability probe"), Kind: "probe",
		Skip: func(_ Values, f Facts) bool { return !f.Admin }, Why: adminOnly,
		Run: func(ctx context.Context, x *Exec) error {
			domain := x.Values["domain"]
			for attempt := 0; attempt < 5; attempt++ {
				checks, err := x.Do(ctx, "GET", "/api/v8/probe/checks", nil)
				if err != nil {
					return err
				}
				for _, check := range list(checks.Body, "checks") {
					if check["site"] == domain {
						x.Out["probe"], _ = check["id"].(string)
						return nil
					}
				}
				if err := pause(ctx, x.Wait); err != nil {
					return err
				}
			}
			created, err := x.Do(ctx, "POST", "/api/v8/probe/checks", map[string]any{"name": domain, "spec": map[string]any{"kind": "http", "target": "http://" + domain + "/"}, "nodes": []string{}, "interval": 60, "rules": map[string]any{"failCount": 2, "quorum": "majority", "certDays": 14}, "enabled": true, "site": domain})
			if err != nil {
				return err
			}
			x.Out["probe"] = text(created.Body, "check", "id")
			return nil
		},
		Undo: func(ctx context.Context, x *Exec) error {
			if x.Out["probe"] == "" {
				return nil
			}
			_, err := x.Do(ctx, "DELETE", "/api/v8/probe/checks/"+esc(x.Out["probe"]), nil)
			return err
		},
	}
}

func dbPath(x *Exec, rest string) string {
	return "/api/v8/hosts/" + esc(x.HostID) + "/database/" + rest
}

func dbEngine(x *Exec) string {
	if x.Facts.DBEngine == "" {
		return "mysql"
	}
	return x.Facts.DBEngine
}

// stepDatabase creates the database through the host's saved MySQL
// administrator connection.
func stepDatabase() Step {
	return Step{
		ID: "database", Title: T("创建数据库", "Create the database"), Kind: "create",
		Run: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "POST", dbPath(x, "databases"), map[string]any{"engine": dbEngine(x), "port": 3306, "credentialId": x.Facts.DBCred, "database": x.Values["database"], "confirm": true})
			if err == nil {
				x.Out["database"] = x.Values["database"]
			}
			return err
		},
		Undo: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "DELETE", dbPath(x, "databases/"+esc(x.Values["database"])), map[string]any{"engine": dbEngine(x), "port": 3306, "credentialId": x.Facts.DBCred, "confirm": true})
			return err
		},
	}
}

// stepDBUser creates the database user with a generated password, kept only
// in the panel's credential store (never in the run, the chat or a notice).
func stepDBUser() Step {
	return Step{
		ID: "dbuser", Title: T("创建数据库用户（口令存入凭据库）", "Create the database user (password kept in Credentials)"), Kind: "credential",
		Run: func(ctx context.Context, x *Exec) error {
			secret := password()
			stored, err := x.Do(ctx, "POST", "/api/v8/credentials", map[string]any{"username": x.Values["dbuser"], "password": secret})
			if err != nil {
				return err
			}
			x.Out["credential"] = text(stored.Body, "credential", "id")
			_, err = x.Do(ctx, "POST", dbPath(x, "users"), map[string]any{"engine": dbEngine(x), "port": 3306, "credentialId": x.Facts.DBCred, "user": x.Values["dbuser"], "password": secret, "database": x.Values["database"], "permission": "ALL PRIVILEGES", "confirm": true})
			if err == nil {
				x.Out["dbuser"] = x.Values["dbuser"]
			}
			return err
		},
		Undo: func(ctx context.Context, x *Exec) error {
			var first error
			if x.Out["dbuser"] != "" {
				_, first = x.Do(ctx, "DELETE", dbPath(x, "users/"+esc(x.Values["dbuser"])), map[string]any{"engine": dbEngine(x), "port": 3306, "credentialId": x.Facts.DBCred, "confirm": true})
			}
			if x.Out["credential"] != "" {
				if _, err := x.Do(ctx, "DELETE", "/api/v8/credentials/"+esc(x.Out["credential"]), nil); err != nil && first == nil {
					first = err
				}
			}
			return first
		},
	}
}

// stepMarketApp installs a Docker app from the market.
func stepMarketApp() Step {
	return Step{
		ID: "app", Title: T("从市场安装应用", "Install the app from the market"), Kind: "install",
		Skip: func(v Values, f Facts) bool { return f.MarketApps[v["app"]] },
		Why:  T("应用已安装，直接接入", "The app is installed already; it is put behind the site as it is"),
		Run: func(ctx context.Context, x *Exec) error {
			response, err := x.Do(ctx, "POST", "/api/v8/hosts/"+esc(x.HostID)+"/market/install", map[string]any{"appId": x.Values["app"], "version": "", "confirm": true})
			if err != nil {
				return err
			}
			if task := text(response.Body, "task", "id"); task != "" {
				x.Out["app.task"] = task
				return waitTask(ctx, x, "/api/v8/tasks/"+esc(task), 40*time.Minute)
			}
			return nil
		},
		Undo: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "POST", "/api/v8/hosts/"+esc(x.HostID)+"/market/uninstall", map[string]any{"appId": x.Values["app"], "version": "", "confirm": true, "purge": false})
			return err
		},
	}
}

// stepManagedApp runs a project (Java, Node, Python, Go) as a managed app.
func stepManagedApp() Step {
	return Step{
		ID: "app", Title: T("托管应用", "Run the project as a managed app"), Kind: "create",
		Run: func(ctx context.Context, x *Exec) error {
			port, _ := strconv.Atoi(x.Values["port"])
			_, err := x.Do(ctx, "POST", "/api/v8/hosts/"+esc(x.HostID)+"/managed-apps", map[string]any{"name": x.Values["name"], "kind": x.Values["runtime"], "dir": x.Values["dir"], "entry": x.Values["entry"], "command": x.Values["command"], "port": port, "description": "blueprint " + x.Values["domain"]})
			if err == nil {
				x.Out["app"] = x.Values["name"]
			}
			return err
		},
		Undo: func(ctx context.Context, x *Exec) error {
			_, err := x.Do(ctx, "POST", "/api/v8/hosts/"+esc(x.HostID)+"/managed-apps/"+esc(x.Values["name"])+"/delete", map[string]any{"confirm": x.Values["name"]})
			return err
		},
	}
}
