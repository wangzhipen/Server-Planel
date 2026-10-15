package aiauto

import (
	"testing"
	"time"
)

func TestTaskDue(t *testing.T) {
	location := time.FixedZone("CST", 8*3600)
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 10, day, hour, minute, 0, 0, location) }
	daily := Task{Enabled: true, RunAs: "admin", Every: "daily", Hour: 9, Minute: 0}
	if taskDue(daily, at(15, 8, 59)) || !taskDue(daily, at(15, 9, 1)) || taskDue(daily, at(15, 10, 0)) {
		t.Fatal("daily task runs in its 09:00 slot only")
	}
	ran := at(15, 9, 1)
	daily.LastRunAt = &ran
	if taskDue(daily, at(15, 9, 5)) || !taskDue(daily, at(16, 9, 0)) {
		t.Fatal("daily task runs once a day")
	}
	weekly := Task{Enabled: true, RunAs: "admin", Every: "weekly", Weekday: 1, Hour: 9}
	if taskDue(weekly, at(15, 9, 0)) || !taskDue(weekly, at(19, 9, 0)) { // the 15th is a Thursday, the 19th a Monday
		t.Fatal("weekly task runs on its weekday")
	}
	hourly := Task{Enabled: true, RunAs: "admin", Every: "hours", EveryHours: 6}
	if !taskDue(hourly, at(15, 9, 0)) {
		t.Fatal("a new interval task runs at once")
	}
	hourly.LastRunAt = &ran
	if taskDue(hourly, at(15, 14, 0)) || !taskDue(hourly, at(15, 15, 1)) {
		t.Fatal("interval task waits its hours")
	}
	off := daily
	off.Enabled, off.LastRunAt = false, nil
	if taskDue(off, at(15, 9, 1)) {
		t.Fatal("disabled tasks never run")
	}
}

func TestTaskNormalizedDefaults(t *testing.T) {
	task, err := Task{Name: " 磁盘检查 ", Prompt: "看磁盘", Every: "odd", Hour: 30, Notify: "x"}.normalized()
	if err != nil || task.Every != "daily" || task.Hour != 9 || task.Notify != "issues" || task.Name != "磁盘检查" {
		t.Fatalf("task = %+v err=%v", task, err)
	}
	if _, err := (Task{Name: "x"}).normalized(); err == nil {
		t.Fatal("a task needs a prompt")
	}
}
