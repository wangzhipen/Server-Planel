package ai

import "testing"

func TestSystemPromptFitsItsBudget(t *testing.T) {
	for _, reasoning := range []bool{false, true} {
		if size := len(systemPrompt(reasoning)); size > DefaultContextBudget.SystemChars {
			t.Fatalf("the end of the prompt would be cut off: %d > %d bytes", size, DefaultContextBudget.SystemChars)
		}
	}
}
