package backupcenter

import (
	"context"
	"database/sql"
)

// UpdatedAt is the claim generation; renewal changes only the expiry. An old
// worker cannot finalize after another worker has reclaimed its expired copy.
func (m *memoryOffsiteStore) SwapCopy(_ context.Context, old, next OffsiteCopy) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.copies[old.ID]
	if !ok || current.State != old.State || !current.UpdatedAt.Equal(old.UpdatedAt) || current.Attempts != old.Attempts {
		return false, nil
	}
	if (next.State == CopyUploading || next.State == CopyDeleting) && !next.UpdatedAt.Equal(old.UpdatedAt) && current.NextAttemptAt != nil && current.NextAttemptAt.After(next.UpdatedAt) {
		return false, nil
	}
	m.copies[old.ID] = next
	return true, nil
}
func (m *memoryOffsiteStore) EnsureCopy(_ context.Context, item OffsiteCopy) (OffsiteCopy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.copies[item.ID]; ok {
		return existing, nil
	}
	m.copies[item.ID] = item
	return item, nil
}
func (s *sqlOffsiteStore) SwapCopy(ctx context.Context, old, next OffsiteCopy) (bool, error) {
	query := `UPDATE v88_backup_offsite_copies SET state=$1,size=$2,attempts=$3,error=$4,updated_at=$5,uploaded_at=$6,next_attempt_at=$7 WHERE id=$8 AND state=$9 AND updated_at=$10 AND attempts=$11`
	if (next.State == CopyUploading || next.State == CopyDeleting) && !next.UpdatedAt.Equal(old.UpdatedAt) {
		query += ` AND (next_attempt_at IS NULL OR next_attempt_at <= $5)`
	}
	result, err := s.db.ExecContext(ctx, query, next.State, next.Size, next.Attempts, next.Error, next.UpdatedAt.UTC(), nullTime(next.UploadedAt), nullTime(next.NextAttemptAt), old.ID, old.State, old.UpdatedAt.UTC(), old.Attempts)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
func (s *sqlOffsiteStore) EnsureCopy(ctx context.Context, c OffsiteCopy) (OffsiteCopy, error) {
	_, err := s.db.ExecContext(ctx, `INSERT INTO v88_backup_offsite_copies(`+offsiteCopyColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT(id) DO NOTHING`, c.ID, c.TargetID, c.Kind, c.Ref, c.Name, c.RemoteKey, c.Size, c.Encrypted, c.State, c.Attempts, c.Error, c.CreatedAt.UTC(), c.UpdatedAt.UTC(), nullTime(c.UploadedAt), nullTime(c.NextAttemptAt))
	if err != nil {
		return OffsiteCopy{}, err
	}
	items, err := s.ListCopies(ctx, c.TargetID)
	if err != nil {
		return OffsiteCopy{}, err
	}
	for _, item := range items {
		if item.ID == c.ID {
			return item, nil
		}
	}
	return OffsiteCopy{}, sql.ErrNoRows
}

func (m *memoryOffsiteStore) DeleteCopyIf(_ context.Context, old OffsiteCopy) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.copies[old.ID]
	if !ok || current.State != old.State || !current.UpdatedAt.Equal(old.UpdatedAt) || current.State == CopyUploading {
		return false, nil
	}
	delete(m.copies, old.ID)
	return true, nil
}
func (s *sqlOffsiteStore) DeleteCopyIf(ctx context.Context, old OffsiteCopy) (bool, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM v88_backup_offsite_copies WHERE id=$1 AND state=$2 AND updated_at=$3 AND state<>$4`, old.ID, old.State, old.UpdatedAt.UTC(), CopyUploading)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
