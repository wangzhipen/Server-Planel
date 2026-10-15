package hostexec

import (
	"fmt"
	"regexp"
	"strings"
)

// Previews show, before a destructive command is approved, what it would
// touch: the files an rm would delete and their size, the paths a
// find -delete would remove, the containers and volumes a docker prune would
// drop. A preview only reads; when a command cannot be parsed safely there
// is no preview and the card shows the command alone.

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./~*?\[\]@%+=:,-]+$`)

// previewWord keeps glob characters active (the preview must match what the
// command would match) and quotes anything else unusual.
func previewWord(word string) string {
	if plainWord.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'"'"'`) + "'"
}

// PreviewScript returns a read-only script describing what command would
// affect, or false when it has nothing worth previewing.
func PreviewScript(command string) (string, bool) {
	segments, ok := splitCommand(strings.TrimSpace(command))
	if !ok {
		return "", false
	}
	var parts []string
	for _, words := range segments {
		for len(words) > 0 && (words[0] == "sudo" || words[0] == "nice" || words[0] == "ionice") {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "rm", "rmdir", "shred", "unlink":
			if part := rmPreview(words[1:]); part != "" {
				parts = append(parts, part)
			}
		case "find":
			if part := findPreview(words); part != "" {
				parts = append(parts, part)
			}
		case "docker":
			if part := dockerPreview(words[1:]); part != "" {
				parts = append(parts, part)
			}
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "\n") + "\ntrue", true
}

func rmPreview(args []string) string {
	var targets []string
	options := true
	for _, arg := range args {
		if options && arg == "--" {
			options = false
			continue
		}
		if options && strings.HasPrefix(arg, "-") {
			continue
		}
		targets = append(targets, previewWord(arg))
	}
	if len(targets) == 0 {
		return ""
	}
	list := strings.Join(targets, " ")
	return fmt.Sprintf(`echo "== 将删除（rm 目标）"
for p in %[1]s; do
  if [ -e "$p" ] || [ -L "$p" ]; then
    n=$(find "$p" 2>/dev/null | wc -l); s=$(du -sh "$p" 2>/dev/null | cut -f1)
    echo "$p  ·  $s  ·  $n 个文件/目录"
  else
    echo "$p  ·  不存在"
  fi
done | head -n 40`, list)
}

func findPreview(words []string) string {
	deleting := false
	out := make([]string, 0, len(words))
	for _, word := range words {
		switch word {
		case "-delete":
			deleting = true
			out = append(out, "-print")
		case "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprintf", "-fls":
			// Anything that runs or writes is not replayed.
			return ""
		default:
			// find gets its patterns literally (the shell must not expand
			// -name '*.log' here), so quote every word that is not plain.
			if strings.ContainsAny(word, "*?[]") || !plainWord.MatchString(word) {
				out = append(out, "'"+strings.ReplaceAll(word, "'", `'"'"'`)+"'")
			} else {
				out = append(out, word)
			}
		}
	}
	if !deleting {
		return ""
	}
	query := strings.Join(out, " ")
	return fmt.Sprintf(`echo "== 将删除（find -delete 匹配，共 $(%[1]s 2>/dev/null | wc -l) 项，前 30 项）"
%[1]s 2>/dev/null | head -n 30`, query)
}

func dockerPreview(args []string) string {
	joined := " " + strings.Join(args, " ") + " "
	switch {
	case strings.Contains(joined, " system prune "):
		return `echo "== Docker 可清理的内容"
docker system df 2>/dev/null
echo "-- 已停止的容器"; docker ps -a --filter status=exited --filter status=created --format '{{.Names}}  {{.Image}}  {{.Status}}' 2>/dev/null | head -n 30`
	case strings.Contains(joined, " volume prune "):
		return `echo "== 未被使用的卷（将删除）"
docker volume ls -qf dangling=true 2>/dev/null | head -n 30`
	case strings.Contains(joined, " image prune "):
		return `echo "== 悬空镜像（将删除）"
docker images -f dangling=true --format '{{.ID}}  {{.Size}}' 2>/dev/null | head -n 30`
	case strings.Contains(joined, " container prune "):
		return `echo "== 已停止的容器（将删除）"
docker ps -a --filter status=exited --format '{{.Names}}  {{.Image}}  {{.Status}}' 2>/dev/null | head -n 30`
	}
	return ""
}
