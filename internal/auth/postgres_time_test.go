package auth

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// compatRow hands Scan the values the panel's PostgreSQL connection really
// delivers: internal/postgres turns every timestamptz into an RFC 3339
// string. Invitations, the email card and the passkey list scanned straight
// into time.Time / sql.NullTime, which only works on SQLite, so on
// production every invite link said "unavailable" and the list failed (r393).
type compatRow []any

func (r compatRow) Scan(dest ...any) error {
	if len(dest) != len(r) {
		return fmt.Errorf("scan: %d targets for %d values", len(dest), len(r))
	}
	for i, value := range r {
		if scanner, ok := dest[i].(sql.Scanner); ok {
			if err := scanner.Scan(value); err != nil {
				return err
			}
			continue
		}
		target := reflect.ValueOf(dest[i]).Elem()
		source := reflect.ValueOf(value)
		if value == nil || !source.Type().AssignableTo(target.Type()) {
			return fmt.Errorf("scan: cannot store %T into %s", value, target.Type())
		}
		target.Set(source)
	}
	return nil
}

func TestInviteScansTheTimestampsPostgreSQLDelivers(t *testing.T) {
	invite, err := scanInvite(compatRow{"i1", "a@example.com", "operator", "", `["h1"]`, "u1", "dapeng",
		"2026-11-16T04:26:00.123Z", "2026-11-19T04:26:00Z", nil, "", nil})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if want := time.Date(2026, 11, 19, 4, 26, 0, 0, time.UTC); !invite.ExpiresAt.Equal(want) || invite.CreatedAt.IsZero() {
		t.Fatalf("times: created %v expires %v", invite.CreatedAt, invite.ExpiresAt)
	}
	if !invite.UsedAt.IsZero() || !invite.RevokedAt.IsZero() || len(invite.HostIDs) != 1 {
		t.Fatalf("invite: %+v", invite)
	}
	used, err := scanInvite(compatRow{"i2", "b@example.com", "viewer", "", `[]`, "u1", "", "2026-11-16T04:26:00Z", "2026-11-17T04:26:00Z", "2026-11-16T05:00:00Z", "u9", nil})
	if err != nil || used.UsedAt.IsZero() {
		t.Fatalf("used invite: %+v %v", used, err)
	}
	if _, err := scanInvite(compatRow{"i3", "c@example.com", "viewer", "", `[]`, "u1", "", "not a time", "2026-11-17T04:26:00Z", nil, "", nil}); err == nil {
		t.Fatal("a broken timestamp must not scan as zero silently")
	}
}

// Every PostgreSQL store in this package reads timestamps through
// internal/dbtime (or an explicit ::text cast); sql.NullTime and scanning
// into a time.Time field fail on every row there.
func TestPostgresStoresNeverScanTimesDirectly(t *testing.T) {
	files, err := filepath.Glob("*postgres*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v %v", files, err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for number, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "sql.NullTime") {
				t.Errorf("%s:%d scans sql.NullTime; use dbtime.Time", file, number+1)
			}
			if strings.Contains(line, ".Scan(") && (strings.Contains(line, "At,") || strings.Contains(line, "At)")) && strings.Contains(line, "&") {
				for _, field := range []string{".CreatedAt", ".ExpiresAt", ".UsedAt", ".RevokedAt", ".LastUsedAt", ".VerifiedAt"} {
					if strings.Contains(line, "&item"+field) || strings.Contains(line, "&invite"+field) || strings.Contains(line, "&state"+field) {
						t.Errorf("%s:%d scans %s straight into time.Time; use dbtime.Into", file, number+1, field)
					}
				}
			}
		}
	}
}
