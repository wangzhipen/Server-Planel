package k8s

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestThrottleLimitsTheReadRate(t *testing.T) {
	body := io.NopCloser(strings.NewReader(strings.Repeat("x", 3000)))
	start := time.Now()
	data, err := io.ReadAll(Throttle(body, 1000))
	if err != nil || len(data) != 3000 {
		t.Fatal(len(data), err)
	}
	// One second of burst, then 1000 bytes per second.
	if elapsed := time.Since(start); elapsed < 1800*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("3000 bytes at 1000/s took %v", elapsed)
	}
}
