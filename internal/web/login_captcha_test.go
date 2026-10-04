package web

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testCaptchaManager(t *testing.T) (*loginCaptchaManager, func() time.Time, *atomic.Int64) {
	t.Helper()
	var unix atomic.Int64
	clock := func() time.Time { return time.Unix(unix.Load(), 0) }
	manager, err := newLoginCaptchaManager(clock, func() (string, error) { return "ABCDE", nil }, bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return manager, clock, &unix
}

func issueTestCaptcha(t *testing.T, manager *loginCaptchaManager, client string) string {
	t.Helper()
	challenge, err := manager.Issue(client)
	if err != nil {
		t.Fatal(err)
	}
	image, err := manager.Image(client, challenge.ID)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(image))
	if err != nil || decoded.Bounds().Empty() {
		t.Fatalf("captcha image is not a valid PNG: bounds=%v err=%v", decoded.Bounds(), err)
	}
	if pngHasTextMetadata(image) {
		t.Fatal("captcha image contains a text metadata chunk")
	}
	return challenge.ID
}

func pngHasTextMetadata(data []byte) bool {
	for offset := 8; offset+12 <= len(data); {
		length := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		if length < 0 || offset+12+length > len(data) {
			return false
		}
		kind := string(data[offset+4 : offset+8])
		if kind == "tEXt" || kind == "zTXt" || kind == "iTXt" {
			return true
		}
		offset += 12 + length
		if kind == "IEND" {
			break
		}
	}
	return false
}

func TestLoginCaptchaRejectsMissingWrongExpiredAndReplayedChallenges(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		manager, _, _ := testCaptchaManager(t)
		if err := manager.Verify("198.51.100.10", "", "ABCDE"); err == nil {
			t.Fatal("missing challenge was accepted")
		}
	})
	t.Run("wrong consumes challenge", func(t *testing.T) {
		manager, _, _ := testCaptchaManager(t)
		id := issueTestCaptcha(t, manager, "198.51.100.10")
		if err := manager.Verify("198.51.100.10", id, "ABCDX"); err == nil {
			t.Fatal("wrong captcha answer was accepted")
		}
		if err := manager.Verify("198.51.100.10", id, "ABCDE"); err == nil {
			t.Fatal("challenge remained usable after a wrong answer")
		}
	})
	t.Run("expired", func(t *testing.T) {
		manager, _, unix := testCaptchaManager(t)
		id := issueTestCaptcha(t, manager, "198.51.100.10")
		unix.Add(int64(loginCaptchaTTL / time.Second))
		if err := manager.Verify("198.51.100.10", id, "ABCDE"); err == nil {
			t.Fatal("expired captcha was accepted")
		}
	})
	t.Run("replay", func(t *testing.T) {
		manager, _, _ := testCaptchaManager(t)
		id := issueTestCaptcha(t, manager, "198.51.100.10")
		if err := manager.Verify("198.51.100.10", id, "abcde"); err != nil {
			t.Fatalf("correct answer was rejected: %v", err)
		}
		if err := manager.Verify("198.51.100.10", id, "ABCDE"); err == nil {
			t.Fatal("replayed captcha was accepted")
		}
	})
	t.Run("client binding", func(t *testing.T) {
		manager, _, _ := testCaptchaManager(t)
		id := issueTestCaptcha(t, manager, "198.51.100.10")
		if err := manager.Verify("198.51.100.11", id, "39"); err == nil {
			t.Fatal("challenge was accepted from a different client")
		}
	})
}

func TestLoginCaptchaConcurrentConsumptionSucceedsAtMostOnce(t *testing.T) {
	manager, _, _ := testCaptchaManager(t)
	id := issueTestCaptcha(t, manager, "198.51.100.10")
	var successes atomic.Int64
	var wait sync.WaitGroup
	for range 32 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if manager.Verify("198.51.100.10", id, "ABCDE") == nil {
				successes.Add(1)
			}
		}()
	}
	wait.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful concurrent challenge consumptions = %d, want 1", got)
	}
}

func TestLoginCaptchaRateLimitsIssuanceAndAttempts(t *testing.T) {
	manager, _, _ := testCaptchaManager(t)
	for range loginCaptchaIssueLimit {
		if _, err := manager.Issue("198.51.100.10"); err != nil {
			t.Fatalf("issue %d unexpectedly limited: %v", loginCaptchaIssueLimit, err)
		}
	}
	if _, err := manager.Issue("198.51.100.10"); err != errLoginCaptchaLimited {
		t.Fatalf("extra issuance error = %v, want rate limited", err)
	}

	manager, _, _ = testCaptchaManager(t)
	for range loginCaptchaAttemptLimit {
		if err := manager.Verify("198.51.100.10", "missing", "wrong"); err == errLoginCaptchaLimited {
			t.Fatalf("attempt %d unexpectedly limited", loginCaptchaAttemptLimit)
		}
	}
	if err := manager.Verify("198.51.100.10", "missing", "wrong"); err != errLoginCaptchaLimited {
		t.Fatalf("extra attempt error = %v, want rate limited", err)
	}
}
