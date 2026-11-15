package auth

import (
	"fmt"
	"time"
)

// MaxSessionLifetime is how long a session may last from sign-in however
// active it is. It matches the 30 days "keep me signed in" keeps the cookie.
const MaxSessionLifetime = 30 * 24 * time.Hour

// sessionLifetimeInterval is MaxSessionLifetime as a PostgreSQL interval.
func sessionLifetimeInterval() string {
	return fmt.Sprintf("%d seconds", int64(MaxSessionLifetime/time.Second))
}
