package migration

import (
	_ "embed"
	"regexp"
	"testing"
)

//go:embed postgres_schema.sql
var backgroundOwnerSchema string

// Scheduled backups and automatic fixes own tasks and jobs under a service
// identity that is not a row in users: both r241 and r242 failed on this.
func TestBackgroundWorkTablesDoNotRequireAUser(t *testing.T) {
	for _, table := range []string{"tasks", "v88_backup_jobs"} {
		definition := regexp.MustCompile(`(?s)CREATE TABLE IF NOT EXISTS ` + table + ` \(.*?\n?\);`).FindString(backgroundOwnerSchema)
		if definition == "" {
			t.Fatalf("%s is missing", table)
		}
		if regexp.MustCompile(`user_id text NOT NULL REFERENCES`).MatchString(definition) {
			t.Fatalf("%s.user_id references users", table)
		}
		if !regexp.MustCompile(`ALTER TABLE ` + table + ` DROP CONSTRAINT IF EXISTS ` + table + `_user_id_fkey`).MatchString(backgroundOwnerSchema) {
			t.Fatalf("%s keeps its foreign key on existing panels", table)
		}
	}
}
