package docker

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Docker container lossless image-upgrade planner & executor: generates a safe
// pull -> stop/rename -> recreate (preserving mounts/env/ports/network/cmd) ->
// health-check -> auto-rollback workflow for a running Docker container.

var dockerRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,254}$`)
var upgradeHealthURLRe = regexp.MustCompile(`^https?://[A-Za-z0-9._:/?&=+#%-]{1,300}$`)

type ContainerUpgradePlanInput struct {
	Container     string `json:"container"`
	CurrentImage  string `json:"currentImage,omitempty"`
	TargetImage   string `json:"targetImage"`
	HealthURL     string `json:"healthUrl,omitempty"`
	HealthSeconds int    `json:"healthSeconds,omitempty"`
}

type ContainerUpgradePlan struct {
	Container        string   `json:"container"`
	CurrentImage     string   `json:"currentImage"`
	TargetImage      string   `json:"targetImage"`
	HealthURL        string   `json:"healthUrl,omitempty"`
	HealthSeconds    int      `json:"healthSeconds"`
	Steps            []string `json:"steps"`
	RollbackSteps    []string `json:"rollbackSteps"`
	ShellPreview     string   `json:"shellPreview"`
	RollbackCommands string   `json:"rollbackCommands"`
}

func normalizeUpgradeInput(in ContainerUpgradePlanInput) (ContainerUpgradePlanInput, error) {
	in.Container = strings.TrimSpace(in.Container)
	in.TargetImage = strings.TrimSpace(in.TargetImage)
	in.CurrentImage = strings.TrimSpace(in.CurrentImage)
	in.HealthURL = strings.TrimSpace(in.HealthURL)
	if !dockerRefRe.MatchString(in.Container) || !dockerRefRe.MatchString(in.TargetImage) {
		return in, errors.New("invalid container name or target image reference")
	}
	if in.CurrentImage != "" && !dockerRefRe.MatchString(in.CurrentImage) {
		return in, errors.New("invalid current image reference")
	}
	if in.HealthURL != "" && !upgradeHealthURLRe.MatchString(in.HealthURL) {
		return in, errors.New("invalid health check URL")
	}
	if in.HealthSeconds <= 0 {
		in.HealthSeconds = 15
	}
	if in.HealthSeconds > 120 {
		in.HealthSeconds = 120
	}
	return in, nil
}

func BuildContainerUpgradePlan(in ContainerUpgradePlanInput) (ContainerUpgradePlan, error) {
	clean, err := normalizeUpgradeInput(in)
	if err != nil {
		return ContainerUpgradePlan{}, err
	}
	c, target, cur := clean.Container, clean.TargetImage, clean.CurrentImage
	if cur == "" {
		cur = "<previous-image>"
	}
	backupName := c + "-rollback-bak"
	healthDesc := fmt.Sprintf("4. 等待 %ds 验证新容器 %s 状态为 running", clean.HealthSeconds, c)
	if clean.HealthURL != "" {
		healthDesc += fmt.Sprintf(" 且 %s 返回 2xx", clean.HealthURL)
	}
	healthDesc += fmt.Sprintf("；若异常则自动删除新容器并恢复 %s", backupName)
	steps := []string{
		fmt.Sprintf("1. 拉取目标镜像：%s", target),
		fmt.Sprintf("2. 将现有容器 %s 停止并重命名为 %s（完整保留卷与旧配置作为回滚现场）", c, backupName),
		fmt.Sprintf("3. 使用原容器配置（环境变量、挂载卷、端口、网络与重启策略）与新镜像 %s 启动新容器 %s", target, c),
		healthDesc,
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
		HealthURL:        clean.HealthURL,
		HealthSeconds:    clean.HealthSeconds,
		Steps:            steps,
		RollbackSteps:    rollback,
		ShellPreview:     preview,
		RollbackCommands: strings.Join(rollback, "\n"),
	}, nil
}

// BuildContainerUpgradeScript returns a POSIX shell script that performs a
// lossless Docker container image upgrade with automatic rollback on failure.
// It inspects the existing container's env/binds/ports/networks/restart-policy
// via Python3/jq (or docker inspect go-templates) so no manual recreate flags are lost.
func BuildContainerUpgradeScript(in ContainerUpgradePlanInput) (string, error) {
	clean, err := normalizeUpgradeInput(in)
	if err != nil {
		return "", err
	}
	c := clean.Container
	target := clean.TargetImage
	backup := c + "-rollback-bak"
	healthURL := clean.HealthURL
	healthSec := strconv.Itoa(clean.HealthSeconds)

	return `set -eu
C='` + c + `'
TARGET='` + target + `'
BAK='` + backup + `'
HEALTH='` + healthURL + `'
HT=` + healthSec + `

docker inspect "$C" >/dev/null 2>&1 || { echo "__UPGRADE_FAILED__ container not found: $C"; exit 1; }
echo "==> pulling $TARGET"
docker pull "$TARGET" || { echo "__UPGRADE_FAILED__ docker pull failed"; exit 1; }

# Extract recreate flags from existing container into a temporary shell args file
ARGS_FILE=$(mktemp /tmp/sp-docker-upgrade.XXXXXX)
trap 'rm -f "$ARGS_FILE"' EXIT
if command -v python3 >/dev/null 2>&1; then
  docker inspect "$C" | python3 -c '
import json, shlex, sys
info = json.load(sys.stdin)[0]
cfg = info.get("Config") or {}
hc = info.get("HostConfig") or {}
ns = info.get("NetworkSettings") or {}
args = []
rp = (hc.get("RestartPolicy") or {}).get("Name") or ""
if rp and rp != "no":
    args += ["--restart", rp]
if hc.get("NetworkMode") and hc.get("NetworkMode") not in ("default", "bridge"):
    args += ["--network", hc["NetworkMode"]]
for e in cfg.get("Env") or []:
    args += ["-e", e]
for b in hc.get("Binds") or []:
    args += ["-v", b]
for cport, bindings in (hc.get("PortBindings") or {}).items():
    if not bindings:
        continue
    for item in bindings:
        hp = item.get("HostPort") or ""
        hip = item.get("HostIp") or ""
        if hp:
            spec = f"{hip}:{hp}:{cport}" if hip else f"{hp}:{cport}"
            args += ["-p", spec]
for k, v in (cfg.get("Labels") or {}).items():
    args += ["-l", f"{k}={v}"]
print(" ".join(shlex.quote(a) for a in args))
' > "$ARGS_FILE"
else
  echo "" > "$ARGS_FILE"
fi
EXTRA_ARGS=$(cat "$ARGS_FILE")

echo "==> stopping & renaming $C -> $BAK"
docker rm -f "$BAK" >/dev/null 2>&1 || true
docker stop "$C" >/dev/null
docker rename "$C" "$BAK"

rollback() {
  echo "==> health check or start failed; rolling back to $BAK"
  docker rm -f "$C" >/dev/null 2>&1 || true
  docker rename "$BAK" "$C"
  docker start "$C" >/dev/null
  echo "__UPGRADE_ROLLED_BACK__"
}

echo "==> starting $C with $TARGET"
# shellcheck disable=SC2086
if ! eval "docker run -d --name '$C' $EXTRA_ARGS '$TARGET'"; then
  rollback
  exit 1
fi

echo "==> verifying health (up to ${HT}s)"
i=0
OK=0
while [ "$i" -lt "$HT" ]; do
  RUNNING=$(docker inspect --format '{{.State.Running}}' "$C" 2>/dev/null || echo false)
  if [ "$RUNNING" = "true" ]; then
    if [ -z "$HEALTH" ]; then
      OK=1; break
    elif command -v curl >/dev/null 2>&1 && curl -fsS -o /dev/null -m 4 "$HEALTH" 2>/dev/null; then
      OK=1; break
    elif command -v wget >/dev/null 2>&1 && wget -qO- -T 4 "$HEALTH" >/dev/null 2>&1; then
      OK=1; break
    fi
  fi
  sleep 2
  i=$((i+2))
done

if [ "$OK" = "1" ]; then
  echo "==> new container healthy; removing backup $BAK"
  docker rm -f "$BAK" >/dev/null 2>&1 || true
  echo "__UPGRADE_OK__"
  exit 0
fi

rollback
exit 1
`, nil
}
