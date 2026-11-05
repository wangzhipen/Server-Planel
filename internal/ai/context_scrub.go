package ai

import (
	"context"
	"time"
)

// ScrubSensitiveContext removes secrets accepted by older versions. Keyset
// pages bound memory and each update compares the scanned content, so a new
// administrator edit is not overwritten. The caller supplies a deadline.
func (s *Service) ScrubSensitiveContext(ctx context.Context) (int, error) {
	total := 0
	for _, kind := range []string{"memory", "summary"} {
		after := ""
		for {
			query := `SELECT id,memory_key,value FROM ai_memory_entries WHERE id>? ORDER BY id LIMIT 200`
			if kind == "summary" {
				query = `SELECT id,'' AS key,summary FROM ai_conversation_summaries WHERE id>? ORDER BY id LIMIT 200`
			}
			rows, err := s.db.QueryContext(ctx, query, after)
			if err != nil {
				return total, err
			}
			type entry struct{ id, key, value string }
			var items []entry
			for rows.Next() {
				var item entry
				if err = rows.Scan(&item.id, &item.key, &item.value); err != nil {
					rows.Close()
					return total, err
				}
				items = append(items, item)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return total, err
			}
			for _, item := range items {
				after = item.id
				if !containsSensitiveMemory(item.key + " " + item.value) {
					continue
				}
				statement := `UPDATE ai_memory_entries SET memory_key=?,value='[redacted]',deleted_at=?,updated_at=? WHERE id=? AND memory_key=? AND value=?`
				now := formatTime(time.Now())
				if kind == "summary" {
					result, e := s.db.ExecContext(ctx, `DELETE FROM ai_conversation_summaries WHERE id=? AND summary=?`, item.id, item.value)
					if e != nil {
						return total, e
					}
					n, _ := result.RowsAffected()
					total += int(n)
					continue
				}
				result, e := s.db.ExecContext(ctx, statement, "[redacted-"+item.id+"]", now, now, item.id, item.key, item.value)
				if e != nil {
					return total, e
				}
				n, _ := result.RowsAffected()
				total += int(n)
			}
			if len(items) < 200 {
				break
			}
		}
	}
	return total, nil
}
