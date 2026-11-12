package market

import (
	"os"
	"strings"
	"testing"
)

const matrixPath = "../../docs/manual/software-compat.md"

// TestCompatMatrixIsCurrent keeps the published matrix in step with the
// catalog. Regenerate with UPDATE_COMPAT=1.
func TestCompatMatrixIsCurrent(t *testing.T) {
	want := MatrixMarkdown()
	if os.Getenv("UPDATE_COMPAT") == "1" {
		if err := os.WriteFile(matrixPath, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(matrixPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatal("docs/manual/software-compat.md is out of date: UPDATE_COMPAT=1 go test ./internal/market/ -run TestCompatMatrixIsCurrent")
	}
}

func TestCompatMatrixShowsRealDifferences(t *testing.T) {
	text := MatrixMarkdown()
	for _, mark := range []string{"✓", "✗"} {
		if !strings.Contains(text, mark) {
			t.Fatalf("matrix has no %s", mark)
		}
	}
	// Every app appears.
	for _, entry := range Apps() {
		if !strings.Contains(text, "| "+entry.Name+" |") {
			t.Fatalf("%s missing", entry.Name)
		}
	}
}
