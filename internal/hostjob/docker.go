package hostjob

import (
	"path"
	"regexp"
	"strings"
)

// Problem is a mistake the operator can fix.
type Problem string

func (p Problem) Error() string { return string(p) }

var (
	imageRef = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]{0,254}$`)
	relFile  = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

func absolute(value string) bool {
	return strings.HasPrefix(value, "/") && path.Clean(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

const needDocker = `command -v docker >/dev/null 2>&1 || { echo '__FAILED__ 主机上没有 Docker'; exit 0; }`

// DockerBuild builds an image from a folder on the host.
type DockerBuild struct {
	Context    string `json:"context"`
	Dockerfile string `json:"dockerfile"`
	Tag        string `json:"tag"`
	NoCache    bool   `json:"noCache"`
	Pull       bool   `json:"pull"`
}

// BuildScripts checks a build and returns its pre-checks and body.
func BuildScripts(build DockerBuild) (pre, body string, err error) {
	if build.Dockerfile == "" {
		build.Dockerfile = "Dockerfile"
	}
	switch {
	case !absolute(build.Context):
		return "", "", Problem("构建目录需为绝对路径")
	case !relFile.MatchString(build.Dockerfile) || strings.Contains(build.Dockerfile, ".."):
		return "", "", Problem("Dockerfile 路径需相对构建目录")
	case !imageRef.MatchString(build.Tag):
		return "", "", Problem("镜像名只能用小写字母、数字和 . _ / : -，例如 myapp:1.0")
	}
	flags := " -t " + quote(build.Tag) + " -f " + quote(build.Dockerfile)
	if build.NoCache {
		flags += " --no-cache"
	}
	if build.Pull {
		flags += " --pull"
	}
	pre = needDocker + "\n" +
		"[ -d " + quote(build.Context) + " ] || { echo '__FAILED__ 构建目录不存在'; exit 0; }\n" +
		"[ -f " + quote(build.Context+"/"+build.Dockerfile) + " ] || { echo '__FAILED__ 构建目录里没有这个 Dockerfile'; exit 0; }"
	body = "cd " + quote(build.Context) + " && docker build" + flags + " ."
	return pre, body, nil
}

// SaveScripts exports image to directory/name (.tar.gz).
func SaveScripts(image, directory, name string) (pre, body, target string, err error) {
	if !imageRef.MatchString(image) {
		return "", "", "", Problem("镜像名不正确")
	}
	if !absolute(directory) {
		return "", "", "", Problem("保存目录需为绝对路径")
	}
	if name == "" {
		name = strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(image) + ".tar.gz"
	}
	if !relFile.MatchString(name) || strings.Contains(name, "/") || !strings.HasSuffix(name, ".tar.gz") && !strings.HasSuffix(name, ".tar") {
		return "", "", "", Problem("文件名需以 .tar 或 .tar.gz 结尾")
	}
	target = strings.TrimSuffix(directory, "/") + "/" + name
	pre = needDocker + "\n" +
		"[ -d " + quote(directory) + " ] || { echo '__FAILED__ 保存目录不存在'; exit 0; }\n" +
		"[ -e " + quote(target) + " ] && { echo '__FAILED__ 目录里已有同名文件'; exit 0; }\n" +
		"docker image inspect " + quote(image) + " >/dev/null 2>&1 || { echo '__FAILED__ 主机上没有这个镜像'; exit 0; }"
	if strings.HasSuffix(name, ".gz") {
		body = "(set -o pipefail) 2>/dev/null && set -o pipefail; docker save " + quote(image) + " | gzip -1 > " + quote(target+".part") + " && mv -f " + quote(target+".part") + " " + quote(target) + " && ls -l " + quote(target) + " || { rm -f " + quote(target+".part") + "; exit 1; }"
	} else {
		body = "docker save -o " + quote(target+".part") + " " + quote(image) + " && mv -f " + quote(target+".part") + " " + quote(target) + " && ls -l " + quote(target) + " || { rm -f " + quote(target+".part") + "; exit 1; }"
	}
	return pre, body, target, nil
}

// LoadScripts imports images from an archive on the host.
func LoadScripts(file string) (pre, body string, err error) {
	if !absolute(file) || !(strings.HasSuffix(file, ".tar") || strings.HasSuffix(file, ".tar.gz") || strings.HasSuffix(file, ".tgz")) {
		return "", "", Problem("请选择主机上的 .tar 或 .tar.gz 镜像文件")
	}
	pre = needDocker + "\n[ -f " + quote(file) + " ] || { echo '__FAILED__ 文件不存在'; exit 0; }"
	return pre, "docker load -i " + quote(file), nil
}
