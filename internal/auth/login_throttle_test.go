package auth

import (
	"testing"
	"time"
)

func TestLoginThrottleLocksOnlyTheGuessingAddress(t *testing.T) {
	var throttle loginThrottle
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 4; i++ {
		if throttle.fail("admin", "203.0.113.9", 5, 15*time.Minute, now) {
			t.Fatalf("locked after %d failures", i+1)
		}
	}
	if !throttle.fail("Admin", "203.0.113.9", 5, 15*time.Minute, now) {
		t.Fatal("fifth failure from the same address should lock")
	}
	if !throttle.locked("admin", "203.0.113.9", now.Add(time.Minute)) {
		t.Fatal("guessing address should be locked")
	}
	if throttle.locked("admin", "198.51.100.7", now.Add(time.Minute)) {
		t.Fatal("the real user's address must not be locked by someone else's guesses")
	}
	if throttle.locked("admin", "203.0.113.9", now.Add(16*time.Minute)) {
		t.Fatal("lock should expire")
	}
}

func TestLoginThrottleCapsSprayingFromOneAddress(t *testing.T) {
	var throttle loginThrottle
	now := time.Unix(1_800_000_000, 0)
	locked := false
	for i := 0; i < 5*addressFailureFactor; i++ {
		locked = throttle.fail("user"+string(rune('a'+i)), "203.0.113.9", 5, 15*time.Minute, now)
	}
	if !locked || !throttle.locked("someone-else", "203.0.113.9", now) {
		t.Fatal("an address trying many account names should be blocked")
	}
}

func TestLoginThrottleSuccessClearsPair(t *testing.T) {
	var throttle loginThrottle
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 4; i++ {
		throttle.fail("admin", "198.51.100.7", 5, 15*time.Minute, now)
	}
	throttle.succeed("admin", "198.51.100.7")
	if throttle.fail("admin", "198.51.100.7", 5, 15*time.Minute, now) {
		t.Fatal("a successful sign-in should reset the pair's count")
	}
}
