package appcenter

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"sync"
	"time"
)

type memorySecretVault struct {
	mu   sync.RWMutex
	data map[string]map[string]string
}

func NewMemorySecretVault() SecretVault {
	return &memorySecretVault{data: map[string]map[string]string{}}
}

func (v *memorySecretVault) Put(_ context.Context, instanceID, key, value string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data[instanceID] == nil {
		v.data[instanceID] = map[string]string{}
	}
	v.data[instanceID][key] = value
	return nil
}

func (v *memorySecretVault) Get(_ context.Context, instanceID, key string) (string, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	value, ok := v.data[instanceID][key]
	if !ok {
		return "", ErrInstanceNotFound
	}
	return value, nil
}

func (v *memorySecretVault) DeleteKey(_ context.Context, instanceID, key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.data[instanceID], key)
	return nil
}

func (v *memorySecretVault) Keys(_ context.Context, instanceID string) ([]string, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	result := make([]string, 0, len(v.data[instanceID]))
	for key := range v.data[instanceID] {
		if key == ConfigRecoveryKey {
			continue
		}
		result = append(result, key)
	}
	sort.Strings(result)
	return result, nil
}

func (v *memorySecretVault) Delete(_ context.Context, instanceID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.data, instanceID)
	return nil
}

type SQLiteSecretVault struct {
	db     *sql.DB
	cipher SecretCipher
}

func NewSQLiteSecretVault(db *sql.DB, cipher SecretCipher) SecretVault {
	return &SQLiteSecretVault{db: db, cipher: cipher}
}

func (v *SQLiteSecretVault) Put(ctx context.Context, instanceID, key, value string) error {
	if v == nil || v.db == nil || v.cipher == nil {
		return ErrUnsupported
	}
	ciphertext, err := v.cipher.EncryptSecret(value)
	if err != nil {
		return err
	}
	_, err = v.db.ExecContext(ctx, `INSERT INTO app_instance_secrets (instance_id,key,ciphertext,updated_at) VALUES (?,?,?,?) ON CONFLICT(instance_id,key) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`, instanceID, key, ciphertext, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (v *SQLiteSecretVault) Get(ctx context.Context, instanceID, key string) (string, error) {
	return v.secretValue(ctx, instanceID, key)
}

func (v *SQLiteSecretVault) DeleteKey(ctx context.Context, instanceID, key string) error {
	if v == nil || v.db == nil {
		return ErrUnsupported
	}
	_, err := v.db.ExecContext(ctx, `DELETE FROM app_instance_secrets WHERE instance_id=? AND key=?`, instanceID, key)
	return err
}

func (v *SQLiteSecretVault) Keys(ctx context.Context, instanceID string) ([]string, error) {
	if v == nil || v.db == nil {
		return nil, ErrUnsupported
	}
	rows, err := v.db.QueryContext(ctx, `SELECT key FROM app_instance_secrets WHERE instance_id=? ORDER BY key`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if key == ConfigRecoveryKey {
			continue
		}
		result = append(result, key)
	}
	return result, rows.Err()
}

func (v *SQLiteSecretVault) Delete(ctx context.Context, instanceID string) error {
	if v == nil || v.db == nil {
		return ErrUnsupported
	}
	_, err := v.db.ExecContext(ctx, `DELETE FROM app_instance_secrets WHERE instance_id=?`, instanceID)
	return err
}

// secretValue is kept private to this package. No Application Center API
// endpoint calls it; deployment adapters may resolve it only at execution time.
func (v *SQLiteSecretVault) secretValue(ctx context.Context, instanceID, key string) (string, error) {
	if v == nil || v.db == nil || v.cipher == nil {
		return "", ErrUnsupported
	}
	var blob string
	if err := v.db.QueryRowContext(ctx, `SELECT ciphertext FROM app_instance_secrets WHERE instance_id=? AND key=?`, instanceID, key).Scan(&blob); err != nil {
		return "", err
	}
	return v.cipher.DecryptSecret(blob)
}

func validateSecretKey(key string) bool {
	return strings.TrimSpace(key) != "" && safeKey.MatchString(key)
}
