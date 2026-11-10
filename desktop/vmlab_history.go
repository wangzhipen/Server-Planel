package main

import (
	"strings"
	"time"
)

// A machine keeps its last labHistoryKeep events: what the lab did on its
// own (restarted after a crash, paused on a full disk), what a person did
// (start, snapshot) and how the long jobs on it ended. The page shows them
// on the machine's Events tab.
const labHistoryKeep = 60

type labHistory struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`             // an event name, "action:<what>" or "job:<kind>"
	Detail string    `json:"detail,omitempty"` // what it said, or why it failed
	Failed bool      `json:"failed,omitempty"`
}

func appendHistory(vm *labVM, entry labHistory) {
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	if len(entry.Detail) > 300 {
		entry.Detail = entry.Detail[:300]
	}
	vm.History = append(vm.History, entry)
	if len(vm.History) > labHistoryKeep {
		vm.History = vm.History[len(vm.History)-labHistoryKeep:]
	}
}

// remember adds an entry to a machine's events; a machine that is gone is
// left alone.
func (l *Lab) remember(id string, entry labHistory) {
	if id == "" || strings.Contains(id, ":") {
		return
	}
	if _, err := l.machine(id); err != nil {
		return
	}
	_ = l.updateMachine(id, func(vm *labVM) { appendHistory(vm, entry) })
}

// rememberAction records what a person asked of a machine and whether it worked.
func (l *Lab) rememberAction(id, action string, err error) {
	entry := labHistory{Kind: "action:" + action}
	if err != nil {
		entry.Detail, entry.Failed = err.Error(), true
	}
	l.remember(id, entry)
}
