package database

// PostgresRestoreOptions makes plain pg_dump restores fail on the first SQL
// error and roll back as a unit. Ignore client startup files so host-local
// configuration cannot weaken these guarantees. Dumps using CREATE DATABASE
// or nontransactional operations are deliberately rejected by this path.
func PostgresRestoreOptions() []string {
	return []string{"--no-psqlrc", "--set=ON_ERROR_STOP=1", "--single-transaction"}
}
