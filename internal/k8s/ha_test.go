package k8s

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestParseSnapshots(t *testing.T) {
	out := "@@SNAP server-panel-srv1-1762790400 file:///var/lib/rancher/k3s/server/db/snapshots/server-panel-srv1-1762790400 5246976 2026-11-10T16:00:00Z\n" +
		"@@SNAP etcd-snapshot-srv1-1762776000 file:///var/lib/rancher/k3s/server/db/snapshots/etcd-snapshot-srv1-1762776000 5242912 2026-11-10T12:00:00Z\n" +
		"@@SNAPCFG etcd-snapshot-schedule-cron: \"0 */6 * * *\"\n@@SNAPCFG etcd-snapshot-retention: 12\nnoise\n"
	snapshots := parseSnapshots(out)
	if len(snapshots) != 2 || snapshots[0].Name != "server-panel-srv1-1762790400" || snapshots[0].Size != 5246976 || snapshots[1].Created != "2026-11-10T12:00:00Z" {
		t.Fatalf("snapshots = %+v", snapshots)
	}
	if cron, retention := parseSnapshotConfig(out); cron != "0 */6 * * *" || retention != 12 {
		t.Fatalf("schedule = %q %d", cron, retention)
	}
}

func TestServerHostsAndVIP(t *testing.T) {
	cluster := Cluster{HostID: "a", ServerHosts: []string{"a", "b", "", "c"}}
	if got := strings.Join(serverHosts(cluster), ","); got != "a,b,c" {
		t.Fatalf("servers = %s", got)
	}
	if got := strings.Join(serverHosts(Cluster{HostID: "a"}), ","); got != "a" {
		t.Fatalf("servers = %s", got)
	}
	for vip, want := range map[string]bool{"10.88.0.100": true, "192.168.1.250": true, "8.8.8.8": false, "fd00::1": false, "10.88.0": false} {
		if validVIP(vip) != want {
			t.Errorf("validVIP(%s) != %v", vip, want)
		}
	}
}

// The scripts go to hosts through the Agent's shell: no tabs (they trigger
// completion) and valid POSIX shell.
func TestHAScriptsAreValidShell(t *testing.T) {
	general, _ := tuningProfile("general")
	small, _ := tuningProfile("small")
	defaults, _ := tuningProfile("default")
	scripts := map[string]string{
		"enable":       HAEnableScript("10.88.0.100", ""),
		"enable-iface": HAEnableScript("10.88.0.100", "eth1"),
		"server":       HAJoinServerScript("10.88.0.100", "10.88.0.100", "K10abc::server:def", "v1.34.12+k3s1"),
		"agent":        HAAgentScript("10.88.0.100", "K10abc::server:def", ""),
		"probe":        scriptLines(haProbe, snapshotList, listNodes),
		"tuning":       TuningScript(general),
		"tuning-small": TuningScript(small),
		"tuning-off":   TuningScript(defaults),
		"teardown":     uninstallK3s,
	}
	bash, err := exec.LookPath("bash")
	if err == nil && runtime.GOOS == "windows" {
		if probeErr := exec.Command(bash, "-c", "true").Run(); probeErr != nil {
			t.Logf("skipping bash -n check on Windows: %s is not runnable (%v)", bash, probeErr)
			err = probeErr
		}
	}
	for name, script := range scripts {
		if strings.ContainsRune(script, '\t') {
			t.Errorf("%s has a tab", name)
		}
		if err != nil {
			continue
		}
		command := exec.Command(bash, "-n")
		command.Stdin = strings.NewReader(script)
		if output, err := command.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, output)
		}
	}
	enable := scripts["enable"]
	for _, want := range []string{"cluster-init: true", `- "10.88.0.100"`, "node-ip: \"$NIP\"", "vip_arp", kubeVIPImage, "sed -i \"s/__IFACE__/$NIF/\""} {
		if !strings.Contains(enable, want) {
			t.Errorf("enable script lacks %q", want)
		}
	}
	if !strings.Contains(scripts["server"], `server: "https://10.88.0.100:6443"`) || strings.Contains(scripts["server"], "cluster-init") {
		t.Error("a joining server must point at the VIP and not start a new cluster")
	}
	if !strings.Contains(scripts["tuning"], "kubelet-arg+:") || !strings.Contains(scripts["tuning"], `"max-pods=110"`) {
		t.Errorf("tuning script:\n%s", scripts["tuning"])
	}
}

func TestTuningProfilesAreWellFormed(t *testing.T) {
	names := map[string]bool{}
	for _, profile := range TuningProfiles {
		names[profile.Name] = true
		for _, arg := range profile.Kubelet {
			if strings.ContainsAny(arg, "\"'\n") || !strings.Contains(arg, "=") {
				t.Errorf("%s: kubelet arg %q", profile.Name, arg)
			}
		}
		for _, line := range profile.Sysctl {
			if strings.ContainsAny(line, "\"'\n") || !strings.Contains(line, "=") {
				t.Errorf("%s: sysctl %q", profile.Name, line)
			}
		}
	}
	for _, name := range []string{"general", "dense", "small", "default"} {
		if !names[name] {
			t.Errorf("missing profile %s", name)
		}
	}
}
