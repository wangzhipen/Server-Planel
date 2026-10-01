package appcenter

import "database/sql"

func NewPostgresInstanceRepository(db *sql.DB) InstanceRepository {
	repository := NewSQLiteInstanceRepository(db).(*SQLiteInstanceRepository)
	repository.postgres = true
	return repository
}
func NewPostgresSecretVault(db *sql.DB, cipher SecretCipher) SecretVault {
	return NewSQLiteSecretVault(db, cipher)
}
