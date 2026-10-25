package aitools

import "testing"

func TestK8sOpRisk(t *testing.T) {
	cases := []struct {
		risk string
		want string
	}{
		{k8sActionRisk(map[string]any{"action": "scale", "replicas": float64(3)}), "L2"},
		{k8sActionRisk(map[string]any{"action": "scale", "replicas": float64(0)}), "L3"},
		{k8sActionRisk(map[string]any{"action": "restart"}), "L2"},
		{k8sDeleteRisk(map[string]any{"resource": "Pods"}), "L2"},
		{k8sDeleteRisk(map[string]any{"resource": "deployments"}), "L3"},
		{k8sNodeRisk(map[string]any{"action": "join"}), "L2"},
		{k8sNodeRisk(map[string]any{"action": "join", "replace": true}), "L3"},
		{k8sNodeRisk(map[string]any{"action": "remove"}), "L3"},
		{k8sNodeRisk(map[string]any{"action": "drain"}), "L3"},
		{k8sNodeRisk(map[string]any{"action": "upgrade", "version": "v1.37.1+k3s1"}), "L3"},
	}
	for index, item := range cases {
		if item.risk != item.want {
			t.Fatalf("case %d: risk %s, want %s", index, item.risk, item.want)
		}
	}
}

func TestK8sActionInputValidates(t *testing.T) {
	if _, err := k8sActionInput(map[string]any{"action": "explode"}); err == nil {
		t.Fatal("unknown action accepted")
	}
	if _, err := k8sActionInput(map[string]any{"action": "scale"}); err == nil {
		t.Fatal("scale without replicas accepted")
	}
	input, err := k8sActionInput(map[string]any{"action": "cordon", "resource": "Nodes", "name": "n1"})
	if err != nil || input.Resource != "nodes" || input.Name != "n1" {
		t.Fatalf("cordon input = %+v, %v", input, err)
	}
}
