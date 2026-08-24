package plugin

import (
	"context"
	"testing"
)

func TestV74PluginContractRejectsSensitiveCapabilities(t *testing.T) {
	service := NewService(nil)
	_, err := service.Install(context.Background(), Plugin{ID: "unsafe", Name: "Unsafe", Version: "1", Contract: Contract{Capabilities: []string{"private-key"}}})
	if err == nil {
		t.Fatal("sensitive plugin capability accepted")
	}
}

func TestV74PluginContractRoundTrip(t *testing.T) {
	service := NewService(nil)
	_, err := service.Install(context.Background(), Plugin{ID: "metrics", Name: "Metrics", Version: "1", Capabilities: []string{"monitoring"}, Contract: Contract{UIEntry: "/plugins/metrics.js", Features: []string{"metrics"}, Routes: []ContractRoute{{Name: "metrics.snapshot", Method: "GET", Path: "/api/v7/plugins/metrics/snapshot"}}}})
	if err != nil {
		t.Fatal(err)
	}
	contract, err := service.Contract(context.Background(), "metrics")
	if err != nil || contract.UIEntry != "/plugins/metrics.js" || len(contract.Routes) != 1 {
		t.Fatalf("contract=%#v err=%v", contract, err)
	}
}
