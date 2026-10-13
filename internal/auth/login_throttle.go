package auth

import (
	"strings"
	"sync"
	"time"
)

// loginThrottle slows password guessing without letting a stranger lock the
// real user out. Failures are counted per (account, client address) pair, so
// an attacker exhausting the attempts for "admin" only blocks their own
// address; a looser per-address cap stops one address from spraying many
// account names. State is in memory: a restart forgives, which is acceptable
// for a single-node panel and avoids writes on every failed attempt.
type loginThrottle struct {
	mu      sync.Mutex
	entries map[string]*throttleEntry
}

type throttleEntry struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

// addressFailureFactor is how many more failures one address may make across
// all account names than it may make against a single account.
const addressFailureFactor = 4

const throttleMaxEntries = 10000

func pairKey(username, address string) string {
	return "u:" + strings.ToLower(strings.TrimSpace(username)) + "|" + address
}

func addressKey(address string) string { return "a:" + address }

// locked reports whether this username/address pair, or the address itself,
// is currently blocked.
func (t *loginThrottle) locked(username, address string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, key := range []string{pairKey(username, address), addressKey(address)} {
		if entry := t.entries[key]; entry != nil && entry.lockedUntil.After(now) {
			return true
		}
	}
	return false
}

// fail records a failed attempt and reports whether it caused a lock.
func (t *loginThrottle) fail(username, address string, max int, lockFor time.Duration, now time.Time) bool {
	if max <= 0 || lockFor <= 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries == nil {
		t.entries = map[string]*throttleEntry{}
	}
	if len(t.entries) >= throttleMaxEntries {
		t.pruneLocked(now, lockFor)
	}
	locked := false
	for _, item := range []struct {
		key   string
		limit int
	}{{pairKey(username, address), max}, {addressKey(address), max * addressFailureFactor}} {
		entry := t.entries[item.key]
		if entry == nil || now.Sub(entry.windowStart) > lockFor {
			entry = &throttleEntry{windowStart: now}
			t.entries[item.key] = entry
		}
		entry.failures++
		if entry.failures >= item.limit {
			entry.lockedUntil = now.Add(lockFor)
			entry.failures = 0
			entry.windowStart = now
			locked = true
		}
	}
	return locked
}

// succeed forgets the failures of a pair that has now signed in.
func (t *loginThrottle) succeed(username, address string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, pairKey(username, address))
}

func (t *loginThrottle) pruneLocked(now time.Time, window time.Duration) {
	for key, entry := range t.entries {
		if !entry.lockedUntil.After(now) && now.Sub(entry.windowStart) > window {
			delete(t.entries, key)
		}
	}
	// Still full (a flood of fresh addresses): drop unlocked entries first so
	// active locks survive.
	if len(t.entries) >= throttleMaxEntries {
		for key, entry := range t.entries {
			if !entry.lockedUntil.After(now) {
				delete(t.entries, key)
			}
		}
	}
}
