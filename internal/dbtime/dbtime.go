// Package dbtime scans timestamps the way the panel's PostgreSQL connection
// delivers them: the compatibility layer (internal/postgres) turns every
// timestamptz into an RFC 3339 string for the stores written for SQLite, so
// a store scanning straight into time.Time or sql.NullTime fails on every
// row. Scan into a Time instead; it takes a time.Time or such a string.
package dbtime

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// Time is a nullable timestamp column.
type Time struct {
	Time  time.Time
	Valid bool
}

func (t *Time) Scan(value any) error {
	switch typed := value.(type) {
	case nil:
		*t = Time{}
	case time.Time:
		*t = Time{Time: typed.UTC(), Valid: true}
	case string:
		return t.parse(typed)
	case []byte:
		return t.parse(string(typed))
	default:
		return fmt.Errorf("dbtime: cannot scan %T", value)
	}
	return nil
}

func (t *Time) parse(text string) error {
	if text == "" {
		*t = Time{}
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			*t = Time{Time: parsed.UTC(), Valid: true}
			return nil
		}
	}
	return fmt.Errorf("dbtime: cannot parse %q", text)
}

func (t Time) Value() (driver.Value, error) {
	if !t.Valid {
		return nil, nil
	}
	return t.Time, nil
}

// Ptr is the time, or nil for NULL.
func (t Time) Ptr() *time.Time {
	if !t.Valid {
		return nil
	}
	out := t.Time
	return &out
}

// Into scans into a non-null time.Time field.
type Into struct{ Target *time.Time }

func (i Into) Scan(value any) error {
	var t Time
	if err := t.Scan(value); err != nil {
		return err
	}
	if i.Target != nil {
		*i.Target = t.Time
	}
	return nil
}
