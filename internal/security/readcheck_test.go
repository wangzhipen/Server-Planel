package security

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrecheckCoalescesReadsAndExpires(t *testing.T) {
	s, _ := newTestService(t)
	var calls atomic.Int32
	s.Runner = func(context.Context, string, string, time.Duration) (string, int, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return "os\tLinux\npm\tyum\nroot\t1\nfree\t1000\nmem\t1000\nsystemd\t1\n__PRECHECK_END__\n", 0, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.Precheck(context.Background(), "h")
			if err != nil || result.OS != "Linux" {
				t.Errorf("%+v %v", result, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate metadata calls: %d", calls.Load())
	}
	now := s.now().Add(16 * time.Second)
	s.Now = func() time.Time { return now }
	if _, err := s.Precheck(context.Background(), "h"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestReadonlyRetryIsBoundedAndTyped(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{{ErrHostUnavailable, 2}, {ErrCheckFailed, 1}, {errors.New("permission denied"), 1}} {
		calls := 0
		err := retryHostRead(context.Background(), func() error { calls++; return tc.err })
		if err == nil || calls != tc.want {
			t.Fatalf("%v calls=%d", err, calls)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	_ = retryHostRead(ctx, func() error { calls++; return ErrHostUnavailable })
	if calls != 1 {
		t.Fatal(calls)
	}
}
