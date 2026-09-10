package runtimecontract

import (
	"testing"
	"time"
)

func TestBrokerScopesUserOwnedEventsAndKeepsBroadcastEvents(t *testing.T) {
	broker := NewBrokerWithBuffer(2)
	userOne, cancelOne := broker.SubscribeFor("user-1")
	defer cancelOne()
	userTwo, cancelTwo := broker.SubscribeFor("user-2")
	defer cancelTwo()
	broker.Publish(Event{Type: RuntimeEventTaskProgress, UserID: "user-1", TaskID: "task-1"})
	broker.Publish(Event{Type: RuntimeEventHostOffline, HostID: "host-1", Timestamp: time.Now().UTC().Format(time.RFC3339)})
	if event := <-userOne; event.TaskID != "task-1" {
		t.Fatalf("user one received %#v", event)
	}
	if event := <-userTwo; event.Type != RuntimeEventHostOffline {
		t.Fatalf("user two received %#v", event)
	}
	select {
	case event := <-userTwo:
		t.Fatalf("user two received user one event %#v", event)
	default:
	}
}
