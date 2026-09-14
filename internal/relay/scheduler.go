package relay

import (
	"context"
	"encoding/json"
	"sync"
)

// WeightedPriorityQueue is a bounded deficit round-robin queue. Control input
// (P0) is serviced immediately, while bulk/file traffic (P3) still receives a
// bounded share and cannot starve indefinitely.
type WeightedPriorityQueue struct {
	mu       sync.Mutex
	capacity int
	queues   [4][][]byte
	deficit  [4]int
	notify   chan struct{}
}

func NewWeightedPriorityQueue(capacity int) *WeightedPriorityQueue {
	if capacity <= 0 {
		capacity = 64
	}
	return &WeightedPriorityQueue{capacity: capacity, notify: make(chan struct{}, 1)}
}

func (q *WeightedPriorityQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	total := 0
	for _, items := range q.queues {
		total += len(items)
	}
	return total
}

func (q *WeightedPriorityQueue) Enqueue(priority int, payload []byte) bool {
	if q == nil || len(payload) == 0 {
		return len(payload) == 0
	}
	if priority < 0 {
		priority = 0
	}
	if priority > 3 {
		priority = 3
	}
	q.mu.Lock()
	total := 0
	for _, items := range q.queues {
		total += len(items)
	}
	if total >= q.capacity {
		q.mu.Unlock()
		return false
	}
	q.queues[priority] = append(q.queues[priority], append([]byte(nil), payload...))
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
	return true
}

func (q *WeightedPriorityQueue) Receive(ctx context.Context, closed <-chan struct{}) ([]byte, error) {
	for {
		q.mu.Lock()
		weights := [4]int{8, 4, 2, 1}
		for round := 0; round < 4; round++ {
			for priority := 0; priority < 4; priority++ {
				q.deficit[priority] += weights[priority]
				if len(q.queues[priority]) > 0 && q.deficit[priority] >= 1 {
					value := q.queues[priority][0]
					q.queues[priority] = q.queues[priority][1:]
					q.deficit[priority]--
					q.mu.Unlock()
					return value, nil
				}
			}
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-closed:
			return nil, ErrSessionExpired
		case <-q.notify:
		}
	}
}

func framePriority(payload []byte) int {
	var frame struct {
		Type        string `json:"type"`
		Purpose     string `json:"purpose"`
		ChannelType string `json:"channelType"`
	}
	if json.Unmarshal(payload, &frame) != nil {
		return 3
	}
	switch frame.Type {
	case "input", "resize":
		return 0
	case "open", "close", "error", "ping", "pong":
		return 2
	}
	switch frame.Purpose {
	case "shell", "powershell", "terminal":
		return 0
	case "rdp", "vnc":
		return 1
	case "operations", "docker", "database", "software":
		return 2
	case "file", "transfer":
		return 3
	}
	if frame.ChannelType == "shell" || frame.ChannelType == "powershell" {
		return 0
	}
	return 2
}
