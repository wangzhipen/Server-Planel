package mcp

import "testing"

func TestBuiltinToolDescriptorsAreReadinessComplete(t *testing.T) {
	for _, manifest := range BuiltinManifests() {
		for _, tool := range manifest.Tools {
			if tool.Name == "" || tool.Permission == "" || tool.Connector == "" || tool.Category == "" || tool.Capability == "" {
				t.Fatalf("tool %q has incomplete identity/permission metadata", tool.Name)
			}
			if tool.Timeout <= 0 || tool.MaxOutput <= 0 {
				t.Fatalf("tool %q has unbounded timeout/output metadata", tool.Name)
			}
			if !tool.ReadOnly {
				if !tool.RequiresConfirmation || tool.Risk == "" || tool.Confirmation == "" {
					t.Fatalf("mutating tool %q lacks confirmation/risk metadata", tool.Name)
				}
			}
			if tool.InputSchema.Type != "object" || tool.OutputSchema.Type == "" {
				t.Fatalf("tool %q has incomplete schemas", tool.Name)
			}
		}
	}
}
