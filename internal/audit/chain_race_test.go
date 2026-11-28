package audit

import (
	"context"
	"testing"
)

// A record written while the chain is being verified does not look like a
// broken chain.
func TestVerifyWhileRecording(t *testing.T) {
	service, _ := chainService(t)
	recordN(t, service, 300)
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := service.Record(context.Background(), Event{UserID: "u1", Action: "host.update", Outcome: "success"}); err != nil {
				done <- err
				return
			}
		}
	}()
	for range 60 {
		if result := verify(t, service); !result.Intact {
			close(stop)
			<-done
			t.Fatalf("false alarm: %+v", result)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
