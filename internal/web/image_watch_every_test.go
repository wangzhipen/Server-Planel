package web

import (
	"testing"
	"time"
)

func TestImageWatchEvery(t *testing.T) {
	for _, tc := range []struct {
		value       string
		first, each time.Duration
	}{
		{"", 10 * time.Minute, time.Hour},
		{"nonsense", 10 * time.Minute, time.Hour},
		{"1s", 10 * time.Minute, time.Hour},
		{"20s", 20 * time.Second, 20 * time.Second},
		{"2h", 10 * time.Minute, 2 * time.Hour},
	} {
		first, every := imageWatchEvery(tc.value)
		if first != tc.first || every != tc.each {
			t.Errorf("%q: got %v/%v, want %v/%v", tc.value, first, every, tc.first, tc.each)
		}
	}
}
