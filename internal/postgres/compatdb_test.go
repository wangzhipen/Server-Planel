package postgres

import "testing"

func TestRewriteSQLTranslatesLegacyDialectLiterals(t *testing.T) {
	query := rewriteSQL(`UPDATE v88_backup_artifacts SET locked=0,lock_acquired_at='' WHERE id=? AND locked=1`)
	if query != `UPDATE v88_backup_artifacts SET locked = FALSE,lock_acquired_at = NULL WHERE id=$1 AND locked = TRUE` {
		t.Fatalf("rewritten query=%q", query)
	}
}

func TestRewriteSQLPreservesValuesInsideStrings(t *testing.T) {
	query := rewriteSQL(`INSERT INTO tasks(message) VALUES('locked=1?')`)
	if query != `INSERT INTO tasks(message) VALUES('locked=1?')` {
		t.Fatalf("rewritten literal=%q", query)
	}
}

func TestRewriteSQLNumbersPlaceholdersAcrossQuotedSegments(t *testing.T) {
	query := rewriteSQL(`INSERT INTO tasks(name,message,source) VALUES(?, 'literal ?', ?)`)
	if query != `INSERT INTO tasks(name,message,source) VALUES($1, 'literal ?', $2)` {
		t.Fatalf("rewritten placeholders=%q", query)
	}
}
