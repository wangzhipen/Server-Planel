package docker

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Docker container lossless image-upgrade planner: generates a safe pull ->
// recreate (preserving mounts/env/ports/network) -> health-check -> auto-rollback
// plan for a running Docker container.

var dockerRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,254}$`)

type ContainerUpgradePlanInput struct {
	Container    string `json:"container"`
	CurrentImage string `json:"currentImage,omitempty"`
	TargetImage  string `json:"targetImage"`
}

type ContainerUpgradePlan struct {
	Container        string   `json:"container"`
	CurrentImage     string   `json:"currentImage"`
	TargetImage      string   `json:"targetImage"`
	Steps            []string `json:"steps"`
	RollbackSteps    []string `json:"rollbackSteps"`
	ShellPreview     string   `json:"shellPreview"`
	RollbackCommands string   `json:"rollbackCommands"`
}

func BuildContainerUpgradePlan(in ContainerUpgradePlanInput) (ContainerUpgradePlan, error) {
	c := strings.TrimSpace(in.Container)
	target := strings.TrimSpace(in.TargetImage)
	cur := strings.TrimSpace(in.CurrentImage)
	if !dockerRefRe.MatchString(c) || !dockerRefRe.MatchString(target) {
		return ContainerUpgradePlan{}, errors.New("invalid container name or target image reference")
	}
	if cur != "" && !dockerRefRe.MatchString(cur) {
		return ContainerUpgradePlan{}, errors.New("invalid current image reference")
	}
	if cur == "" {
		cur = "<previous-image>"
	}
	backupName := c + "-rollback-bak"
	steps := []string{
		fmt.Sprintf("1. 拉取目标镜像：%s", target),
		fmt.Sprintf("2. 将现有容器 %s 停止并重命名为 %s（完整保留卷与旧配置作为回滚现场）", c, backupName),
		fmt.Sprintf("3. 使用原容器配置与新镜像 %s 启动新容器 %s", target, c),
		fmt.Sprintf("4. 等待 10s 验证新容器 %s 状态为 running；若异常则自动删除新容器并恢复 %s", c, backupName),
	}
	rollback := []string{
		fmt.Sprintf("docker rm -f '%s' 2>/dev/null || true", c),
		fmt.Sprintf("docker rename '%s' '%s' && docker start '%s'", backupName, c, c),
	}
	preview := fmt.Sprintf("docker pull '%s' && docker stop '%s' && docker rename '%s' '%s'", target, c, c, backupName)
	return ContainerUpgradePlan{
		Container:        c,
		CurrentImage:     cur,
		TargetImage:      target,
		Steps:            steps,
		RollbackSteps:    rollback,
		ShellPreview:     preview,
		RollbackCommands: strings.Join(rollback, "\n"),
	}, nil
}
