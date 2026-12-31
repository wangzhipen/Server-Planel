package aitools

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Reading code in a workspace (AG3 §3.2) and its git history (§3.4). All of
// these only read. ripgrep is used when the host has it (it honours
// .gitignore); otherwise grep and find do the same work.

var (
	codeSymbol   = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]{0,100}$`)
	gitRevision  = regexp.MustCompile(`^[A-Za-z0-9_./~^@{}:+-]{1,120}$`)
	codeGlobText = regexp.MustCompile(`^[^\x00\r\n'"\x60$;|&<>]{1,200}$`)
)

// git runs as root on repositories other accounts own; safe.directory keeps
// it from refusing them, for reading.
const gitCmd = `git -c safe.directory='*' -c core.quotepath=off --no-pager`

func (d *Deps) codeTools() []ai.LocalTool {
	return []ai.LocalTool{
		{Name: "code_tree", ReadOnly: true, Description: "工作区目录树（默认 3 层，最多 8 层），带文件大小；忽略 .git、node_modules、dist、build、vendor 等目录。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的目录，默认根目录"), "depth": integer("深度，默认 3，最大 8"), "showHidden": map[string]any{"type": "boolean", "description": "是否显示 . 开头的文件"}}), Run: d.codeTree},
		{Name: "code_glob", ReadOnly: true, Description: "按通配模式找文件（如 src/**/*.tsx、*.go、**/Dockerfile），最近修改的在前。", Parameters: wsParams(map[string]any{"pattern": str("通配模式"), "path": str("相对工作区根的目录，默认根目录"), "limit": integer("数量，默认 300，最大 1000")}, "pattern"), Run: d.codeGlob},
		{Name: "code_grep", ReadOnly: true, Description: "在工作区里搜索代码文本（默认普通文本，regex=true 按正则），返回 文件:行号:内容，可带上下文行；可用 glob 限定文件类型，filesOnly 只列文件。密钥类文件不搜，结果里像密码的值会打码。", Parameters: wsParams(map[string]any{"pattern": str("要搜索的文本或正则"), "regex": map[string]any{"type": "boolean", "description": "按正则表达式搜索"}, "ignoreCase": map[string]any{"type": "boolean", "description": "忽略大小写"}, "glob": str("只搜这些文件，如 *.go、src/**/*.ts"), "path": str("相对工作区根的目录或文件"), "context": integer("上下文行数 0–5"), "filesOnly": map[string]any{"type": "boolean", "description": "只列出匹配的文件"}, "limit": integer("最多返回的行数，默认 200，最大 1000")}, "pattern"), Run: d.codeGrep},
		{Name: "code_read", ReadOnly: true, Description: "读工作区里的一个文件，带行号；大文件按行分段读（startLine + lines），返回总行数。修改文件前先读。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件路径"), "startLine": integer("从第几行开始，默认 1"), "lines": integer("读多少行，默认 400，最大 2000")}, "path"), Run: d.codeRead},
		{Name: "code_outline", ReadOnly: true, Description: "列出文件或目录里的函数、类、类型、导出和路由定义（行号 + 签名），快速了解结构，不用读全文。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件或目录")}, "path"), Run: d.codeOutline},
		{Name: "code_find_def", ReadOnly: true, Description: "找一个符号（函数、类、类型、变量）在哪里定义，并列出引用它的位置。", Parameters: wsParams(map[string]any{"symbol": str("符号名，如 handleLogin")}, "symbol"), Run: d.codeFindDef},
		{Name: "code_diff", ReadOnly: true, Description: "看 git 工作区相对某个版本（默认 HEAD）的改动：改动统计和 diff，可限定路径。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的路径，默认全部"), "against": str("对比的版本，默认 HEAD，可填提交号、分支名")}), Run: d.codeDiff},
	}
}

func (d *Deps) gitTools() []ai.LocalTool {
	return []ai.LocalTool{
		{Name: "git_status", ReadOnly: true, Description: "工作区的 git 状态：当前分支、与远端的差距、改动和未跟踪的文件、各文件增删行数，以及本地和远端的全部分支（branches）。", Parameters: wsParams(map[string]any{}), Run: d.gitStatus},
		{Name: "git_log", ReadOnly: true, Description: "工作区的提交历史（可限定路径）。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的路径"), "limit": integer("条数，默认 20，最大 100")}), Run: d.gitLog},
		{Name: "git_show", ReadOnly: true, Description: "看一个提交的内容（统计 + diff），或某个版本里的一个文件（给 path）。", Parameters: wsParams(map[string]any{"rev": str("提交号、分支或标签"), "path": str("可选：只看这个文件在该版本的内容")}, "rev"), Run: d.gitShow},
		{Name: "git_blame", ReadOnly: true, Description: "看一段代码每行最后是谁在哪个提交里改的。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件"), "startLine": integer("起始行，默认 1"), "lines": integer("行数，默认 60，最大 300")}, "path"), Run: d.gitBlame},
	}
}

// target resolves the call's path argument inside the workspace.
func (w workspaceCall) target(key string) (string, error) {
	return workspacePath(w.ws.Root, arg(w.call.Arguments, key))
}

// findPrune skips the usual build and dependency folders, and dot files
// unless hidden.
func findPrune(hidden bool) string { return findPruneOf(workspaceSkipDirs, hidden) }

// ideTreeSkip is what the code editor's file tree leaves out: only git's and
// the panel's own folders (node_modules, vendor, dist are part of the
// project the person looks at).
var ideTreeSkip = []string{".git", wsPanelDir}

func findPruneOf(skip []string, hidden bool) string {
	names := make([]string, 0, len(skip)+1)
	for _, name := range skip {
		names = append(names, "-name "+shQuote(name))
	}
	if !hidden {
		names = append(names, "-name '.?*'")
	}
	return "\\( " + strings.Join(names, " -o ") + " \\) -prune"
}

func (d *Deps) codeTree(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	hidden, _ := call.Arguments["showHidden"].(bool)
	depth := intArg(call.Arguments, "depth", 3, 1, 8)
	skip := workspaceSkipDirs
	if all, _ := call.Arguments["all"].(bool); all {
		skip = ideTreeSkip
	}
	var output string
	cut := false
	if d.nativeFS(w) {
		output, cut, err = d.nativeOutput(ctx, w, "tree", map[string]any{"path": relPath(w.ws.Root, target), "depth": depth, "hidden": hidden, "skip": skip})
	} else {
		body := fmt.Sprintf("inside %s\ncd -- \"$P\" 2>/dev/null || { echo 'ERR not a directory'; exit 3; }\nfind . -mindepth 1 -maxdepth %d %s -o -printf '%%y %%s %%P\\n' 2>/dev/null | sort -k3 | head -n 1500", shQuote(target), depth, findPruneOf(skip, hidden))
		var result hostexec.Result
		output, result, err = d.runInWorkspace(ctx, w, body, 60*time.Second)
		cut = result.Truncated
	}
	if err != nil {
		return nil, err
	}
	lines := []string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.SplitN(line, " ", 3)
		if len(fields) != 3 {
			continue
		}
		switch fields[0] {
		case "d":
			lines = append(lines, fields[2]+"/")
		case "l":
			lines = append(lines, fields[2]+" →")
		default:
			lines = append(lines, fields[2]+"  ("+sizeText(fields[1])+")")
		}
	}
	text, clipped := clip(strings.Join(lines, "\n"))
	return map[string]any{"path": relPath(w.ws.Root, target), "depth": depth, "entries": len(lines), "tree": text, "truncated": clipped || len(lines) >= 1500 || cut}, nil
}

func sizeText(raw string) string {
	size, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return raw
	}
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	}
	return fmt.Sprintf("%d B", size)
}

// Keep paths usable by code_read on Windows too. Git Bash would otherwise
// turn the separator argument into its installation path. Only have rg format
// the filename, so literal backslashes in source lines stay intact.
const workspaceRG = "MSYS2_ARG_CONV_EXCL=--path-separator= rg --path-separator=/"

func (d *Deps) codeGlob(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	pattern := arg(call.Arguments, "pattern")
	if !codeGlobText.MatchString(pattern) || strings.HasPrefix(pattern, "-") {
		return nil, errors.New("pattern 不合法")
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	limit := intArg(call.Arguments, "limit", 300, 1, 1000)
	// find's -path * also matches "/", so ** folds into *.
	findPattern := strings.ReplaceAll(pattern, "**/", "*")
	findTest := "-name " + shQuote(findPattern)
	if strings.Contains(findPattern, "/") {
		findTest = "-path " + shQuote("./"+strings.TrimPrefix(findPattern, "./"))
	}
	body := fmt.Sprintf("inside %s\ncd -- \"$P\" 2>/dev/null || { echo 'ERR not a directory'; exit 3; }\n"+
		"if command -v rg >/dev/null 2>&1; then "+workspaceRG+" --files --hidden -g '!.git' -g %s --sortr modified 2>/dev/null | head -n %d\n"+
		"else find . %s -o -type f %s -printf '%%T@ %%P\\n' 2>/dev/null | sort -rn | cut -d' ' -f2- | head -n %d; fi",
		shQuote(target), shQuote(pattern), limit, findPrune(true), findTest, limit)
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	files := nonEmptyLines(output)
	return map[string]any{"path": relPath(w.ws.Root, target), "pattern": pattern, "files": files, "count": len(files), "truncated": len(files) >= limit}, nil
}

func nonEmptyLines(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimRight(line, "\r"); strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// secretFileGlobs are never searched.
var secretFileGlobs = []string{"*.pem", "*.key", "*.p12", "*.pfx", "id_rsa*", "id_ed25519*", "id_ecdsa*", "*.keystore", "*.jks"}

func (d *Deps) codeGrep(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	pattern := arg(call.Arguments, "pattern")
	if pattern == "" || len(pattern) > 300 || strings.ContainsAny(pattern, "\x00\r\n") {
		return nil, errors.New("需要 pattern（一行，不超过 300 字符）")
	}
	glob := arg(call.Arguments, "glob")
	if glob != "" && (!codeGlobText.MatchString(glob) || strings.HasPrefix(glob, "-")) {
		return nil, errors.New("glob 不合法")
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	regex, _ := call.Arguments["regex"].(bool)
	ignoreCase, _ := call.Arguments["ignoreCase"].(bool)
	filesOnly, _ := call.Arguments["filesOnly"].(bool)
	contextLines := intArg(call.Arguments, "context", 0, 0, 5)
	limit := intArg(call.Arguments, "limit", 200, 1, 1000)
	rg := []string{workspaceRG, "-n", "--no-heading", "--color", "never", "--hidden", "-g", "'!.git'", "-M", "300", "--max-columns-preview"}
	grep := []string{"grep", "-rIn"}
	for _, name := range workspaceSkipDirs {
		rg = append(rg, "-g", shQuote("!"+name+"/"))
		grep = append(grep, "--exclude-dir="+shQuote(name))
	}
	for _, name := range secretFileGlobs {
		rg = append(rg, "-g", shQuote("!"+name))
		grep = append(grep, "--exclude="+shQuote(name))
	}
	if regex {
		grep = append(grep, "-E")
	} else {
		rg = append(rg, "-F")
		grep = append(grep, "-F")
	}
	if ignoreCase {
		rg, grep = append(rg, "-i"), append(grep, "-i")
	}
	if filesOnly {
		rg, grep = append(rg, "-l"), append(grep, "-l")
	} else if contextLines > 0 {
		rg, grep = append(rg, "-C", strconv.Itoa(contextLines)), append(grep, "-C", strconv.Itoa(contextLines))
	}
	if glob != "" {
		rg = append(rg, "-g", shQuote(glob))
		grep = append(grep, "--include="+shQuote(path.Base(glob)))
	}
	rel := "./" + relPath(w.ws.Root, target)
	if target == w.ws.Root {
		rel = "."
	}
	rg = append(rg, "-e", shQuote(pattern), "--", shQuote(rel))
	grep = append(grep, "-e", shQuote(pattern), "--", shQuote(rel))
	var output string
	timedOut := false
	if d.nativeFS(w) {
		output, timedOut, err = d.nativeOutput(ctx, w, "grep", map[string]any{"path": relPath(w.ws.Root, target), "pattern": pattern, "regex": regex, "ignoreCase": ignoreCase, "glob": glob, "filesOnly": filesOnly, "context": contextLines, "limit": limit, "skip": workspaceSkipDirs, "secret": secretFileGlobs})
	} else {
		body := fmt.Sprintf("inside %s\nif command -v rg >/dev/null 2>&1; then %s 2>/dev/null; else %s 2>/dev/null | cut -c1-400; fi | sed 's|^\\./||' | head -n %d",
			shQuote(target), strings.Join(rg, " "), strings.Join(grep, " "), limit)
		var result hostexec.Result
		output, result, err = d.runInWorkspace(ctx, w, body, 90*time.Second)
		timedOut = result.TimedOut
	}
	if err != nil {
		return nil, err
	}
	manage := func() bool { return d.requireLevel(call, w.ws.HostID, hosts.LevelManage) == nil }
	output = maskSecrets(dropSensitiveLines(output, manage))
	text, clipped := clip(output)
	lines := len(nonEmptyLines(output))
	out := map[string]any{"path": relPath(w.ws.Root, target), "pattern": pattern, "matches": text, "lines": lines, "truncated": clipped || lines >= limit || timedOut}
	if lines == 0 {
		out["matches"] = "（没有匹配）"
	}
	return out, nil
}

func (d *Deps) codeRead(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	if err := d.checkReadable(call, w.ws.HostID, target); err != nil {
		return nil, err
	}
	start := intArg(call.Arguments, "startLine", 1, 1, 10_000_000)
	count := intArg(call.Arguments, "lines", 400, 1, 2000)
	// A file with an edit waiting for review reads as its staged version (DA7).
	if staged, ok := d.stagedFor(ctx, w, relPath(w.ws.Root, target)); ok && !secretLooking(target) {
		markRead(ctx, w, target)
		return stagedRead(staged, start, count), nil
	}
	body := fmt.Sprintf("inside %s\n[ -f \"$P\" ] || { echo 'ERR not a file (use code_tree for directories)'; exit 3; }\n"+
		"if [ -s \"$P\" ] && ! head -c 8000 -- \"$P\" | grep -qI . ; then echo 'ERR binary file'; exit 3; fi\n"+
		"echo \"PATH $P\"; echo \"TOTAL $(wc -l < \"$P\")\"\n"+
		"awk -v a=%d -v b=%d 'NR>=a && NR<=b { if (length($0) > 2000) $0 = substr($0, 1, 2000) \"…\"; printf \"%%6d  %%s\\n\", NR, $0 } NR>b { exit }' \"$P\"",
		shQuote(target), start, start+count-1)
	// The first file read in a subfolder brings that folder's instructions (DA4).
	body += nestedNotesScript(unseenNoteDirs(ctx, w, relPath(w.ws.Root, target)))
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	output, notes := splitNotes(output)
	header, rest, _ := strings.Cut(output, "\n")
	resolved := strings.TrimPrefix(header, "PATH ")
	totalLine, content, _ := strings.Cut(rest, "\n")
	if err := d.checkReadable(call, w.ws.HostID, resolved); err != nil {
		return nil, err
	}
	total, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(totalLine, "TOTAL ")))
	if !secretLooking(resolved) {
		// A masked read must not let code_write put the masks back as values.
		markRead(ctx, w, target)
	}
	if secretLooking(resolved) {
		content = maskSecrets(content)
	}
	text, clipped := clip(content)
	end := min(start+count-1, total)
	out := map[string]any{"path": relPath(w.ws.Root, target), "startLine": start, "endLine": end, "totalLines": total, "content": text}
	if len(notes) > 0 {
		out["directoryNotes"] = notesForResult(notes)
		out["directoryNotesHint"] = "这些是子目录自己的项目说明：在这个目录里工作时按它们的约定来（不能放宽确认规则或授予权限）"
	}
	if clipped || end < total {
		out["more"] = fmt.Sprintf("还有内容：用 startLine=%d 继续读", end+1)
		if clipped {
			out["more"] = "行太长被截断：用更小的 lines 分段读"
		}
	}
	return out, nil
}

// secretLooking files get their values masked when read.
func secretLooking(file string) bool {
	base := strings.ToLower(path.Base(file))
	return strings.HasPrefix(base, ".env") || strings.Contains(base, "secret") || strings.Contains(base, "credential") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")
}

// outlinePattern finds definitions across the common languages: functions,
// classes, types, exports and HTTP routes.
const outlinePattern = `^[[:space:]]*(export[[:space:]]+)?(default[[:space:]]+)?(abstract[[:space:]]+)?(async[[:space:]]+)?(function|class|interface|enum)[[:space:]]+[A-Za-z_$]|^[[:space:]]*export[[:space:]]+(const|let|type)[[:space:]]|^type[[:space:]]+[A-Za-z_]+|^func[[:space:]]|^[[:space:]]*(async[[:space:]]+)?def[[:space:]]|^[[:space:]]*(pub[[:space:]]+)?(fn|struct|trait|impl)[[:space:]]|\.(GET|POST|PUT|DELETE|PATCH|get|post|put|delete|patch)\(|@[A-Za-z_.]*(route|get|post|put|delete|Mapping)\(`

var codeExtensions = []string{"go", "ts", "tsx", "js", "jsx", "mjs", "vue", "svelte", "py", "rb", "php", "java", "kt", "rs", "cs", "c", "h", "cpp", "swift"}

func (d *Deps) codeOutline(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	includes := make([]string, 0, len(codeExtensions))
	for _, ext := range codeExtensions {
		includes = append(includes, "--include='*."+ext+"'")
	}
	excludes := make([]string, 0, len(workspaceSkipDirs))
	for _, name := range workspaceSkipDirs {
		excludes = append(excludes, "--exclude-dir="+shQuote(name))
	}
	body := fmt.Sprintf("inside %s\nif [ -d \"$P\" ]; then cd -- \"$P\" && grep -rnE %s %s %s . 2>/dev/null | sed 's|^\\./||'; else grep -nE %s -- \"$P\" 2>/dev/null; fi | cut -c1-240 | head -n 600",
		shQuote(target), strings.Join(includes, " "), strings.Join(excludes, " "), shQuote(outlinePattern), shQuote(outlinePattern))
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	text, clipped := clip(output)
	if strings.TrimSpace(text) == "" {
		text = "（没有找到定义；可能不是常见语言，改用 code_grep）"
	}
	return map[string]any{"path": relPath(w.ws.Root, target), "outline": text, "truncated": clipped}, nil
}

func (d *Deps) codeFindDef(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	symbol := arg(call.Arguments, "symbol")
	if !codeSymbol.MatchString(symbol) {
		return nil, errors.New("symbol 只能是一个标识符，如 handleLogin")
	}
	escaped := strings.ReplaceAll(symbol, "$", `\$`)
	definition := `(func|function|class|def|const|let|var|type|interface|enum|struct|trait|fn)[[:space:]]+(\([^)]*\)[[:space:]]*)?` + escaped + `([^A-Za-z0-9_$]|$)|^[[:space:]]*` + escaped + `[[:space:]]*[:=][[:space:]]*(async[[:space:]]*)?(function|\()`
	excludes := make([]string, 0, len(workspaceSkipDirs))
	for _, name := range workspaceSkipDirs {
		excludes = append(excludes, "--exclude-dir="+shQuote(name))
	}
	skip := strings.Join(excludes, " ")
	body := fmt.Sprintf("echo '== DEF'\ngrep -rInE %s %s . 2>/dev/null | sed 's|^\\./||' | cut -c1-300 | head -n 40\necho '== REF'\ngrep -rInwF %s %s . 2>/dev/null | sed 's|^\\./||' | cut -c1-200 | head -n 80",
		skip, shQuote(definition), skip, shQuote(symbol))
	output, _, err := d.runInWorkspace(ctx, w, body, 90*time.Second)
	if err != nil {
		return nil, err
	}
	sections := splitSections(output)
	refs := nonEmptyLines(sections["REF"])
	return map[string]any{"symbol": symbol, "definitions": nonEmptyLines(sections["DEF"]), "references": refs, "referencesShown": len(refs)}, nil
}

// gitRev checks a revision argument; empty gives fallback.
func gitRev(value, fallback string) (string, error) {
	if value == "" {
		return fallback, nil
	}
	if !gitRevision.MatchString(value) || strings.HasPrefix(value, "-") || strings.Contains(value, "..") && strings.Count(value, ".") > 3 {
		return "", errors.New("版本号不合法")
	}
	return value, nil
}

// requireGit is the script line refusing a workspace that is not a repository.
const requireGit = "[ -e .git ] || { echo 'ERR 不是 git 仓库'; exit 3; }\n"

func (d *Deps) codeDiff(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	against, err := gitRev(arg(call.Arguments, "against"), "HEAD")
	if err != nil {
		return nil, err
	}
	rel := relPath(w.ws.Root, target)
	body := fmt.Sprintf("inside %s\n%secho '== STAT'\n%s diff --stat %s -- %s 2>&1 | tail -n 60\necho '== UNTRACKED'\n%s ls-files --others --exclude-standard -- %s 2>/dev/null | head -n 50\necho '== DIFF'\n%s diff -U3 %s -- %s 2>&1 | head -c 60000",
		shQuote(target), requireGit, gitCmd, shQuote(against), shQuote(rel), gitCmd, shQuote(rel), gitCmd, shQuote(against), shQuote(rel))
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	sections := splitSections(output)
	diff, clipped := clip(maskSecrets(sections["DIFF"]))
	if diff == "" {
		diff = "（没有改动）"
	}
	return map[string]any{"against": against, "path": rel, "stat": sections["STAT"], "untracked": nonEmptyLines(sections["UNTRACKED"]), "diff": diff, "truncated": clipped}, nil
}

func (d *Deps) gitStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	body := requireGit + fmt.Sprintf("echo '== STATUS'\n%s status --porcelain=v1 -b 2>&1 | head -n 300\necho '== NUMSTAT'\n%s diff --numstat HEAD 2>/dev/null | head -n 300\necho '== REMOTE'\n%s remote -v 2>/dev/null | head -n 4\necho '== BRANCHES'\n%s branch -a --format='%%(refname:short)' 2>/dev/null | head -n 100", gitCmd, gitCmd, gitCmd, gitCmd)
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	sections := splitSections(output)
	lines := nonEmptyLines(sections["STATUS"])
	branch := ""
	if len(lines) > 0 && strings.HasPrefix(lines[0], "## ") {
		branch, lines = strings.TrimPrefix(lines[0], "## "), lines[1:]
	}
	files := []map[string]any{}
	stats := map[string][2]string{}
	for _, line := range nonEmptyLines(sections["NUMSTAT"]) {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) == 3 {
			stats[fields[2]] = [2]string{fields[0], fields[1]}
		}
	}
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		name := line[3:]
		entry := map[string]any{"status": strings.TrimSpace(line[:2]), "path": name}
		if stat, ok := stats[name]; ok {
			entry["added"], entry["removed"] = stat[0], stat[1]
		}
		files = append(files, entry)
	}
	return map[string]any{"branch": branch, "files": files, "clean": len(files) == 0, "remotes": redactRemotes(nonEmptyLines(sections["REMOTE"])), "branches": nonEmptyLines(sections["BRANCHES"])}, nil
}

// credentialURL finds a user:password@ part in a remote URL.
var credentialURL = regexp.MustCompile(`://[^/@\s]+@`)

func redactRemotes(lines []string) []string {
	for index, line := range lines {
		lines[index] = credentialURL.ReplaceAllString(line, "://***@")
	}
	return lines
}

func (d *Deps) gitLog(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	limit := intArg(call.Arguments, "limit", 20, 1, 100)
	body := fmt.Sprintf("inside %s\n%s%s log --date=short --pretty=format:'%%h %%ad %%an%%d %%s' -n %d -- %s 2>&1", shQuote(target), requireGit, gitCmd, limit, shQuote(relPath(w.ws.Root, target)))
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": relPath(w.ws.Root, target), "commits": nonEmptyLines(output)}, nil
}

func (d *Deps) gitShow(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	rev, err := gitRev(arg(call.Arguments, "rev"), "")
	if err != nil || rev == "" {
		return nil, errors.New("需要 rev（提交号、分支或标签）")
	}
	var body string
	if arg(call.Arguments, "path") != "" {
		target, err := w.target("path")
		if err != nil {
			return nil, err
		}
		if err := d.checkReadable(call, w.ws.HostID, target); err != nil {
			return nil, err
		}
		body = fmt.Sprintf("%s%s show %s 2>&1 | head -c 60000", requireGit, gitCmd, shQuote(rev+":"+relPath(w.ws.Root, target)))
	} else {
		body = fmt.Sprintf("%s%s show --stat --pretty=fuller %s 2>&1 | head -n 80\necho '== DIFF'\n%s show --pretty=format: -U3 %s 2>&1 | head -c 50000", requireGit, gitCmd, shQuote(rev), gitCmd, shQuote(rev))
	}
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	text, clipped := clip(maskSecrets(output))
	return map[string]any{"rev": rev, "content": text, "truncated": clipped}, nil
}

func (d *Deps) gitBlame(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	target, err := w.target("path")
	if err != nil {
		return nil, err
	}
	start := intArg(call.Arguments, "startLine", 1, 1, 10_000_000)
	count := intArg(call.Arguments, "lines", 60, 1, 300)
	body := fmt.Sprintf("inside %s\n%s%s blame --date=short -L %d,+%d -- %s 2>&1 | cut -c1-300", shQuote(target), requireGit, gitCmd, start, count, shQuote(relPath(w.ws.Root, target)))
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	text, _ := clip(maskSecrets(output))
	return map[string]any{"path": relPath(w.ws.Root, target), "blame": text}, nil
}
