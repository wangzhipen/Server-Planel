package web

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// rolledBackNote is written by deploy/upgrade.sh and upgrade-recover.sh when
// they put the previous release back.
const rolledBackNote = "upgrade-rolled-back"

// reportRolledBackUpgrade raises an alert when the last upgrade was rolled
// back, so the panel running the old version is not taken for a successful
// upgrade. The note is renamed once reported.
func reportRolledBackUpgrade(ctx context.Context, hub *alerthub.Hub, dataDir string) {
	if hub == nil || dataDir == "" {
		return
	}
	path := filepath.Join(dataDir, rolledBackNote)
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	signal := rolledBackSignal(string(data))
	hub.Fire(ctx, signal)
	if err := os.Rename(path, path+".reported"); err != nil {
		log.Printf("upgrade rollback note: %v", err)
	}
}

func rolledBackSignal(note string) alerthub.Signal {
	fields := map[string]string{}
	for _, line := range strings.Split(note, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			fields[key] = value
		}
	}
	release := fields["RELEASE"]
	if release == "" {
		release = "?"
	}
	text := fmt.Sprintf("升级到 %s 没有通过检查，已自动退回 %s；升级改过的数据库也已还原。面板现在运行的是旧版本；查看升级日志后再重试。\nThe upgrade to %s failed its checks and was rolled back to %s; any database changes were restored. The panel runs the old version; check the upgrade log before trying again.",
		release, fields["PREVIOUS"], release, fields["PREVIOUS"])
	if at := fields["AT"]; at != "" {
		text += "\n时间 Time: " + at
	}
	return alerthub.Signal{Source: "panel", Key: "upgrade-rolled-back:" + release, Level: "critical", Title: "面板升级失败并已回退 / Panel upgrade rolled back", Text: text, NoAI: true}
}
