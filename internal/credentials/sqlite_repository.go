package credentials

import (
	"database/sql"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
)

// NewSQLiteRepository adapts V4 storage and existing V3 AES-GCM rows without exposing secret fields.
func NewSQLiteRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }

type sqliteRepository struct{ database *sql.DB }

func (r *sqliteRepository) Put(row Record) error {
	if row.ID == "" || row.Username == "" {
		return errors.New("credential metadata is invalid")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.database.Exec(`INSERT INTO credentials (id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, owner_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)
ON CONFLICT(id) DO UPDATE SET username=excluded.username, encrypted_password=excluded.encrypted_password, encrypted_private_key=excluded.encrypted_private_key, encryption_version=excluded.encryption_version, updated_at=excluded.updated_at`, row.ID, row.ID, "ssh", row.Username, nullIfEmpty(row.Password), nullIfEmpty(row.PrivateKey), 2, now, now)
	return err
}

func (r *sqliteRepository) PutOwned(row Record, ownerID string) error {
	if row.ID == "" || row.Username == "" || ownerID == "" {
		return errors.New("credential metadata is invalid")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.database.Exec(`INSERT INTO credentials (id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, owner_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, row.ID, row.ID, "ssh", row.Username, nullIfEmpty(row.Password), nullIfEmpty(row.PrivateKey), 2, ownerID, now, now)
	return err
}

func (r *sqliteRepository) Get(id string) (Record, error) {
	var row Record
	var owner, password, privateKey sql.NullString
	err := r.database.QueryRow(`SELECT id, owner_id, username, encrypted_password, encrypted_private_key FROM credentials WHERE id = ?`, id).Scan(&row.ID, &owner, &row.Username, &password, &privateKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Record{}, ErrNotFound
		}
		return Record{}, err
	}
	row.OwnerID, row.Password, row.PrivateKey = owner.String, password.String, privateKey.String
	return row, nil
}

func (r *sqliteRepository) GetForOwner(id, ownerID string, allowAny bool) (Record, error) {
	if allowAny {
		return r.Get(id)
	}
	var row Record
	var owner, password, privateKey sql.NullString
	err := r.database.QueryRow(`SELECT id, owner_id, username, encrypted_password, encrypted_private_key FROM credentials WHERE id = ? AND owner_id = ?`, id, ownerID).Scan(&row.ID, &owner, &row.Username, &password, &privateKey)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	row.OwnerID, row.Password, row.PrivateKey = owner.String, password.String, privateKey.String
	return row, nil
}
func (r *sqliteRepository) Delete(id string) error {
	result, err := r.database.Exec(`DELETE FROM credentials WHERE id=?`, id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *sqliteRepository) DeleteForOwner(id, ownerID string) error {
	result, err := r.database.Exec(`DELETE FROM credentials WHERE id=? AND owner_id=?`, id, ownerID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *sqliteRepository) List() ([]Record, error) {
	return r.list(`SELECT id, owner_id, username, CASE WHEN encrypted_password IS NOT NULL AND encrypted_password <> '' THEN 1 ELSE 0 END, CASE WHEN encrypted_private_key IS NOT NULL AND encrypted_private_key <> '' THEN 1 ELSE 0 END, updated_at FROM credentials ORDER BY id`)
}

func (r *sqliteRepository) ListForOwner(ownerID string, allowAny bool) ([]Record, error) {
	if allowAny {
		return r.List()
	}
	return r.list(`SELECT id, owner_id, username, CASE WHEN encrypted_password IS NOT NULL AND encrypted_password <> '' THEN 1 ELSE 0 END, CASE WHEN encrypted_private_key IS NOT NULL AND encrypted_private_key <> '' THEN 1 ELSE 0 END, updated_at FROM credentials WHERE owner_id = ? ORDER BY id`, ownerID)
}

func (r *sqliteRepository) list(query string, args ...any) ([]Record, error) {
	rows, err := r.database.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Record, 0)
	for rows.Next() {
		var row Record
		var owner sql.NullString
		var hasPassword, hasPrivateKey bool
		var updated dbtime.Time
		if err := rows.Scan(&row.ID, &owner, &row.Username, &hasPassword, &hasPrivateKey, &updated); err != nil {
			return nil, err
		}
		row.OwnerID, row.UpdatedAt = owner.String, updated.Time
		if hasPassword {
			row.Password = "configured"
		}
		if hasPrivateKey {
			row.PrivateKey = "configured"
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
