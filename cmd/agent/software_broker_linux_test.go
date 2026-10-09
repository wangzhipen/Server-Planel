//go:build linux

package main

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestSoftwareBrokerRejectsNonCatalogArgumentsAndHostPaths(t *testing.T) {
	executor := softwareBrokerExecutor{}
	for _, r := range []protocol.SoftwareRequest{
		{Operation: "install", Software: "supervisor; id", Version: "system"},
		{Operation: "install", Software: "supervisor", Version: "system", TargetDir: "/etc"},
		{Operation: "shell", Software: "supervisor", Version: "system"},
		{Operation: "inventory", Software: "supervisor", Version: "system"},
		{Operation: "install", Software: "supervisor", Version: "unverified-version"},
	} {
		if executor.Validate(r) == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	if err := executor.Validate(protocol.SoftwareRequest{Operation: "preflight", Software: "supervisor", Version: "system"}); err != nil {
		t.Fatal(err)
	}
}

func TestSoftwareBrokerBoundsOutputWithoutReportingSuccess(t *testing.T) {
	buffer := &brokerOutput{}
	data := strings.Repeat("x", (512<<10)+1)
	if n, err := buffer.Write([]byte(data)); err != nil || n != len(data) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if !buffer.overflow || buffer.value.Len() != 512<<10 {
		t.Fatalf("overflow=%v size=%d", buffer.overflow, buffer.value.Len())
	}
}
