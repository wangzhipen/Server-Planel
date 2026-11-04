package appcenter

import (
	"context"
	"encoding/json"
	"time"
)

// ConfigurationReplacer commits public values and secret references together.
// Secret plaintext belongs exclusively in SecretVault.
type ConfigurationReplacer interface {
	ReplaceConfig(context.Context, string, AppConfiguration) error
}

const ConfigRecoveryKey = "__server_panel_config_recovery_v1"

func (r *SQLiteInstanceRepository) HasConfigRecovery(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM app_instance_secrets WHERE instance_id=? AND key=?)", id, ConfigRecoveryKey).Scan(&exists)
	return exists, err
}

func (r *memoryInstanceRepository) ReplaceConfig(_ context.Context, id string, config AppConfiguration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.instances[id]; !ok {
		return ErrInstanceNotFound
	}
	next := map[string]memoryConfig{}
	for key, value := range config.Values {
		next[key] = memoryConfig{value: value}
	}
	for _, key := range config.SecretKeys {
		next[key] = memoryConfig{secret: true}
	}
	r.configs[id] = next
	return nil
}

func (r *SQLiteInstanceRepository) ReplaceConfig(ctx context.Context, id string, config AppConfiguration) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM app_instance_configs WHERE instance_id=?", id); err != nil {
		return err
	}
	secrets := map[string]bool{}
	for _, key := range config.SecretKeys {
		secrets[key] = true
	}
	values := map[string]any{}
	for key, value := range config.Values {
		values[key] = value
	}
	for key := range secrets {
		values[key] = nil
	}
	for key, value := range values {
		encoded := ""
		if value != nil {
			data, e := json.Marshal(value)
			if e != nil {
				return e
			}
			encoded = string(data)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO app_instance_configs (instance_id,key,value_json,is_secret,updated_at) VALUES (?,?,?,?,?)", id, key, encoded, boolInt(secrets[key]), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
