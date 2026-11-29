package agentclient

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestReadMD(t *testing.T) {
	root := t.TempDir()
	put := func(path, value string) {
		file := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"level": "raid1", "raid_disks": "2", "degraded": "1", "array_state": "clean", "sync_action": "recover", "sync_completed": "250 / 1000", "dev-sda1/state": "in_sync", "dev-sdb1/state": "faulty"} {
		put("md0/md/"+name, value)
	}
	for name, value := range map[string]string{"level": "raid5", "raid_disks": "3", "degraded": "0", "array_state": "active", "sync_action": "check", "sync_completed": "none"} {
		put("md1/md/"+name, value)
	}
	for name, value := range map[string]string{"level": "raid0", "raid_disks": "2", "array_state": "clean"} {
		put("md2/md/"+name, value)
	}
	put("md127/md/array_state", "inactive")
	arrays := readMD(root)
	if len(arrays) != 3 {
		t.Fatalf("%+v", arrays)
	}
	first := arrays[0]
	if !first.Failing() || first.Name != "md0" || first.Disks != 2 || first.Missing != 1 || first.SyncPercent != 25 || len(first.Faulty) != 1 || first.Faulty[0] != "sdb1" {
		t.Errorf("%+v", first)
	}
	if arrays[1].Failing() || arrays[1].Sync != "check" || arrays[2].Failing() {
		t.Errorf("%+v", arrays[1:])
	}
	pools := monitoring.ParseZpools("tank\tONLINE\nbackup\tDEGRADED\n")
	if len(pools) != 2 || pools[0].Failing() || !pools[1].Failing() || monitoring.RAIDProblems(append(arrays, pools...)) != 2 {
		t.Errorf("%+v", pools)
	}
}
