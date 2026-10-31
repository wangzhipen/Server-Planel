package hostexec

import (
	"strings"
	"testing"
)

// The end marker comes last, so truncating long output must not lose it: without
// it a finished command looks like it never ended.
func TestBoundedBufferKeepsTheEndOfLongOutput(t *testing.T) {
	buffer := &boundedBuffer{limit: 1024}
	buffer.WriteString(strings.Repeat("x", 4096))
	buffer.WriteString(strings.Repeat("y", 4096))
	buffer.WriteString("\n__SP_END__ 0\n")
	output := buffer.String()
	if !strings.Contains(output, "__SP_END__ 0") || !strings.Contains(output, "truncated") {
		t.Fatalf("the end was lost: %q", output[len(output)-64:])
	}
	if len(output) > 1024+boundedTail+64 {
		t.Fatalf("not bounded: %d bytes", len(output))
	}
}

func TestBoundedBufferCutsOnACharacterBoundary(t *testing.T) {
	buffer := &boundedBuffer{limit: 4}
	buffer.WriteString("\u4e2d\u6587\u5b57")
	if output := buffer.String(); !strings.HasPrefix(output, "\u4e2d\n") {
		t.Fatalf("output=%q", output)
	}
}
