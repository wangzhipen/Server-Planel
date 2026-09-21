package backupcenter

import "testing"

func TestPostgresRepositoryBindPlaceholders(t *testing.T) {
	r := &SQLiteRepository{postgres: true}
	query := `INSERT INTO v88_backup_jobs(message, note) VALUES(?, 'literal ?') WHERE id=?`
	want := `INSERT INTO v88_backup_jobs(message, note) VALUES($1, 'literal ?') WHERE id=$2`
	if got := r.bind(query); got != want {
		t.Fatalf("bound query=%q, want %q", got, want)
	}
}

func TestSQLiteRepositoryKeepsQuestionPlaceholders(t *testing.T) {
	r := &SQLiteRepository{}
	query := `SELECT * FROM v88_backup_jobs WHERE id=?`
	if got := r.bind(query); got != query {
		t.Fatalf("sqlite query=%q, want unchanged", got)
	}
}

func TestPostgresRepositoryUsesNullForOptionalTimestamps(t *testing.T) {
	pg := &SQLiteRepository{postgres: true}
	if got := pg.optionalTime(nil); got != nil {
		t.Fatalf("postgres optional time=%#v, want nil", got)
	}
	sqlite := &SQLiteRepository{}
	if got := sqlite.optionalTime(nil); got != "" {
		t.Fatalf("sqlite optional time=%#v, want empty string", got)
	}
}
