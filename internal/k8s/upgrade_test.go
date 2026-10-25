package k8s

import "testing"

func TestUpgradeCheck(t *testing.T) {
	cases := map[string]string{
		"v1.31.5+k3s1": "",
		"v1.32.1+k3s2": "",
		"v1.31.4+k3s2": "",
		"v1.31.4+k3s1": "已经是这个版本",
		"v1.30.9+k3s1": "不支持降级",
		"v1.33.0+k3s1": "一次只能升级一个小版本（先升级到 v1.32）",
		"1.32":         "版本号格式应为 v1.31.4+k3s1",
	}
	for target, want := range cases {
		if got := upgradeCheck("v1.31.4+k3s1", target); got != want {
			t.Errorf("%s: got %q, want %q", target, got, want)
		}
	}
}

func TestNormalizeAndParseNodes(t *testing.T) {
	if got := normalizeK3s("v1.33.13-k3s2\n"); got != "v1.33.13+k3s2" {
		t.Fatalf("normalize = %q", got)
	}
	out := "@@NODE srv Ready control-plane,master 30d v1.31.4+k3s1 10.0.0.1 <none> Ubuntu 6.8 containerd\n@@NODE w1 Ready <none> 3d v1.30.9+k3s1 10.0.0.2 <none> Ubuntu 6.8 containerd\n"
	nodes := parseUpgradeNodes(out)
	if len(nodes) != 2 || !nodes[0].ControlPlane || nodes[0].Version != "v1.31.4+k3s1" || nodes[1].Version != "v1.30.9+k3s1" || nodes[1].InternalIP != "10.0.0.2" {
		t.Fatalf("nodes = %+v", nodes)
	}
}
