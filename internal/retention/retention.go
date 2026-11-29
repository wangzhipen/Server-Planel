// Package retention removes old rows from the tables that have no cleanup of
// their own, so a long-running panel does not fill a small disk.
package retention

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

const batchSize = 1000

// Rule says which rows of a table have expired. Only is an extra condition that
// keeps rows still in use, such as tasks that are running.
type Rule struct {
	Table  string
	Column string
	Days   int
	Only   string
	Batch  int // rows per statement; batchSize when zero
}

// Days are the retention settings the rules depend on.
type Days struct {
	TaskLogs int
	Alerts   int
}

const (
	finishedDays = 90  // finished work records
	aiDays       = 365 // AI conversations and usage
)

// Rules lists what is cleaned. Tasks themselves are pruned by taskcenter and
// the system log by logcenter.
func Rules(days Days) []Rule {
	return []Rule{
		// Written for every beat until r462; nothing reads them.
		{Table: "system_logs", Column: "created_at", Days: 1, Batch: 20000, Only: "source='agent' AND message IN ('agent heartbeat received','agent metrics received')"},
		{Table: "task_logs", Column: "created_at", Days: days.TaskLogs},
		{Table: "software_task_logs", Column: "created_at", Days: days.TaskLogs},
		{Table: "deployment_task_logs", Column: "created_at", Days: days.TaskLogs},
		{Table: "alert_events", Column: "occurred_at", Days: days.Alerts},
		{Table: "transfer_tasks", Column: "updated_at", Days: finishedDays, Only: "status NOT IN ('queued','pending','running','paused')"},
		{Table: "security_jobs", Column: "started_at", Days: finishedDays, Only: "status <> 'running'"},
		{Table: "k8s_tasks", Column: "updated_at", Days: finishedDays, Only: "state IN ('succeeded','failed','cancelled')"},
		{Table: "ai_usage_records", Column: "created_at", Days: aiDays},
		{Table: "ai_conversations", Column: "updated_at", Days: aiDays}, // messages go with them
	}
}

func (rule Rule) batch() int {
	if rule.Batch > 0 {
		return rule.Batch
	}
	return batchSize
}

func deleteStatement(rule Rule) string {
	where := rule.Column + " < $1"
	if rule.Only != "" {
		where += " AND " + rule.Only
	}
	return fmt.Sprintf("DELETE FROM %s WHERE ctid IN (SELECT ctid FROM %s WHERE %s LIMIT %d)", rule.Table, rule.Table, where, rule.batch())
}

// Apply deletes expired rows in small batches, with a pause between them so a
// first cleanup of years of rows does not take the database away from the panel.
// A rule that fails, for a table this install does not have, is logged and skipped.
func Apply(ctx context.Context, db *sql.DB, rules []Rule, now time.Time) int {
	total := 0
	for _, rule := range rules {
		if rule.Days <= 0 {
			continue
		}
		cutoff := now.AddDate(0, 0, -rule.Days).UTC().Format(time.RFC3339)
		statement := deleteStatement(rule)
		for {
			result, err := db.ExecContext(ctx, statement, cutoff)
			if err != nil {
				log.Printf("retention: %s: %v", rule.Table, err)
				break
			}
			removed, _ := result.RowsAffected()
			total += int(removed)
			if removed < int64(rule.batch()) {
				break
			}
			select {
			case <-ctx.Done():
				return total
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	return total
}
