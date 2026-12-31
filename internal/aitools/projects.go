package aitools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

// project_write keeps what the assistant makes; project_deploy puts it on a
// host as a website in one confirmed step.

func projectChanges(arguments map[string]any) ([]ai.ProjectChange, error) {
	raw, _ := arguments["files"].([]any)
	changes := make([]ai.ProjectChange, 0, len(raw))
	for _, item := range raw {
		file, _ := item.(map[string]any)
		if file == nil {
			return nil, errors.New("each entry of files must be an object with path")
		}
		text := func(key string) string {
			value, _ := file[key].(string)
			return value
		}
		flag := func(key string) bool {
			value, _ := file[key].(bool)
			return value
		}
		change := ai.ProjectChange{Path: text("path"), Content: text("content"), Append: flag("append"), Old: text("old"), New: text("new"), Delete: flag("delete")}
		changes = append(changes, change)
	}
	return changes, nil
}

func projectView(project ai.Project) map[string]any {
	files := make([]map[string]any, 0, len(project.Files))
	for _, file := range project.Files {
		files = append(files, map[string]any{"path": file.Path, "size": file.Size})
	}
	return map[string]any{"projectId": project.ID, "project": project.Name, "title": project.Title, "size": project.Size, "files": files}
}

func (d *Deps) projectWrite(ctx context.Context, call ai.LocalCall) (any, error) {
	if !d.definitions && (d.AI == nil) {
		return nil, ai.ErrUnavailable
	}
	changes, err := projectChanges(call.Arguments)
	if err != nil {
		return nil, err
	}
	project, err := d.AI.ProjectApply(ctx, call.UserID, arg(call.Arguments, "project"), truncate(arg(call.Arguments, "title"), 120), changes)
	if err != nil {
		return nil, err
	}
	view := projectView(project)
	if len(project.Pruned) > 0 {
		view["pruned"] = project.Pruned
		view["prunedNote"] = "项目数达到上限，最旧的这些项目已被移除"
	}
	// Read the project back by its id, so the answer proves the save and
	// names the identifier a later conversation finds it by (audit F-06).
	readBack, err := d.AI.Project(ctx, call.UserID, project.ID, true)
	if err != nil {
		view["verified"] = false
		view["verifyError"] = err.Error()
		return view, nil
	}
	view["verified"], view["mismatches"] = verifyProjectWrite(changes, readBack)
	view["readWith"] = map[string]any{"tool": "project_read", "project": project.ID}
	view["note"] = "以后用 projectId 读取（project 名也可以）；标题只用于显示。告诉用户时同时给出 projectId 和文件路径。"
	return view, nil
}

// verifyProjectWrite checks the read-back project against what this call
// wrote: deleted files are gone, whole-content writes match, the rest exist.
func verifyProjectWrite(changes []ai.ProjectChange, project ai.Project) (bool, []string) {
	files := map[string]string{}
	for _, file := range project.Files {
		files[file.Path] = file.Content
	}
	final := map[string]ai.ProjectChange{}
	order := []string{}
	for _, change := range changes {
		clean, err := ai.CleanProjectPath(change.Path)
		if err != nil {
			continue
		}
		if _, seen := final[clean]; !seen {
			order = append(order, clean)
		}
		if previous, ok := final[clean]; ok && change.Append && !previous.Delete && previous.Old == "" && !previous.Append {
			previous.Content += change.Content
			final[clean] = previous
			continue
		}
		final[clean] = change
	}
	mismatches := []string{}
	for _, file := range order {
		change := final[file]
		content, exists := files[file]
		switch {
		case change.Delete && exists:
			mismatches = append(mismatches, file+"：应已删除，但仍在")
		case change.Delete:
		case !exists:
			mismatches = append(mismatches, file+"：读回时不存在")
		case change.Old == "" && !change.Append && content != change.Content:
			mismatches = append(mismatches, file+"：读回内容与写入不一致")
		}
	}
	return len(mismatches) == 0, mismatches
}

func (d *Deps) projectRead(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, ai.ErrUnavailable
	}
	file := arg(call.Arguments, "path")
	project, err := d.AI.Project(ctx, call.UserID, arg(call.Arguments, "project"), file != "")
	if errors.Is(err, ai.ErrProjectNotFound) {
		// Say what does exist, so a wrong name is not taken for a lost project.
		known := []map[string]any{}
		if list, listErr := d.AI.ProjectSummaries(ctx, call.UserID, 20); listErr == nil {
			for _, item := range list {
				known = append(known, map[string]any{"projectId": item.ID, "project": item.Name, "title": item.Title, "updatedAt": item.UpdatedAt})
			}
		}
		return map[string]any{"found": false, "project": arg(call.Arguments, "project"), "projects": known, "hint": "没有这个项目。按 projectId、项目名或标题查找；下面是最近的项目。项目超过上限时最旧的会被移除。"}, nil
	}
	if err != nil {
		return nil, err
	}
	if file == "" {
		return projectView(project), nil
	}
	clean, err := ai.CleanProjectPath(file)
	if err != nil {
		return nil, err
	}
	for _, item := range project.Files {
		if item.Path == clean {
			result := map[string]any{"project": project.Name, "path": clean, "size": item.Size}
			// A large file is read a range of lines at a time.
			if start, count := intArg(call.Arguments, "startLine", 0, 0, 1<<30), intArg(call.Arguments, "lines", 0, 0, 2000); start > 0 || count > 0 {
				lines := strings.Split(item.Content, "\n")
				start = max(start, 1)
				if count == 0 {
					count = 400
				}
				start = min(start, len(lines)+1)
				end := min(start-1+count, len(lines))
				result["startLine"], result["endLine"], result["totalLines"] = start, end, len(lines)
				result["content"] = strings.Join(lines[start-1:end], "\n")
				return result, nil
			}
			if runes := []rune(item.Content); len(runes) > 60000 {
				result["content"], result["truncated"] = string(runes[:60000]), true
			} else {
				result["content"] = item.Content
			}
			return result, nil
		}
	}
	return nil, fmt.Errorf("%s is not in this project", clean)
}

type deployPlan struct {
	hostID, domain, root, webRoot, proxy string
	port                                 int
	project                              ai.Project
	siteExists, installNginx             bool
}

func safeProjectRoot(value string) bool {
	clean := path.Clean(value)
	if clean != value || !path.IsAbs(value) {
		return false
	}
	for _, prefix := range []string{"/var/www/", "/opt/server-panel/www/", "/srv/"} {
		if strings.HasPrefix(value, prefix) && len(value) > len(prefix) {
			return true
		}
	}
	return false
}

func (d *Deps) planDeploy(ctx context.Context, call ai.LocalCall) (deployPlan, error) {
	var plan deployPlan
	if d.AI == nil || d.Operations == nil || d.Exec == nil || d.Hosts == nil {
		return plan, ai.ErrUnavailable
	}
	hostID, err := hostArg(call)
	if err != nil {
		return plan, err
	}
	if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
		return plan, err
	}
	host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	if err != nil {
		return plan, hosts.ErrDenied
	}
	if strings.Contains(strings.ToLower(host.OS), "windows") {
		return plan, errors.New("project_deploy works on Linux hosts; on a Windows host write the files with host_exec and create the site with host_change")
	}
	project, err := d.AI.Project(ctx, call.UserID, arg(call.Arguments, "project"), true)
	if err != nil {
		return plan, err
	}
	if len(project.Files) == 0 {
		return plan, errors.New("this project has no files yet")
	}
	plan = deployPlan{hostID: hostID, domain: arg(call.Arguments, "domain"), root: arg(call.Arguments, "root"), proxy: arg(call.Arguments, "proxy"), port: intArg(call.Arguments, "port", 0, 0, 65535), project: project}
	if plan.root == "" {
		plan.root = "/var/www/" + plan.domain
	}
	if !safeProjectRoot(plan.root) {
		return plan, fmt.Errorf("root %q must be a directory under /var/www/, /opt/server-panel/www/ or /srv/", plan.root)
	}
	plan.webRoot = plan.root
	if public := strings.Trim(arg(call.Arguments, "publicDir"), "/"); public != "" {
		clean, err := ai.CleanProjectPath(public)
		if err != nil {
			return plan, err
		}
		plan.webRoot = path.Join(plan.root, clean)
	}
	site := protocol.OperationRequest{Area: "website", Action: "create", Domain: plan.domain, Root: plan.webRoot, Proxy: plan.proxy, Port: plan.port, Confirm: true}
	if err := operations.ValidateRequest(site); err != nil && err != operations.ErrConfirmation {
		return plan, fmt.Errorf("domain, root, proxy or port is not valid: %w", err)
	}
	listing, err := d.Operations.Run(ctx, d.user(call), hostID, protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil {
		return plan, fmt.Errorf("could not read the host's websites: %w", err)
	}
	plan.siteExists, plan.installNginx, err = readWebsiteListing(listing.Output, plan.domain)
	return plan, err
}

func (plan deployPlan) address() string {
	if plan.port > 0 && plan.port != 80 {
		return fmt.Sprintf("http://%s:%d/", plan.domain, plan.port)
	}
	return "http://" + plan.domain + "/"
}

func (d *Deps) prepareDeploy(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	plan, err := d.planDeploy(ctx, call)
	if err != nil {
		return "", nil, err
	}
	arguments := make(map[string]any, len(call.Arguments)+1)
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	// What is approved is this version of the project.
	arguments["expectedVersion"] = projectVersion(plan.project)
	lines := []string{fmt.Sprintf("部署项目「%s」到网站 %s", plan.project.Title, plan.address()), "目录：" + plan.root}
	if plan.webRoot != plan.root {
		lines = append(lines, "网站根目录："+plan.webRoot)
	}
	if plan.proxy != "" {
		lines = append(lines, "反向代理到："+plan.proxy)
	}
	if plan.installNginx {
		lines = append(lines, "这台主机还没有 nginx，会先安装")
	}
	if plan.siteExists {
		lines = append(lines, "这个网站已存在：配置会被覆盖，同名文件会被替换")
	}
	names := make([]string, 0, 12)
	for index, file := range plan.project.Files {
		if index == 12 {
			names = append(names, fmt.Sprintf("…共 %d 个文件", len(plan.project.Files)))
			break
		}
		names = append(names, file.Path)
	}
	lines = append(lines, fmt.Sprintf("文件（%d KB）：%s", (plan.project.Size+1023)/1024, strings.Join(names, "、")))
	if reason := arg(call.Arguments, "reason"); reason != "" {
		lines = append(lines, "原因："+truncate(reason, 200))
	}
	return strings.Join(lines, "\n"), arguments, nil
}

func projectVersion(project ai.Project) string {
	hash := sha256.New()
	for _, file := range project.Files {
		hash.Write([]byte(file.Path + "\x00" + file.Content + "\x00"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func projectArchive(project ai.Project) ([]byte, error) {
	var out bytes.Buffer
	zipper := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipper)
	for _, file := range project.Files {
		if err := archive.WriteHeader(&tar.Header{Name: file.Path, Mode: 0o644, Size: int64(len(file.Content)), Typeflag: tar.TypeReg, ModTime: time.Now()}); err != nil {
			return nil, err
		}
		if _, err := archive.Write([]byte(file.Content)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := zipper.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

const deployChunk = 90 << 10

// uploadProject unpacks the project into its directory on the host. The archive
// travels in pieces, each small enough for the file channel, and only lands if
// it arrived whole.
func (d *Deps) uploadProject(ctx context.Context, user hosts.User, plan deployPlan) error {
	archive, err := projectArchive(plan.project)
	if err != nil {
		return err
	}
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	staging := "/tmp/.sp-deploy-" + hex.EncodeToString(buffer)
	if out, err := d.Exec.RunRoot(ctx, user, plan.hostID, "umask 077 && mkdir "+staging, 30*time.Second); err != nil || out.ExitCode != 0 {
		return fmt.Errorf("could not prepare the upload on the host: %s", deployFailure(out, err))
	}
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = d.Exec.RunRoot(cleanupCtx, user, plan.hostID, "rm -rf -- "+staging, 25*time.Second)
	}
	defer cleanup()
	for index, offset := 0, 0; offset < len(archive); index, offset = index+1, offset+deployChunk {
		end := min(offset+deployChunk, len(archive))
		if err := d.Exec.WriteFile(ctx, user, plan.hostID, fmt.Sprintf("%s/part-%05d", staging, index), archive[offset:end]); err != nil {
			return fmt.Errorf("upload failed: %w", err)
		}
	}
	sum := sha256.Sum256(archive)
	root := quoteShell(plan.root)
	command := "set -e; S=; [ \"$(id -u)\" = 0 ] || S='sudo -n'; cd " + staging + "; cat part-* > site.tgz; " +
		"[ \"$(sha256sum site.tgz | cut -d' ' -f1)\" = " + hex.EncodeToString(sum[:]) + " ] || { echo 'the upload arrived damaged' >&2; exit 1; }; " +
		"$S mkdir -p -- " + root + "; $S tar -xzf site.tgz -C " + root + " --no-same-owner; $S chmod -R u=rwX,go=rX -- " + root
	out, err := d.Exec.RunRoot(ctx, user, plan.hostID, command, 120*time.Second)
	if err != nil || out.ExitCode != 0 {
		return fmt.Errorf("unpacking on the host failed: %s", deployFailure(out, err))
	}
	return nil
}

func deployFailure(out hostexec.Result, err error) string {
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(truncate(out.Output, 300))
}

func quoteShell(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func (d *Deps) projectDeploy(ctx context.Context, call ai.LocalCall) (any, error) {
	plan, err := d.planDeploy(ctx, call)
	if err != nil {
		return nil, err
	}
	if expected := arg(call.Arguments, "expectedVersion"); expected != "" && expected != projectVersion(plan.project) {
		return nil, errors.New("the project changed after this deployment was approved; nothing was deployed")
	}
	user := d.user(call)
	if plan.installNginx {
		if _, err := d.Operations.Run(ctx, user, plan.hostID, protocol.OperationRequest{Area: "website", Action: "install", Confirm: true}); err != nil {
			return nil, fmt.Errorf("installing nginx failed: %w", err)
		}
	}
	// The site comes first: it fails on a taken port or a bad name with nothing
	// else changed, and it makes the directory with the right owner.
	site := protocol.OperationRequest{Area: "website", Action: "create", Domain: plan.domain, Root: plan.webRoot, Proxy: plan.proxy, Port: plan.port, Confirm: true}
	if _, err := d.Operations.Run(ctx, user, plan.hostID, site); err != nil {
		return nil, fmt.Errorf("creating the site failed, no files were uploaded: %w", err)
	}
	if err := d.uploadProject(ctx, user, plan); err != nil {
		return nil, err
	}
	result := map[string]any{"hostId": plan.hostID, "domain": plan.domain, "url": plan.address(), "root": plan.root, "files": len(plan.project.Files), "projectId": plan.project.ID, "project": plan.project.Name}
	port := plan.port
	if port == 0 {
		port = 80
	}
	check := fmt.Sprintf("curl -s -o /dev/null -m 10 -w '%%{http_code}' -H %s http://127.0.0.1:%d/", quoteShell("Host: "+plan.domain), port)
	out, err := d.Exec.Run(ctx, user, plan.hostID, check, 20*time.Second)
	code := strings.TrimSpace(out.Output)
	result["httpStatus"] = code
	switch {
	case err != nil || out.ExitCode != 0:
		result["verified"] = false
		result["note"] = "the site was created but could not be checked from the host"
	case plan.proxy != "":
		result["verified"] = code != "502" && code != "504"
		if code == "502" || code == "504" {
			result["note"] = "the site is up and waiting for its backend, which is not running yet"
		}
	default:
		result["verified"] = strings.HasPrefix(code, "2") || strings.HasPrefix(code, "3")
	}
	result["reachability"] = "checked from the host itself; if the address does not open from outside, check the host firewall, the cloud security group and the domain's DNS"
	if d.Audit != nil {
		audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.project_deploy", HostID: plan.hostID, Target: plan.domain, Outcome: "success", Message: fmt.Sprintf("%s: %d files to %s", plan.project.Name, len(plan.project.Files), plan.root)})
	}
	return result, nil
}

func (d *Deps) projectTools(operator bool) []ai.LocalTool {
	if !d.definitions && d.AI == nil {
		return nil
	}
	file := map[string]any{"type": "object", "properties": map[string]any{
		"path":    str("项目内的相对路径，例如 index.html、src/app.js"),
		"content": str("文件内容（文本）。新建或整体替换时使用"),
		"append":  map[string]any{"type": "boolean", "description": "把 content 接到文件末尾，用于分段写大文件"},
		"old":     str("改动已有文件时，要替换的原文（必须只出现一次）"),
		"new":     str("替换后的文本，和 old 一起用"),
		"delete":  map[string]any{"type": "boolean", "description": "删除这个文件"},
	}, "required": []string{"path"}}
	tools := []ai.LocalTool{
		{Name: "project_write", ReadOnly: true, Description: "把生成的网站、应用或其他多文件作品保存成项目（保存在面板，不碰任何主机）。用户可以在对话里预览和下载。同一 project 名继续写就是修改；可多次调用；任何文件出错则这次调用全部不生效。文本文件，单文件上限 1 MiB，项目上限 5 MiB。", Parameters: object(map[string]any{
			"project": str("项目名，简短，例如 coffee-shop"),
			"title":   str("给用户看的标题（可选）"),
			"files":   map[string]any{"type": "array", "description": "这次写入或改动的文件", "items": file},
		}, "project", "files"), Run: d.projectWrite},
		{Name: "project_read", ReadOnly: true, Description: "查看项目：不带 path 列出文件，带 path 读取文件内容。修改已有项目前先读。", Parameters: object(map[string]any{
			"project":   str("项目名或 id"),
			"path":      str("要读取的文件（可选）"),
			"startLine": integer("大文件按行读：从第几行开始（从 1 起，可选）"),
			"lines":     integer("和 startLine 一起用：读多少行，默认 400"),
		}, "project"), Run: d.projectRead},
	}
	if operator && (d.definitions || d.Operations != nil && d.Exec != nil) {
		tools = append(tools, ai.LocalTool{
			Name: "project_deploy", ReadOnly: false, Risk: "L2",
			Description: "把项目部署成主机上的网站（Linux），一步完成：需要时安装 nginx、建站、上传全部文件、从主机上验证。用户确认一次即可。静态站只需 project 和 domain；有后端时 proxy 指向后端地址，然后用 plan_submit 安装依赖并启动后端。前端在子目录时用 publicDir。",
			Parameters: object(map[string]any{
				"hostId":    str(hostIDHelp),
				"project":   str("项目名或 id"),
				"domain":    str("网站域名；没有域名时填主机 IP"),
				"port":      integer("监听端口，默认 80；80 被占用或用 IP 访问时换一个，例如 8081"),
				"root":      str("文件放到哪个目录，默认 /var/www/<domain>"),
				"publicDir": str("网站根目录相对项目的子目录，例如 public（可选）"),
				"proxy":     str("反向代理目标，例如 http://127.0.0.1:3000（可选）"),
				"reason":    str("操作原因，展示给用户"),
			}, "project", "domain"),
			Prepare: d.prepareDeploy,
			Run:     d.projectDeploy,
		})
	}
	return tools
}
