package hosts

import "database/sql"

func NewPostgresRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }
func NewPostgresService(database *sql.DB) *Service {
	return NewService(&sqliteRepository{database: database})
}
func NewPostgresAccessResolver(database *sql.DB) *AccessResolver {
	return &AccessResolver{repository: NewPostgresRepository(database), access: func(userID, hostID string) (bool, error) {
		var value int
		err := database.QueryRow("SELECT 1 FROM user_host_permissions WHERE user_id=$1 AND host_id=$2", userID, hostID).Scan(&value)
		if err == nil {
			return true, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
		err = database.QueryRow("SELECT 1 FROM user_host_access WHERE user_id=$1 AND host_id=$2", userID, hostID).Scan(&value)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return err == nil, err
	}}
}
