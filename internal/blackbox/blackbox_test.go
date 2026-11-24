package blackbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func point(at time.Time, cpu, memory float64) []float64 {
	row := make([]float64, Columns)
	row[ColTime], row[ColCPU], row[ColMemory] = float64(at.Unix()), cpu, memory
	return row
}

func TestRecorderKeepsTheWindowAndSealsIt(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	now := start
	recorder := &Recorder{Dir: t.TempDir(), Interval: 1, Now: func() time.Time { return now }}
	t.Cleanup(recorder.Close)
	// 50 minutes of readings: the first ten fall out of the kept window.
	for second := 0; second < 50*60; second++ {
		now = start.Add(time.Duration(second) * time.Second)
		if err := recorder.Record(point(now, float64(second%100), 40+float64(second)/300)); err != nil {
			t.Fatal(err)
		}
		if second%10 == 0 {
			if err := recorder.RecordTop(Top{At: now.Unix(), Procs: []Proc{{PID: 7, Name: "java", CPU: 50, Memory: 10 + float64(second)/120}}, Connections: 12}); err != nil {
				t.Fatal(err)
			}
		}
	}
	files := recorder.files()
	if len(files) > int(Keep/time.Minute)+1 || files[0].minute < start.Add(10*time.Minute).Unix()/60-1 {
		t.Fatalf("kept %d files from minute %d", len(files), files[0].minute)
	}
	if last, ok := recorder.Last(); !ok || !last.Equal(now.Truncate(time.Second)) {
		t.Fatalf("last = %v %v", last, ok)
	}
	name, err := recorder.Seal(ReasonManual, "test", now.Add(-Before), now)
	if err != nil {
		t.Fatal(err)
	}
	segment, err := recorder.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	if len(segment.Points) != int(Before/time.Second)+1 || len(segment.Tops) != 180 || segment.Reason != ReasonManual {
		t.Fatalf("segment has %d points, %d tops", len(segment.Points), len(segment.Tops))
	}
	summary := Summarize(segment)
	if summary.Grower == nil || summary.Grower.Name != "java" || summary.Busiest != "java" || summary.PeakCPU.Value != 99 {
		t.Fatalf("summary = %+v %+v", summary, summary.Grower)
	}
	if sealed := recorder.Sealed(); len(sealed) != 1 || sealed[0] != name {
		t.Fatalf("sealed = %v", sealed)
	}
	recorder.Uploaded(name)
	if sealed := recorder.Sealed(); len(sealed) != 0 {
		t.Fatalf("after upload = %v", sealed)
	}
}

func TestRecorderSkipsALineCutShort(t *testing.T) {
	now := time.Date(2026, 11, 24, 8, 0, 30, 0, time.UTC)
	recorder := &Recorder{Dir: t.TempDir(), Now: func() time.Time { return now }}
	for i := 0; i < 5; i++ {
		_ = recorder.Record(point(now.Add(time.Duration(i)*time.Second), 10, 20))
	}
	recorder.Close()
	path := filepath.Join(recorder.Dir, recorder.files()[0].path[len(recorder.Dir)+1:])
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString(`{"p":[1764`)
	_ = file.Close()
	points, _ := recorder.read(now.Add(-time.Minute), now.Add(time.Minute))
	if len(points) != 5 {
		t.Fatalf("points = %d", len(points))
	}
}

func TestRequestsWaitForTheWindowToEnd(t *testing.T) {
	now := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	recorder := &Recorder{Dir: dir, Now: func() time.Time { return now }}
	t.Cleanup(recorder.Close)
	_ = recorder.Record(point(now.Add(-time.Minute), 10, 20))
	recorder.Request(ReasonAlert, "CPU high", now)
	recorder.Request(ReasonAlert, "memory high", now.Add(time.Minute))
	if recorder.Pending() != 1 || recorder.Due(false) != 0 {
		t.Fatal("one request, not due yet")
	}
	// A restarted Agent still has it.
	again := &Recorder{Dir: dir, Now: func() time.Time { return now }}
	if again.Pending() != 1 {
		t.Fatal("pending request lost on restart")
	}
	now = now.Add(After + time.Minute + time.Second)
	if again.Due(false) != 1 || again.Pending() != 0 {
		t.Fatal("due request not sealed")
	}
	segment, err := again.Load(again.Sealed()[0])
	if err != nil || segment.Detail != "CPU high; memory high" || !segment.To.Equal(time.Date(2026, 11, 24, 8, 6, 0, 0, time.UTC)) {
		t.Fatalf("segment = %+v %v", segment, err)
	}
}

func TestStartFindsAnUncleanReboot(t *testing.T) {
	now := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	recorder := &Recorder{Dir: dir, Now: func() time.Time { return now }}
	if unclean, err := recorder.Start("boot-1"); err != nil || unclean {
		t.Fatalf("first start = %v %v", unclean, err)
	}
	for i := 0; i < 120; i++ {
		_ = recorder.Record(point(now.Add(time.Duration(i)*time.Second), 10, 50+float64(i)/3))
	}
	recorder.Close()
	// Same boot (the Agent was restarted, not the host): no segment.
	if unclean, _ := (&Recorder{Dir: dir, Now: func() time.Time { return now }}).Start("boot-1"); unclean {
		t.Fatal("an Agent restart is not a reboot")
	}
	now = now.Add(10 * time.Minute)
	after := &Recorder{Dir: dir, Now: func() time.Time { return now }}
	unclean, err := after.Start("boot-2")
	if err != nil || !unclean || len(after.Sealed()) != 1 {
		t.Fatalf("unclean reboot = %v %v %v", unclean, err, after.Sealed())
	}
	segment, _ := after.Load(after.Sealed()[0])
	if segment.Reason != ReasonReboot || len(segment.Points) != 120 {
		t.Fatalf("reboot segment = %s %d", segment.Reason, len(segment.Points))
	}
	// A clean stop clears the marker: the next boot is not unclean.
	after.Stop()
	if unclean, _ := (&Recorder{Dir: dir}).Start("boot-3"); unclean {
		t.Fatal("clean stop then reboot reported as unclean")
	}
}

func TestCheckRejectsBadSegments(t *testing.T) {
	now := time.Now()
	good := Segment{Reason: ReasonManual, From: now.Add(-time.Minute), To: now, Points: [][]float64{point(now, 1, 2)}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Segment{
		{Reason: "nope", From: good.From, To: good.To},
		{Reason: ReasonManual, From: now, To: now.Add(-time.Minute)},
		{Reason: ReasonManual, From: now.Add(-3 * time.Hour), To: now},
		{Reason: ReasonManual, From: good.From, To: good.To, Points: [][]float64{{1, 2}}},
	} {
		if bad.Check() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
