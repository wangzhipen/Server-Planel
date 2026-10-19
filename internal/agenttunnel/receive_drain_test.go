package agenttunnel

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"testing"
)

func TestReceiveDrainsCompletedResultBeforeTransportClosure(t *testing.T) {
	for _, relay := range []bool{false, true} {
		for i := 0; i < 100; i++ {
			incoming := make(chan protocol.TunnelFrame, 2)
			done := make(chan struct{})
			incoming <- protocol.TunnelFrame{Type: "data", SessionID: "completed", Sequence: 1}
			incoming <- protocol.TunnelFrame{Type: "closed", SessionID: "completed", Sequence: 2}
			close(done)
			channel := &Channel{value: &channel{incoming: incoming, done: done}}
			if relay {
				channel = &Channel{relay: &relayChannel{incoming: incoming, done: done}}
			}
			for _, seq := range []uint64{1, 2} {
				frame, err := channel.Receive(context.Background())
				if err != nil || frame.Sequence != seq {
					t.Fatalf("relay=%v lost queued result: frame=%v err=%v", relay, frame, err)
				}
			}
			if _, err := channel.Receive(context.Background()); !errors.Is(err, ErrSession) {
				t.Fatalf("closed transport error=%v", err)
			}
		}
	}
}
