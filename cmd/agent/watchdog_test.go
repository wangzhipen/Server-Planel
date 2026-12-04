package main

import (
	"testing"
	"time"
)

func TestWatchdogBeatIsHalfTheIntervalWithinBounds(t *testing.T) {
	cases := map[string]time.Duration{
		"300000000": time.Minute,      // 300 s: capped at a minute
		"60000000":  30 * time.Second, // 60 s
		"1000000":   time.Second,      // 1 s: half is below the floor
		"":          time.Minute,
		"abc":       30 * time.Second,
	}
	for usec, want := range cases {
		if got := watchdogBeat(usec); got != want {
			t.Errorf("watchdogBeat(%q) = %s, want %s", usec, got, want)
		}
	}
}

func TestAgentAliveOnlyWhileTheLoopTurns(t *testing.T) {
	now := time.Now()
	if agentAlive(0, now, time.Minute) {
		t.Fatal("alive before the first turn")
	}
	if !agentAlive(now.Add(-30*time.Second).UnixNano(), now, time.Minute) {
		t.Fatal("not alive 30 s after a turn")
	}
	if agentAlive(now.Add(-2*time.Minute).UnixNano(), now, time.Minute) {
		t.Fatal("alive two minutes after the last turn")
	}
}
