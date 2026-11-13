package api

import (
	"errors"
	"testing"
)

func TestWaitingFailureNamesWhyTheChangeDidNotRun(t *testing.T) {
	cases := []struct {
		result map[string]any
		err    error
		want   string
	}{
		{map[string]any{"status": "failed", "error": " invalid port name \n"}, nil, "invalid port name"},
		{map[string]any{"status": "failed", "error": errors.New("host offline")}, nil, "host offline"},
		{nil, errors.New("host is read-only for the assistant"), "host is read-only for the assistant"},
		{map[string]any{"status": "failed"}, nil, ""},
	}
	for _, item := range cases {
		if got := waitingFailure(item.result, item.err); got != item.want {
			t.Fatalf("waitingFailure(%v, %v) = %q, want %q", item.result, item.err, got, item.want)
		}
	}
}
