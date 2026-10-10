package deployment

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"testing"
	"time"
)

func TestDownloadFrameIdleBudgetRenewsAndReleasesTimers(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := time.Now()
	for i := 0; i < 3; i++ {
		var child context.Context
		_, err := receiveDownloadFrame(parent, func(ctx context.Context) (protocol.TunnelFrame, error) {
			child = ctx
			select {
			case <-time.After(40 * time.Millisecond):
				return protocol.TunnelFrame{Type: "data"}, nil
			case <-ctx.Done():
				return protocol.TunnelFrame{}, ctx.Err()
			}
		}, 100*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(child.Err(), context.Canceled) {
			t.Fatal("completed frame retained idle timer")
		}
	}
	if time.Since(started) < 100*time.Millisecond {
		t.Fatal("test did not cross a single idle window")
	}
}

func TestDownloadFrameStallAndParentCancellationAreBounded(t *testing.T) {
	receive := func(ctx context.Context) (protocol.TunnelFrame, error) {
		<-ctx.Done()
		return protocol.TunnelFrame{}, ctx.Err()
	}
	if _, err := receiveDownloadFrame(context.Background(), receive, 5*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("stalled frame did not expire")
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := receiveDownloadFrame(parent, receive, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal("aggregate cancellation did not reach reader")
	}
}
