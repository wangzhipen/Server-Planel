package credentials

import (
	"database/sql"
	"errors"
	"time"
)

// NewSQLiteRepository adapts V4 storage and existing V3 AES-GCM rows without exposing secret fields.
func NewSQLiteRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }

type sqliteRepository struct{ database *sql.DB }

func (r *sqliteRepository) Put(row Record) error {
	if row.ID == "" || row.Username == "" {
		return errors.New("credential metadata is invalid")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := r.database.Exec(`INSERT INTO credentials (id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET username=excluded.username, encrypted_password=excluded.encrypted_password, encrypted_private_key=excluded.encrypted_private_key, encryption_version=excluded.encryption_version, updated_at=excluded.updated_at`, row.ID, row.ID, "ssh", row.Username, nullIfEmpty(row.Password), nullIfEmpty(row.PrivateKey), 2, now, now)
	return err
}
func (r *sqliteRepository) Get(id string) (Record, error) {
	var row Record
	var password, privateKey sql.NullString
	err := r.database.QueryRow(`SELECT id, username, encrypted_password, encrypted_private_key FROM credentials WHERE id = ?`, id).Scan(&row.ID, &row.Username, &password, &privateKey)
	if err != nil {
		return Record{}, err
	}
	row.Password, row.PrivateKey = password.String, privateKey.String
	return row, nil
}
func (r *sqliteRepository) Delete(id string) error {
	result, err := r.database.Exec(`DELETE FROM credentials WHERE id=?`, id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return errors.New("credential does not exist")
	}
	return nil
}
func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
