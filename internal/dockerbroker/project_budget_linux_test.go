//go:build linux

package dockerbroker

import (
	"context"
	"testing"
)

func budgetRunner(inspect string) *fakeRunner {
	return &fakeRunner{results: []fakeResult{
		{output: "0123456789ab\n"},
		{output: inspect},
	}}
}

var smallProject = []byte(`{"services":{"box":{"cpus":0.1,"mem_limit":"32m"}}}`)

// An ordinary container made in the Docker page without limits does not
// block every project start on the host.
func TestProjectBudgetIgnoresUnlimitedCustomContainers(t *testing.T) {
	h := &handler{runner: budgetRunner("0|0||custom\n")}
	if err := h.requireProjectBudget(context.Background(), smallProject, "demo", DefaultProjectPolicy()); err != nil {
		t.Fatalf("custom container without limits blocked the project: %v", err)
	}
}

func TestProjectBudgetStillRefusesUnlimitedProjectContainers(t *testing.T) {
	h := &handler{runner: budgetRunner("0|0|other|\n")}
	if err := h.requireProjectBudget(context.Background(), smallProject, "demo", DefaultProjectPolicy()); err == nil {
		t.Fatal("a managed project container without limits was accepted")
	}
}

func TestProjectBudgetCountsLimitedContainers(t *testing.T) {
	// 0.5 CPU already committed fills the default 500 millicore budget.
	h := &handler{runner: budgetRunner("500000000|67108864|other|\n")}
	if err := h.requireProjectBudget(context.Background(), smallProject, "demo", DefaultProjectPolicy()); err == nil {
		t.Fatal("the budget did not count an existing container")
	}
}
