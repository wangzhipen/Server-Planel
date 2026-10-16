package sitessl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Store keeps one JSON document per (host, domain) certificate and a small
// key/value table for the ACME account.
type Store struct{ DB *sql.DB }

func NewStore(ctx context.Context, db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("site ssl store needs a database")
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS site_certs (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS site_ssl_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	return &Store{DB: db}, nil
}

func (s *Store) Save(ctx context.Context, cert Cert) error {
	data, err := json.Marshal(cert)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO site_certs (id,host_id,data,updated_at) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`, cert.ID, cert.HostID, string(data), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) list(ctx context.Context, query string, args ...any) ([]Cert, error) {
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	certs := []Cert{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var cert Cert
		if json.Unmarshal([]byte(data), &cert) == nil {
			certs = append(certs, cert)
		}
	}
	return certs, rows.Err()
}

func (s *Store) All(ctx context.Context) ([]Cert, error) {
	return s.list(ctx, `SELECT data FROM site_certs ORDER BY id`)
}

func (s *Store) ForHost(ctx context.Context, hostID string) ([]Cert, error) {
	return s.list(ctx, `SELECT data FROM site_certs WHERE host_id = ? ORDER BY id`, hostID)
}

func (s *Store) Get(ctx context.Context, id string) (Cert, error) {
	certs, err := s.list(ctx, `SELECT data FROM site_certs WHERE id = ?`, id)
	if err != nil {
		return Cert{}, err
	}
	if len(certs) == 0 {
		return Cert{}, ErrNotFound
	}
	return certs[0], nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM site_certs WHERE id = ?`, id)
	return err
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM site_ssl_settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO site_ssl_settings (key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
