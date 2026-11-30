package panelbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

type memoryKV map[string]string

func (m memoryKV) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m memoryKV) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func TestComputerCopies(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	copies := &Copies{KV: memoryKV{}, Now: func() time.Time { return now }}
	good, bad := strings.Repeat("a", 64), strings.Repeat("b", 64)
	first := "panel-backup-20261201T030000Z.tar.gz"
	stored := func(name string) string {
		if name == first {
			return good
		}
		return ""
	}
	report := func(in ComputerCopy) error { _, err := copies.Report(ctx, in, stored); return err }
	if report(ComputerCopy{ID: "pc-000001", Computer: "PC"}) != ErrNoCopy {
		t.Fatal("a computer nobody enrolled may report")
	}
	code := "ABCDE-FGHJK-MNPQR-STVWX-01234"
	hash := sha256.Sum256([]byte(code))
	if _, err := copies.Enroll(ctx, ComputerCopy{ID: "pc-000001", Computer: "PC", CodeHash: hex.EncodeToString(hash[:])}); err != nil {
		t.Fatal(err)
	}
	if copies.Allows(ctx, "pc-000001", code) != nil || copies.Allows(ctx, "pc-000001", "ABCDE-FGHJK-MNPQR-STVWX-01235") == nil || copies.Allows(ctx, "pc-000002", code) != ErrNoCopy {
		t.Fatal("only the enrolled code downloads")
	}
	if report(ComputerCopy{ID: "pc-000001", Computer: "PC\n1"}) != nil || copies.Covered(ctx) {
		t.Fatal("turned on is not yet a copy")
	}
	for _, in := range []ComputerCopy{
		{ID: "x"},
		{ID: "pc-000001", Name: "zz/etc/passwd", SHA256: good, Kept: 1},
		{ID: "pc-000001", Name: first, SHA256: bad, Kept: 1},
		{ID: "pc-000001", Name: "panel-backup-20991201T030000Z.tar.gz", SHA256: good, Kept: 1},
	} {
		if report(in) == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
	if err := report(ComputerCopy{ID: "pc-000001", Computer: "PC", Name: first, SHA256: good, Size: 5, Kept: 1}); err != nil || !copies.Covered(ctx) {
		t.Fatal(err)
	}
	// A heartbeat repeating the same copy must not make it look fresh, also
	// when the panel no longer has that bundle.
	now = now.Add(4 * 24 * time.Hour)
	good = strings.Repeat("c", 64)
	if err := report(ComputerCopy{ID: "pc-000001", Computer: "PC", Name: first, SHA256: strings.Repeat("a", 64), Kept: 1, Drill: &CopyDrill{OK: true, Tables: 9}}); err != nil {
		t.Fatal(err)
	}
	list, _ := copies.List(ctx)
	if copies.Covered(ctx) || len(list) != 1 || !list[0].Stale(now) || list[0].Drill == nil || list[0].SeenAt != now {
		t.Fatalf("%+v", list)
	}
	if err := report(ComputerCopy{ID: "pc-000001", Computer: "PC"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := copies.List(ctx); list[0].Name != "" {
		t.Fatal("lost copies still count")
	}
	if _, ok, _ := copies.Remove(ctx, "pc-000001"); !ok {
		t.Fatal("not removed")
	}
}
