package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMachineHistoryAndGroup(t *testing.T) {
	lab := newLab(t.TempDir())
	if err := lab.saveMachine(labVM{ID: "cccccccccccc", Name: "db", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < labHistoryKeep+5; index++ {
		lab.rememberAction("cccccccccccc", "start", nil)
	}
	lab.rememberAction("cccccccccccc", "shutdown", errors.New("not running"))
	lab.rememberAction("image:x", "start", nil) // not a machine: ignored
	vm, err := lab.machine("cccccccccccc")
	if err != nil {
		t.Fatal(err)
	}
	if len(vm.History) != labHistoryKeep {
		t.Fatalf("kept %d entries", len(vm.History))
	}
	last := vm.History[len(vm.History)-1]
	if last.Kind != "action:shutdown" || !last.Failed || last.Detail != "not running" {
		t.Fatalf("last entry %+v", last)
	}

	group, note := "  web  ", "uses port 3306"
	if _, err := lab.reconfigure("cccccccccccc", labConfigRequest{Group: &group, Note: &note}); err != nil {
		t.Fatal(err)
	}
	vm, _ = lab.machine("cccccccccccc")
	if vm.Group != "web" || vm.Note != note {
		t.Fatalf("group %q note %q", vm.Group, vm.Note)
	}
	empty := ""
	if _, err := lab.reconfigure("cccccccccccc", labConfigRequest{Group: &empty}); err != nil {
		t.Fatal(err)
	}
	if vm, _ = lab.machine("cccccccccccc"); vm.Group != "" || vm.Note != note {
		t.Fatalf("clearing the group: group %q note %q", vm.Group, vm.Note)
	}
	long := strings.Repeat("x", 41)
	if _, err := lab.reconfigure("cccccccccccc", labConfigRequest{Group: &long}); err == nil {
		t.Fatal("a 41 character group was taken")
	}
	bad := "a\nb"
	if _, err := lab.reconfigure("cccccccccccc", labConfigRequest{Group: &bad}); err == nil {
		t.Fatal("a group on two lines was taken")
	}
}
