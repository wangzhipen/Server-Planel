package appcenter

import "database/sql"

func NewPostgresInstanceRepository(db *sql.DB) InstanceRepository {
	return NewSQLiteInstanceRepository(db)
}
func NewPostgresSecretVault(db *sql.DB, cipher SecretCipher) SecretVault {
	return NewSQLiteSecretVault(db, cipher)
}
