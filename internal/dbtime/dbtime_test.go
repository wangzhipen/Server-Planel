package dbtime

import (
	"testing"
	"time"
)

func TestScanTakesTimesAndCompatibilityStrings(t *testing.T) {
	want := time.Date(2026, 10, 26, 8, 3, 55, 529390040, time.UTC)
	for _, value := range []any{want, want.In(time.FixedZone("CST", 8*3600)), want.Format(time.RFC3339Nano), []byte(want.Format(time.RFC3339Nano))} {
		var got Time
		if err := got.Scan(value); err != nil || !got.Valid || !got.Time.Equal(want) {
			t.Fatalf("%T: %+v %v", value, got, err)
		}
		var field time.Time
		if err := (Into{Target: &field}).Scan(value); err != nil || !field.Equal(want) {
			t.Fatalf("into %T: %v %v", value, field, err)
		}
	}
	var empty Time
	if err := empty.Scan(nil); err != nil || empty.Valid || empty.Ptr() != nil {
		t.Fatalf("null: %+v %v", empty, err)
	}
	if err := empty.Scan("yesterday"); err == nil {
		t.Fatal("garbage accepted")
	}
}
